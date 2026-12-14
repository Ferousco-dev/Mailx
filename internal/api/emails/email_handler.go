package emails

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/limits"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/dkim"
	maildomain "github.com/Ferousco-dev/mailx/internal/domain"
	"github.com/Ferousco-dev/mailx/internal/emailtemplate"
	"github.com/Ferousco-dev/mailx/internal/idempotency"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/outbound"
	"github.com/Ferousco-dev/mailx/internal/storage"
	"github.com/Ferousco-dev/mailx/internal/tracking"
)

// v0.20 HTTP idempotency tuning. Retention matches the common (e.g.
// Stripe) convention of guaranteeing replay for roughly a day; staleness
// is how long an unfinished claim is trusted before a retry is allowed to
// reclaim it (crash recovery — see database.ClaimIdempotencyKey's doc);
// poll bounds how long a request waits for a GENUINELY CONCURRENT
// duplicate to finish before giving up with 409 rather than blocking
// indefinitely.
const (
	IdempotencyRetention    = 24 * time.Hour
	IdempotencyStaleAfter   = 30 * time.Second
	IdempotencyPollInterval = 100 * time.Millisecond
	IdempotencyPollTimeout  = 5 * time.Second
)

// EmailHandler holds every dependency POST/GET/LIST need. It depends on
// concrete *database.DB/*storage.FileStore (not narrow interfaces): there
// is exactly one implementation of each in this codebase and no test seam
// has needed one yet — an interface here would be speculative.
type EmailHandler struct {
	DB    *database.DB
	store *storage.FileStore
	// DKIM signs accepted messages; nil disables signing (tests only: NewServer
	// requires it).
	DKIM *dkim.Service
	now  func() time.Time
	// Abuse holds outbound Abuse controls; nil disables them.
	Abuse *limits.AbuseControls
	// MsgDomain is the right-hand side of generated Message-IDs (RFC 5322 3.6.4:
	// a domain of the generating host). It is MailX's infrastructure hostname,
	// never a tenant domain, and defaults to the local development identity.
	MsgDomain string
	// BatchBudget bounds POST /v1/emails/batch's whole per-item loop; see
	// batchProcessingBudget's doc. A field (defaulted in newEmailHandler,
	// like now above) rather than a bare constant so tests can exercise
	// the timeout path deterministically without a real multi-second wait.
	BatchBudget     time.Duration
	TrackingSecret  []byte
	TrackingBaseURL string
}

// recipientLimit is the per-message recipient cap: the abuse policy's value when
// configured, otherwise the built-in default.
func (h *EmailHandler) recipientLimit() int {
	if h.Abuse != nil && h.Abuse.Policy.MaxRecipientsPerMessage > 0 {
		return h.Abuse.Policy.MaxRecipientsPerMessage
	}
	return defaultMaxRecipients
}

// renderTemplate loads templateID (tenant-scoped) and substitutes variables.
// Rendering happens here, once, before outbound.Build/DKIM — never again at
// delivery or retry time (see docs/design/design-v0.33.md).
func (h *EmailHandler) renderTemplate(ctx context.Context, tenantID, templateID string, variables map[string]string) (emailtemplate.Rendered, *httpx.APIError) {
	t, err := h.DB.GetTemplate(ctx, tenantID, templateID)
	if errors.Is(err, database.ErrNotFound) {
		return emailtemplate.Rendered{}, httpx.NewError(httpx.ErrNotFoundType, "template_not_found", "no template found with that id")
	}
	if err != nil {
		return emailtemplate.Rendered{}, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load template")
	}
	rendered, err := emailtemplate.Render(t.Subject, t.Text, t.HTML, variables)
	if err != nil {
		return emailtemplate.Rendered{}, httpx.NewError(httpx.ErrValidation, "template_render_failed", "rendered content exceeds the maximum size")
	}
	return rendered, nil
}

const defaultMessageIDDomain = "mailx.local"

