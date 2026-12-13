package campaigns

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/emails"

	"github.com/Ferousco-dev/mailx/internal/api/contactbook"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/domain"
	"github.com/Ferousco-dev/mailx/internal/emailtemplate"
	"github.com/Ferousco-dev/mailx/internal/idempotency"
)

// BroadcastHandler accepts bulk-send requests. It durably records the
// broadcast and returns 202 quickly; it NEVER expands the audience, renders,
// signs, or sends anything itself — internal/broadcast.Expander does that
// asynchronously and in bounded steps. See docs/design/design-v0.36.md.
type BroadcastHandler struct {
	DB  *database.DB
	Now func() time.Time
}

type createBroadcastRequest struct {
	Name       string            `json:"name"`
	AudienceID string            `json:"audience_id"`
	TemplateID string            `json:"template_id"`
	From       string            `json:"from"`
	ReplyTo    string            `json:"reply_to"`
	Variables  map[string]string `json:"variables"`
	// SendAt (v0.37): RFC 3339. Nil/absent means immediate — unchanged v0.36
	// behavior. Set means expansion must not start before this instant; it
	// is part of the idempotency fingerprint like every other field, so a
	// retry with the same key but a different send_at conflicts (409)
	// rather than silently rescheduling.
	SendAt  *string `json:"send_at"`
	TopicID string  `json:"topic_id,omitempty"`
}