// messageID is the ONE place a Message-ID is built, used for both the message
// header and the stored metadata so they can never differ. It is generated before
// DKIM signing, so the signature covers it and no stored byte changes afterwards.
func (h *EmailHandler) messageID(id string) string {
	return "<" + id + "@" + h.MsgDomain + ">"
}

func NewEmailHandler(db *database.DB, store *storage.FileStore) *EmailHandler {
	return &EmailHandler{DB: db, store: store, now: func() time.Time { return time.Now().UTC() }, MsgDomain: defaultMessageIDDomain, BatchBudget: batchProcessingBudget}
}

// HandleSend implements POST /v1/emails. See the v0.18 report's "Acceptance
// contract" section for exactly what the 202 this returns does and does
// not mean; in short, it means the message is durably recorded and MailX
// has durable responsibility for eventually attempting it — nothing about
// SMTP delivery, inbox placement, or Redis having received it yet.
func (h *EmailHandler) HandleSend(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}

	// Validated up front, cheaply, before touching the body: an
	// idempotency key is entirely optional (see the v0.20 report's
	// "required vs optional" decision), but if one is supplied it must be
	// well-formed before any other work happens.
	idemKey := r.Header.Get("Idempotency-Key")
	if idemKey != "" {
		if err := idempotency.ValidateKey(idemKey); err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_idempotency_key", err.Error()))
			return
		}
	}

	var req sendEmailRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON: "+err.Error()))
		return
	}

	now := h.now()
	scheduledAt, verr := req.validate(now, h.recipientLimit())
	if verr != nil {
		httpx.WriteError(w, r, verr)
		return
	}

	tenantID := httpx.TenantFromContext(r.Context())
	resp, replayed, aerr := h.acceptOne(r.Context(), tenantID, req, idemKey, now, scheduledAt)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	httpx.WriteJSON(w, http.StatusAccepted, resp)
}

// acceptOne runs the entire per-message acceptance pipeline that used to
// live inline in handleSend — template render, build, From-domain
// authorization + DKIM signing, recipient suppression check, idempotency
// claim, abuse controls, FileStore write, and the durable InsertMessage —
// and is now shared by handleSend (one HTTP request, one email) and
// handleSendBatch (one HTTP request, N independent emails, v0.41). It
// never writes to an http.ResponseWriter: every failure is returned as an
// *apiError so a batch caller can attribute it to the right item instead
// of it corrupting a shared response. Every ordering guarantee documented
// inline below (idempotency claim after validation, abuse controls after
// the claim, FileStore before the DB transaction, etc.) is unchanged from
// the pre-v0.41 handleSend and applies per item, independently.
func (h *EmailHandler) acceptOne(ctx context.Context, tenantID string, req sendEmailRequest, idemKey string, now, scheduledAt time.Time) (resp Email, replayed bool, apiErr *httpx.APIError) {
	id, err := storage.NewID()
	if err != nil {
		return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to generate message id")
	}

	// PR review fix: an already-COMPLETED replay is checked here, BEFORE
	// template lookup/rendering below. Previously a retry with the same
	// Idempotency-Key and an unchanged fingerprint could still fail with
	// template_not_found/a render error if the template was edited or
	// deleted after the original request was accepted — contradicting the
	// documented replay contract (the fingerprint is on req, never on
	// rendered output, precisely so template mutation can't affect a
	// replay). This is a cheap read-only check, not a claim: if nothing is
	// completed yet, request processing continues exactly as before and the
	// existing late resolveIdempotency call still claims/polls as usual.
	if idemKey != "" {
		if fingerprint, ferr := idempotency.Fingerprint(req); ferr == nil {
			if r, ok := h.ReplayIfCompleted(ctx, tenantID, idempotency.OperationEmailsCreate, idemKey, fingerprint); ok {
				return r, true, nil
			}
		}
	}

	subject, text, html := req.Subject, req.Text, req.HTML
	if req.TemplateID != "" {
		rendered, terr := h.renderTemplate(ctx, tenantID, req.TemplateID, req.Variables)
		if terr != nil {
			return Email{}, false, terr
		}
		subject, text, html = rendered.Subject, rendered.Text, rendered.HTML
	}
	if req.TrackOpens || req.TrackClicks {
		primary := ""
		if len(req.To) > 0 {
			primary = req.To[0]
		}
		tracked, terr := h.InjectTracking(tenantID, id, primary, html, req.TrackOpens, req.TrackClicks)
		if terr != nil {
			return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to inject tracking")
		}
		html = tracked
	}

	// req itself (never subject/text/html above) is what idempotency.Fingerprint
	// hashes below: it always carries template_id+variables, never rendered
	// output, so editing a template between an accepted request and a retry
	// with the same Idempotency-Key does not change the fingerprint — the retry
	// correctly replays the ORIGINAL accepted (already-rendered) message rather
	// than re-rendering or conflicting.
	if req.TopicID != "" {
		if _, err := h.DB.GetTopic(ctx, tenantID, req.TopicID); err != nil {
			if errors.Is(err, database.ErrNotFound) {
				return Email{}, false, httpx.NewError(httpx.ErrNotFoundType, "topic_not_found", "no topic found with that id")
			}
			return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load topic")
		}
	}
	var unsubURL, unsubMailto string
	if req.Unsubscribe {
		// No default mailto: nothing at MailX reads replies to it, so only a
		// sender-supplied address that the sender handles is advertised.
		if req.UnsubscribeMailto != "" {
			unsubMailto, _ = normalizeUnsubscribeMailto(req.UnsubscribeMailto)
		}
		if h.TrackingBaseURL != "" && len(h.TrackingSecret) > 0 && len(req.To) > 0 {
			tok, terr := tracking.Sign(h.TrackingSecret, tracking.Payload{
				Kind:      tracking.KindUnsubscribe,
				TenantID:  tenantID,
				MessageID: id,
				Recipient: req.To[0],
				TopicID:   req.TopicID,
				ExpiresAt: now.Add(tracking.DefaultUnsubscribeTTL).Unix(),
			})
			if terr != nil {
				return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to sign unsubscribe link")
			}
			unsubURL = strings.TrimRight(h.TrackingBaseURL, "/") + "/unsubscribe/" + tok
		}
	}

	attachments := req.attachments
	if len(req.Attachments) > 0 {
		decoded, aerr := decodeAndValidateAttachments(req.Attachments)
		if aerr != nil {
			return Email{}, false, aerr
		}
		attachments = decoded
	}

	built, err := outbound.Build(outbound.Request{
		From: req.From, To: req.To, Cc: req.Cc, Bcc: req.Bcc,
		EnvelopeRecipients: req.envelopeRecipients,
		ReplyTo:            req.ReplyTo,
		Subject:            subject, Text: text, HTML: html,
		Attachments: attachments,
		Headers:     req.Headers,
		MessageID:   h.messageID(id), Date: now,
		ListUnsubscribeURL:      unsubURL,
		ListUnsubscribeMailto:   unsubMailto,
		ListUnsubscribeOneClick: unsubURL != "",
	})
	if err != nil {
		return Email{}, false, httpx.NewError(httpx.ErrValidation, "invalid_message", err.Error())
	}
	if !sameDeliveryDomain(built.Envelope) {
		return Email{}, false, httpx.NewError(httpx.ErrValidation, "mixed_recipient_domains", "all recipients must share one domain for this MailX version")
	}

	fromDomain, raw, aerr := h.authorizeAndSign(ctx, tenantID, built.From, built.Raw)
	if aerr != nil {
		return Email{}, false, aerr
	}
	deliverable, aerr := h.checkRecipientsForAcceptance(ctx, tenantID, built.Envelope, req.TopicID)
	if aerr != nil {
		return Email{}, false, aerr
	}

	parsed, err := mail.ParseMessage(raw)
	if err != nil {
		// Build produced something MailX's own parser rejects — a bug in
		// the builder, never a client input problem.
		return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to finalize message")
	}

	// Idempotency claim happens HERE — after every validation step above
	// has already succeeded, so a malformed/invalid request never
	// consumes the key (a corrected retry with the same key can still
	// proceed normally), but BEFORE the FileStore write, so a request
	// that loses the ownership race (a genuine concurrent duplicate)
	// never does that work at all. See internal/database.
	// ClaimIdempotencyKey's doc for the concurrency design; PostgreSQL,
	// not this handler, is what actually arbitrates concurrent claims.
	var idemCompletion *database.IdempotencyCompletion
	var idemClaimedAt time.Time
	if idemKey != "" {
		fingerprint, ferr := idempotency.Fingerprint(req)
		if ferr != nil {
			return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to fingerprint request")
		}
		r, handled, claimedAt, herr := h.resolveIdempotency(ctx, tenantID, idemKey, fingerprint, now)
		if herr != nil {
			return Email{}, false, herr
		}
		if handled {
			return r, true, nil
		}
		idemClaimedAt = claimedAt
		idemCompletion = &database.IdempotencyCompletion{Operation: idempotency.OperationEmailsCreate, IdempotencyKey: idemKey, Fingerprint: fingerprint}
	}

	// Abuse controls run only for a request that will really create a message:
	// replays (handled above) and 409s never reach here, so they are never
	// charged. A refusal releases the idempotency claim it owns.
	if aerr := h.admitSend(ctx, tenantID, deliverable); aerr != nil {
		h.releaseClaim(tenantID, idemCompletion, idemClaimedAt)
		return Email{}, false, aerr
	}

	// FileStore write happens BEFORE the durable DB transaction: if this
	// fails, nothing durable references `id` yet (safe to just error out).
	// If it succeeds but the DB transaction below fails, `id` is an
	// orphaned-but-harmless file — nothing ever points a client or a
	// worker at it. The reverse (a DB row with no backing file) can never
	// happen, which is the property that matters: the API never accepts a
	// message it cannot actually construct into deliverable bytes.
	record := storage.MessageRecord{
		ID: id, ReceivedAt: now,
		Envelope: mail.Envelope{MailFrom: built.From, Recipients: built.Envelope},
		Message:  parsed,
	}
	if err := h.store.Save(record); err != nil {
		return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to persist message")
	}

	recipients := make([]database.RecipientInput, 0, len(built.To)+len(built.Cc)+len(built.Bcc))
	recipients = appendRoleRecipients(recipients, built.To, "to")
	recipients = appendRoleRecipients(recipients, built.Cc, "cc")
	recipients = appendRoleRecipients(recipients, built.Bcc, "bcc")

	msg, err := h.DB.InsertMessage(ctx, database.NewMessage{
		ID: id, TenantID: tenantID, MailFrom: built.From, FromHeader: req.From,
		Subject: subject, MessageIDHeader: h.messageID(id),
		Recipients: recipients, AvailableAt: scheduledAt, IdempotencyCompletion: idemCompletion,
		SenderDomain: fromDomain, UnbilledRecipients: len(recipients) - deliverable,
		Tags: req.Tags, TopicID: req.TopicID,
	})
	if errors.Is(err, database.ErrPlanLimit) {
		// Out of free emails and credit, decided in the same transaction
		// that would have recorded the email. Nothing durable exists, so
		// remove the content written above (deliver and forget: no mail
		// may sit on disk without a row that will purge it) and free the
		// idempotency claim so a retry after a top-up can succeed.
		if derr := h.store.Delete(id); derr != nil {
			h.Abuse.Logger().Error("plan_limit_content_cleanup_failed", "message_id", id, "error", derr.Error())
		}
		h.releaseClaim(tenantID, idemCompletion, idemClaimedAt)
		return Email{}, false, subscriptions.PlanLimitAPIError(err, true)
	}
	if errors.Is(err, database.ErrSenderNotAuthorized) { // domain removed after the pre-check
		if derr := h.store.Delete(id); derr != nil {
			h.Abuse.Logger().Error("send_error_content_cleanup_failed", "message_id", id, "error", derr.Error())
		}
		h.releaseClaim(tenantID, idemCompletion, idemClaimedAt)
		return Email{}, false, httpx.NewError(httpx.ErrForbidden, "from_domain_not_authorized", "the From domain is not a verified domain of this account")
	}
	if err != nil {
		// Lost the completion race for our OWN idempotency claim: someone
		// else (a reclaimer after we stalled past the staleness window)
		// finished first. If they were retrying the exact same payload as
		// us (same fingerprint), that is not really a conflict — it is
		// exactly the "genuinely concurrent identical retry" case this
		// feature exists for, so replay THEIR result instead of failing
		// a request that would otherwise have succeeded.
		if idemCompletion != nil && errors.Is(err, database.ErrConflict) {
			if r, ok := h.ReplayIfCompleted(ctx, tenantID, idemCompletion.Operation, idemCompletion.IdempotencyKey, idemCompletion.Fingerprint); ok {
				if derr := h.store.Delete(id); derr != nil {
					h.Abuse.Logger().Error("send_replay_content_cleanup_failed", "message_id", id, "error", derr.Error())
				}
				return r, true, nil
			}
		}
		// Clean up the uncommitted message content on disk and release our
		// idempotency claim so retries are not stalled (Audit M15). A commit
		// error can be ambiguous (connection lost after Postgres committed),
		// so only delete when the row is confirmed absent: deleting the
		// content of a saved message would leave a job that can never load.
		if !h.messageRowExists(tenantID, id) {
			if derr := h.store.Delete(id); derr != nil {
				h.Abuse.Logger().Error("send_error_content_cleanup_failed", "message_id", id, "error", derr.Error())
			}
		}
		if !errors.Is(err, database.ErrConflict) {
			h.releaseClaim(tenantID, idemCompletion, idemClaimedAt)
		}
		// The outbox insert is part of the SAME transaction as the
		// message/recipients: a failure here durably rolls back
		// everything, so the "no orphaned DB row" guarantee holds even
		// though outbox is a separate table.
		return Email{}, false, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to durably record message")
	}

	res := emailFromRow(msg, recipientsFromInputs(id, recipients))
	res.Tags = req.Tags
	for _, a := range attachments {
		res.Attachments = append(res.Attachments, EmailAttachment{
			Filename:    a.Filename,
			ContentType: a.ContentType,
			SizeBytes:   len(a.Content),
			ContentID:   a.ContentID,
		})
	}
	return res, false, nil
}