// BroadcastResource never claims delivery: status values are orchestration
// states (accepted/expanding/completed/failed/cancelled), and "completed" means every
// recipient was handed to the existing send pipeline or suppressed — never
// that mail reached an inbox.
type BroadcastResource struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	AudienceID string     `json:"audience_id"`
	TemplateID string     `json:"template_id"`
	TopicID    *string    `json:"topic_id,omitempty"`
	From       string     `json:"from"`
	ReplyTo    string     `json:"reply_to,omitempty"`
	Status     string     `json:"status"`
	SendAt     *time.Time `json:"send_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
}

type broadcastList struct {
	Data       []BroadcastResource `json:"data"`
	NextCursor *string             `json:"next_cursor"`
}

type broadcastRecipientResource struct {
	ID        string  `json:"id"`
	ContactID string  `json:"contact_id"`
	Email     string  `json:"email"`
	Status    string  `json:"status"`
	MessageID *string `json:"message_id,omitempty"`
}

type BroadcastRecipientList struct {
	Data       []broadcastRecipientResource `json:"data"`
	NextCursor *string                      `json:"next_cursor"`
}

func broadcastFromRow(b database.Broadcast) BroadcastResource {
	return BroadcastResource{ID: b.ID, Name: b.Name, AudienceID: b.AudienceID, TemplateID: b.TemplateID,
		TopicID: b.TopicID, From: b.FromAddress, ReplyTo: b.ReplyTo, Status: b.Status, SendAt: b.SendAt, CreatedAt: b.CreatedAt, UpdatedAt: b.UpdatedAt}
}

func (h *BroadcastHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	idemKey := r.Header.Get("Idempotency-Key")
	if idemKey != "" {
		if err := idempotency.ValidateKey(idemKey); err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_idempotency_key", err.Error()))
			return
		}
	}
	var req createBroadcastRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	now := h.Now()
	sendAt, aerr := validateBroadcastRequest(req, now)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}

	tenantID := httpx.TenantFromContext(r.Context())
	if err := h.DB.CheckFeature(r.Context(), tenantID, "broadcasts"); err != nil {
		if aerr := subscriptions.PlanLimitAPIError(err, false); aerr != nil {
			httpx.WriteError(w, r, aerr)
			return
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check plan limits"))
		return
	}

	// Ownership: both resources must belong to THIS tenant, validated
	// authoritatively here (not merely because auth passed) — see
	// database.GetAudience/GetTemplate, both already tenant-scoped queries.
	// PR review fix: this validation runs BEFORE the idempotency claim
	// below (moved from after it). Claiming first meant a correctable 404/
	// 403 here left the claim stuck 'in_progress' forever (nothing released
	// it), so an immediate retry with the same key polled or got
	// idempotency_in_progress instead of a clean retry — same ordering
	// handleSend already uses for exactly this reason.
	aud, err := h.DB.GetAudience(r.Context(), tenantID, req.AudienceID)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "audience_not_found", "no audience found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load audience"))
		return
	}
	tmpl, err := h.DB.GetTemplate(r.Context(), tenantID, req.TemplateID)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "template_not_found", "no template found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load template"))
		return
	}
	var topicID *string
	if req.TopicID != "" {
		if _, err := h.DB.GetTopic(r.Context(), tenantID, req.TopicID); err != nil {
			if errors.Is(err, database.ErrNotFound) {
				httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "topic_not_found", "no topic found with that id"))
				return
			}
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load topic"))
			return
		}
		tid := req.TopicID
		topicID = &tid
	}
	fromDomain, err := domain.FromDomain(req.From)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_from", "the From address does not have a valid domain"))
		return
	}
	if _, err := h.DB.VerifiedSenderDomain(r.Context(), tenantID, fromDomain); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrForbidden, "from_domain_not_authorized", "the From domain is not a verified domain of this account"))
			return
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to authorize sender"))
		return
	}

	var completion *database.IdempotencyCompletion
	if idemKey != "" {
		fingerprint, ferr := idempotency.Fingerprint(req)
		if ferr != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to fingerprint request"))
			return
		}
		resp, handled, herr := h.resolveIdempotency(r.Context(), tenantID, idemKey, fingerprint, now)
		if herr != nil {
			httpx.WriteError(w, r, herr)
			return
		}
		if handled {
			w.Header().Set("Idempotency-Replayed", "true")
			httpx.WriteJSON(w, http.StatusAccepted, resp)
			return
		}
		completion = &database.IdempotencyCompletion{Operation: idempotency.OperationBroadcastsCreate, IdempotencyKey: idemKey, Fingerprint: fingerprint}
	}

	b, err := h.DB.CreateBroadcast(r.Context(), database.NewBroadcast{
		TenantID: tenantID, AudienceID: aud.ID, TemplateID: tmpl.ID, Name: req.Name,
		FromAddress: req.From, ReplyTo: req.ReplyTo,
		SubjectTemplate: tmpl.Subject, TextTemplate: tmpl.Text, HTMLTemplate: tmpl.HTML,
		Variables: req.Variables, SendAt: sendAt, TopicID: topicID, IdempotencyCompletion: completion,
	})
	if err != nil {
		if completion != nil && errors.Is(err, database.ErrConflict) {
			// Lost our own completion race to a genuinely concurrent identical
			// retry — replay THEIR result (same pattern as handleSend).
			if resp, ok := h.replayIfCompleted(r.Context(), tenantID, completion.Operation, completion.IdempotencyKey, completion.Fingerprint); ok {
				w.Header().Set("Idempotency-Replayed", "true")
				httpx.WriteJSON(w, http.StatusAccepted, resp)
				return
			}
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create broadcast"))
		return
	}
	httpx.WriteJSON(w, http.StatusAccepted, broadcastFromRow(b))
}

func validateBroadcastRequest(req createBroadcastRequest, now time.Time) (sendAt *time.Time, err *httpx.APIError) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, httpx.NewError(httpx.ErrValidation, "missing_name", "name is required")
	}
	if len(req.Name) > contactbook.MaxAudienceNameLen {
		return nil, httpx.NewError(httpx.ErrValidation, "invalid_name", fmt.Sprintf("name must be at most %d characters", contactbook.MaxAudienceNameLen))
	}
	if strings.TrimSpace(req.AudienceID) == "" {
		return nil, httpx.NewError(httpx.ErrValidation, "missing_audience_id", "audience_id is required")
	}
	if strings.TrimSpace(req.TemplateID) == "" {
		return nil, httpx.NewError(httpx.ErrValidation, "missing_template_id", "template_id is required")
	}
	if strings.TrimSpace(req.From) == "" {
		return nil, httpx.NewError(httpx.ErrValidation, "missing_from", "from is required")
	}
	if err := emailtemplate.ValidateBroadcastVariables(req.Variables); err != nil {
		return nil, httpx.NewError(httpx.ErrValidation, "invalid_variables", err.Error())
	}
	return httpx.ParseSendAt(req.SendAt, now)
}

func (h *BroadcastHandler) resolveIdempotency(ctx context.Context, tenantID, idemKey, fingerprint string, now time.Time) (resp BroadcastResource, handled bool, err *httpx.APIError) {
	claim, owned, dbErr := h.DB.ClaimIdempotencyKey(ctx, tenantID, idempotency.OperationBroadcastsCreate, idemKey, fingerprint,
		now.Add(emails.IdempotencyRetention), now.Add(-emails.IdempotencyStaleAfter))
	if dbErr != nil {
		return BroadcastResource{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to process idempotency key")
	}
	if owned {
		return BroadcastResource{}, false, nil
	}
	if claim.Fingerprint != fingerprint {
		return BroadcastResource{}, true, httpx.NewError(httpx.ErrConflictType, "idempotency_key_conflict", "this Idempotency-Key was already used with a different request")
	}
	if claim.Status == database.IdempotencyInProgress {
		var perr *httpx.APIError
		claim, perr = h.pollIdempotencyCompletion(ctx, tenantID, idemKey, fingerprint)
		if perr != nil {
			return BroadcastResource{}, true, perr
		}
		if claim.Fingerprint != fingerprint {
			return BroadcastResource{}, true, httpx.NewError(httpx.ErrConflictType, "idempotency_key_conflict", "this Idempotency-Key was already used with a different request")
		}
	}
	resp, ok := h.loadReplay(ctx, tenantID, claim)
	if !ok {
		return BroadcastResource{}, true, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load the original result for this idempotency key")
	}
	return resp, true, nil
}

func (h *BroadcastHandler) replayIfCompleted(ctx context.Context, tenantID, operation, idemKey, fingerprint string) (BroadcastResource, bool) {
	claim, err := h.DB.GetIdempotencyKey(ctx, tenantID, operation, idemKey)
	if err != nil || claim.Status != database.IdempotencyCompleted || claim.Fingerprint != fingerprint {
		return BroadcastResource{}, false
	}
	return h.loadReplay(ctx, tenantID, claim)
}

func (h *BroadcastHandler) loadReplay(ctx context.Context, tenantID string, claim database.IdempotencyRecord) (BroadcastResource, bool) {
	if claim.ResourceID == nil {
		return BroadcastResource{}, false
	}
	b, err := h.DB.GetBroadcast(ctx, tenantID, *claim.ResourceID)
	if err != nil {
		return BroadcastResource{}, false
	}
	return broadcastFromRow(b), true
}

func (h *BroadcastHandler) pollIdempotencyCompletion(ctx context.Context, tenantID, idemKey, fingerprint string) (database.IdempotencyRecord, *httpx.APIError) {
	deadline := h.Now().Add(emails.IdempotencyPollTimeout)
	ticker := time.NewTicker(emails.IdempotencyPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrTemporarilyUnavailable, "idempotency_in_progress", "a request with this Idempotency-Key is still being processed")
		case <-ticker.C:
			claim, err := h.DB.GetIdempotencyKey(ctx, tenantID, idempotency.OperationBroadcastsCreate, idemKey)
			if err != nil {
				if errors.Is(err, database.ErrNotFound) {
					return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrTemporarilyUnavailable, "idempotency_in_progress", "the prior request with this Idempotency-Key did not complete; retry shortly")
				}
				return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check idempotency key status")
			}
			if claim.Fingerprint != fingerprint {
				return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrConflictType, "idempotency_key_conflict", "this Idempotency-Key was already used with a different request")
			}
			if claim.Status == database.IdempotencyCompleted {
				return claim, nil
			}
			if h.Now().After(deadline) {
				return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrTemporarilyUnavailable, "idempotency_in_progress", "a request with this Idempotency-Key is still being processed")
			}
		}
	}
}

func (h *BroadcastHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	b, err := h.DB.GetBroadcast(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "broadcast_not_found", "no broadcast found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load broadcast"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, broadcastFromRow(b))
}

func (h *BroadcastHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.BroadcastCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := decodeBroadcastCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}
	rows, err := h.DB.ListBroadcasts(r.Context(), httpx.TenantFromContext(r.Context()), limit+1, after)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list broadcasts"))
		return
	}
	resp := broadcastList{Data: make([]BroadcastResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, broadcastFromRow(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := encodeBroadcastCursor(database.BroadcastCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// HandleListRecipients is bounded/keyset-paginated — never the whole set.
func (h *BroadcastHandler) HandleListRecipients(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.BroadcastRecipientCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := decodeBroadcastRecipientCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}
	rows, err := h.DB.ListBroadcastRecipients(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), limit+1, after)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "broadcast_not_found", "no broadcast found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list broadcast recipients"))
		return
	}
	resp := BroadcastRecipientList{Data: make([]broadcastRecipientResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, broadcastRecipientResource{ID: row.ID, ContactID: row.ContactID, Email: row.Email, Status: row.Status, MessageID: row.MessageID})
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := encodeBroadcastRecipientCursor(database.BroadcastRecipientCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func encodeBroadcastCursor(c database.BroadcastCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeBroadcastCursor(token string) (database.BroadcastCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.BroadcastCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.BroadcastCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.BroadcastCursor{CreatedAt: t, ID: parts[1]}, err
}

func encodeBroadcastRecipientCursor(c database.BroadcastRecipientCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeBroadcastRecipientCursor(token string) (database.BroadcastRecipientCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.BroadcastRecipientCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.BroadcastRecipientCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.BroadcastRecipientCursor{CreatedAt: t, ID: parts[1]}, err
}