// resolveIdempotency claims (tenantID, operation, idemKey) or discovers
// who already holds it. handled=true means the caller must respond
// immediately with resp (a replay) or err (a conflict/timeout) and must
// NOT proceed to create a message; handled=false means the caller now
// owns the claim and must complete it via IdempotencyCompletion.
func (h *EmailHandler) resolveIdempotency(ctx context.Context, tenantID, idemKey, fingerprint string, now time.Time) (resp Email, handled bool, claimedAt time.Time, err *httpx.APIError) {
	claim, owned, dbErr := h.DB.ClaimIdempotencyKey(ctx, tenantID, idempotency.OperationEmailsCreate, idemKey, fingerprint,
		now.Add(IdempotencyRetention), now.Add(-IdempotencyStaleAfter))
	if dbErr != nil {
		return Email{}, false, time.Time{}, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to process idempotency key")
	}
	if owned {
		return Email{}, false, claim.CreatedAt, nil
	}

	if claim.Fingerprint != fingerprint {
		// Never echo the original request back — only confirm reuse
		// happened, not what the original payload contained.
		return Email{}, true, time.Time{}, httpx.NewError(httpx.ErrConflictType, "idempotency_key_conflict",
			"this Idempotency-Key was already used with a different request")
	}

	if claim.Status == database.IdempotencyInProgress {
		var perr *httpx.APIError
		claim, perr = h.pollIdempotencyCompletion(ctx, tenantID, idemKey, fingerprint)
		if perr != nil {
			return Email{}, true, time.Time{}, perr
		}
		if claim.Fingerprint != fingerprint {
			return Email{}, true, time.Time{}, httpx.NewError(httpx.ErrConflictType, "idempotency_key_conflict",
				"this Idempotency-Key was already used with a different request")
		}
	}

	// claim.Status == completed here (poll only returns on completion or
	// a timeout error above) — replay the CURRENT resource state (see
	// the v0.20 report's "resource evolution" decision: a replay reflects
	// where the resource is now, e.g. delivered instead of queued, not a
	// frozen snapshot of the original 202 body; only the id and the 202
	// status code itself are guaranteed stable across replays).
	resp, ok := h.loadReplay(ctx, tenantID, claim)
	if !ok {
		return Email{}, true, time.Time{}, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load the original result for this idempotency key")
	}
	return resp, true, time.Time{}, nil
}

// ReplayIfCompleted is the recovery path for a caller that lost the
// completion race for its OWN claim (see handleSend's InsertMessage error
// handling): if the current claim holder finished with the SAME
// fingerprint, this was a genuinely concurrent identical retry, not a
// real conflict, so its result is replayed rather than surfacing an error
// for a request that would otherwise have succeeded.
func (h *EmailHandler) ReplayIfCompleted(ctx context.Context, tenantID, operation, idemKey, fingerprint string) (Email, bool) {
	claim, err := h.DB.GetIdempotencyKey(ctx, tenantID, operation, idemKey)
	if err != nil || claim.Status != database.IdempotencyCompleted || claim.Fingerprint != fingerprint {
		return Email{}, false
	}
	return h.loadReplay(ctx, tenantID, claim)
}

func (h *EmailHandler) loadReplay(ctx context.Context, tenantID string, claim database.IdempotencyRecord) (Email, bool) {
	if claim.ResourceID == nil {
		return Email{}, false
	}
	msg, err := h.DB.GetMessage(ctx, tenantID, *claim.ResourceID)
	if err != nil {
		return Email{}, false
	}
	recipients, err := h.DB.ListRecipients(ctx, msg.ID)
	if err != nil {
		return Email{}, false
	}
	return emailFromRow(msg, recipients), true
}

// pollIdempotencyCompletion waits, bounded, for a genuinely concurrent
// duplicate request to finish — never indefinitely, and it stops early if
// ctx is canceled (the client gave up, so this request should too).
func (h *EmailHandler) pollIdempotencyCompletion(ctx context.Context, tenantID, idemKey, fingerprint string) (database.IdempotencyRecord, *httpx.APIError) {
	deadline := h.now().Add(IdempotencyPollTimeout)
	ticker := time.NewTicker(IdempotencyPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrTemporarilyUnavailable, "idempotency_in_progress",
				"a request with this Idempotency-Key is still being processed")
		case <-ticker.C:
			claim, err := h.DB.GetIdempotencyKey(ctx, tenantID, idempotency.OperationEmailsCreate, idemKey)
			if err != nil {
				if errors.Is(err, database.ErrNotFound) {
					return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrTemporarilyUnavailable, "idempotency_in_progress",
						"the prior request with this Idempotency-Key did not complete; retry shortly")
				}
				return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check idempotency key status")
			}
			if claim.Fingerprint != fingerprint {
				return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrConflictType, "idempotency_key_conflict",
					"this Idempotency-Key was already used with a different request")
			}
			if claim.Status == database.IdempotencyCompleted {
				return claim, nil
			}
			if h.now().After(deadline) {
				return database.IdempotencyRecord{}, httpx.NewError(httpx.ErrConflictType, "idempotency_in_progress",
					"a request with this Idempotency-Key is still being processed; retry shortly")
			}
		}
	}
}

// The current queue schedules one delivery request per message, and the
// delivery engine requires every envelope recipient to match its domain.
// Reject unsupported mixed-domain sends before persistence or acceptance.
func sameDeliveryDomain(recipients []string) bool {
	if len(recipients) == 0 {
		return false
	}
	first := recipientDeliveryDomain(recipients[0])
	for _, recipient := range recipients[1:] {
		if !strings.EqualFold(first, recipientDeliveryDomain(recipient)) {
			return false
		}
	}
	return true
}

func recipientDeliveryDomain(recipient string) string {
	at := strings.LastIndexByte(recipient, '@')
	if at < 0 {
		return ""
	}
	return strings.TrimSuffix(recipient[at+1:], ">")
}

func appendRoleRecipients(out []database.RecipientInput, addrs []string, role string) []database.RecipientInput {
	r := role
	for _, a := range addrs {
		out = append(out, database.RecipientInput{Address: a, HeaderKind: &r})
	}
	return out
}

// recipientsFromInputs lets handleSend build its response from the exact
// recipients it just sent to InsertMessage, without a second DB round
// trip just to re-read what this same request already knows.
func recipientsFromInputs(messageID string, in []database.RecipientInput) []database.Recipient {
	out := make([]database.Recipient, 0, len(in))
	for _, r := range in {
		out = append(out, database.Recipient{MessageID: messageID, Address: r.Address, HeaderKind: r.HeaderKind})
	}
	return out
}

// HandleGet implements GET /v1/emails/{id}: tenant-scoped lookup, full
// resource including html/text while the message is in flight
// (re-derived from FileStore's raw MIME; see email.go's doc on why the
// list endpoint does not do this). After delivery ends only the receipt
// remains and content_deleted is true.
func (h *EmailHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	tenantID := httpx.TenantFromContext(r.Context())

	msg, err := h.DB.GetMessage(r.Context(), tenantID, id)
	if err != nil {
		if errors.Is(err, database.ErrNotFound) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "email_not_found", "no email found with that id"))
			return
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load email"))
		return
	}
	recipients, err := h.DB.ListRecipients(r.Context(), msg.ID)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load recipients"))
		return
	}

	resource := emailFromRow(msg, recipients)
	if tags, err := h.DB.ListMessageTags(r.Context(), msg.ID); err == nil && len(tags) > 0 {
		resource.Tags = tags
	}
	// Body is only available while the message is in flight: once its
	// content is forgotten there is nothing to load (v0.48).
	if resource.ContentDeleted {
		httpx.WriteJSON(w, http.StatusOK, resource)
		return
	}
	if loaded, err := h.store.Load(msg.ID); err == nil {
		if parsed, err := mail.ParseMessage(string(loaded.Raw)); err == nil {
			if parsed.TextBody != "" {
				resource.Text = &parsed.TextBody
			}
			if parsed.HTMLBody != "" {
				resource.HTML = &parsed.HTMLBody
			}
			for _, a := range parsed.Attachments {
				resource.Attachments = append(resource.Attachments, EmailAttachment{
					Filename:    a.Filename,
					ContentType: a.ContentType,
					SizeBytes:   len(a.Content),
					ContentID:   a.ContentID,
				})
			}
		}
	}
	httpx.WriteJSON(w, http.StatusOK, resource)
}

// HandleList implements GET /v1/emails: tenant-scoped, cursor-paginated,
// optionally filtered by status. See email_types.go for cursor encoding.
func (h *EmailHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	tenantID := httpx.TenantFromContext(r.Context())
	q := r.URL.Query()

	limit := httpx.DefaultLimit
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}

	var after *database.MessageCursor
	if raw := q.Get("cursor"); raw != "" {
		c, err := decodeCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}

	var status *database.MessageStatus
	if raw := q.Get("status"); raw != "" {
		s := database.MessageStatus(raw)
		if !s.Valid() {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_status", "unrecognized status filter"))
			return
		}
		status = &s
	}

	var tagFilter *database.MessageTag
	if raw := q.Get("tag"); raw != "" {
		name, val, ok := strings.Cut(raw, ":")
		if !ok {
			name, val, ok = strings.Cut(raw, "=")
		}
		if !ok || strings.TrimSpace(name) == "" || strings.TrimSpace(val) == "" {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tag_filter", "tag filter must be in name:value format"))
			return
		}
		tf := database.MessageTag{Name: strings.TrimSpace(name), Value: strings.TrimSpace(val)}
		if err := database.ValidateMessageTags([]database.MessageTag{tf}); err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_tag_filter", err.Error()))
			return
		}
		tagFilter = &tf
	}

	rows, err := h.DB.ListMessagesFiltered(r.Context(), tenantID, status, tagFilter, limit, after)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list emails"))
		return
	}

	ids := make([]string, len(rows))
	for i, msg := range rows {
		ids[i] = msg.ID
	}
	recipients, err := h.DB.ListRecipientsForMessages(r.Context(), ids)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list emails"))
		return
	}
	tagsByMsg, err := h.DB.ListMessageTagsForMessages(r.Context(), ids)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list emails"))
		return
	}
	resp := EmailList{Data: make([]Email, 0, len(rows))}
	for _, msg := range rows {
		e := emailFromRow(msg, recipients[msg.ID])
		e.Tags = tagsByMsg[msg.ID]
		resp.Data = append(resp.Data, e)
	}
	if len(rows) == limit {
		last := rows[len(rows)-1]
		cursor := encodeCursor(database.MessageCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &cursor
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// authorizeAndSign enforces verified-From and signs the final message bytes. It
// writes the error response itself and reports ok=false when the request must
// stop. Verified-From (v0.26): the RFC 5322 From domain must be a domain this
// tenant owns and has verified, EXACTLY (no parent/subdomain inference; see
// internal/domain). It runs before the idempotency claim, the FileStore write
// and every durable insert, so an unauthorized sender is never accepted
// responsibility for. The SMTP MAIL FROM is the same address today (envelope
// sender), so both identities are authorized; bounce/return-path architecture is
// unchanged. Signing happens at the point the message bytes become final: what
// is signed here is exactly what is stored, queued and transmitted. A domain
// with an active DKIM key must sign; any key failure refuses the message rather
// than sending it unsigned. No key means DKIM is not set up for the domain.
func (h *EmailHandler) authorizeAndSign(ctx context.Context, tenantID, envelopeFrom, raw string) (fromDomain, signed string, apiErr *httpx.APIError) {
	fromDomain, err := maildomain.FromDomain(envelopeFrom)
	if err != nil {
		return "", "", httpx.NewError(httpx.ErrValidation, "invalid_from", "the From address does not have a valid domain")
	}
	if _, err := h.DB.VerifiedSenderDomain(ctx, tenantID, fromDomain); err != nil {
		if errors.Is(err, database.ErrNotFound) {
			return "", "", httpx.NewError(httpx.ErrForbidden, "from_domain_not_authorized", "the From domain is not a verified domain of this account")
		}
		return "", "", httpx.NewError(httpx.ErrInternal, "internal_error", "failed to authorize sender")
	}
	if h.DKIM == nil {
		return fromDomain, raw, nil
	}
	out, _, serr := h.DKIM.SignMessage(ctx, tenantID, fromDomain, []byte(raw))
	if serr != nil {
		return "", "", httpx.NewError(httpx.ErrTemporarilyUnavailable, "dkim_signing_unavailable", "message signing is unavailable for this domain right now; retry later")
	}
	return fromDomain, string(out), nil
}

// messageRowExists reports whether the message row was committed. It uses
// its own short context because the request context may already be done.
// When the answer is unknown it reports true, so content is kept.
func (h *EmailHandler) messageRowExists(tenantID, id string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := h.DB.GetMessage(ctx, tenantID, id)
	return !errors.Is(err, database.ErrNotFound)
}
