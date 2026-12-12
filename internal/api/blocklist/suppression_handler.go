package blocklist

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/observability"
	"github.com/Ferousco-dev/mailx/internal/suppression"
)

// SuppressionHandler manages a tenant's recipient suppression list. Everything is
// tenant-scoped in the query itself, so another tenant's entries are
// indistinguishable from missing ones (404), and no response carries tenant ids,
// SQL text or other internal state.
type SuppressionHandler struct {
	DB      *database.DB
	Metrics *observability.Metrics
}

type createSuppressionRequest struct {
	Email  string `json:"email"`
	Reason string `json:"reason"`
}

type SuppressionResource struct {
	ID             string    `json:"id"`
	Email          string    `json:"email"`
	Reason         string    `json:"reason"`
	Source         string    `json:"source"`
	MessageID      *string   `json:"message_id,omitempty"`
	SMTPCode       *int      `json:"smtp_code,omitempty"`
	EnhancedStatus *string   `json:"enhanced_status,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type SuppressionList struct {
	Data       []SuppressionResource `json:"data"`
	NextCursor *string               `json:"next_cursor"`
}

func suppressionFromRow(s database.Suppression) SuppressionResource {
	return SuppressionResource{ID: s.ID, Email: s.Email, Reason: string(s.Reason), Source: string(s.Source),
		MessageID: s.MessageID, SMTPCode: s.SMTPCode, EnhancedStatus: s.EnhancedStatus, CreatedAt: s.CreatedAt}
}

// HandleCreate is idempotent by construction: suppressing an address that is
// already suppressed returns the EXISTING entry unchanged (200), never an error and
// never a second row, so client retries and concurrent requests are safe. A new
// entry is 201.
func (h *SuppressionHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req createSuppressionRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	reason, err := suppression.ParseAPIReason(req.Reason)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_reason", "reason must be \"manual\""))
		return
	}
	created, wasCreated, err := h.DB.CreateSuppression(r.Context(), database.NewSuppression{
		TenantID: httpx.TenantFromContext(r.Context()), Email: req.Email, Reason: reason, Source: suppression.SourceAPI,
	})
	switch {
	case errors.Is(err, database.ErrInvalidSuppression):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_email", "email must be a plain ASCII address such as person@example.com"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create suppression"))
	case wasCreated:
		h.Metrics.SuppressionWrite(string(reason), string(suppression.SourceAPI))
		httpx.WriteJSON(w, http.StatusCreated, suppressionFromRow(created))
	default:
		httpx.WriteJSON(w, http.StatusOK, suppressionFromRow(created))
	}
}

func (h *SuppressionHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	s, err := h.DB.GetSuppression(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "suppression_not_found", "no suppression found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load suppression"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, suppressionFromRow(s))
}

// HandleDelete removes the entry (hard delete) so future sends may be attempted.
// It changes no history: past messages, attempts and events are untouched and
// nothing is re-queued.
func (h *SuppressionHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	err := h.DB.DeleteSuppression(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "suppression_not_found", "no suppression found with that id"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to delete suppression"))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *SuppressionHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.SuppressionCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := DecodeSuppressionCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}
	rows, err := h.DB.ListSuppressions(r.Context(), httpx.TenantFromContext(r.Context()), limit+1, after, r.URL.Query().Get("email"))
	if errors.Is(err, database.ErrInvalidSuppression) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_email", "email must be a plain ASCII address such as person@example.com"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list suppressions"))
		return
	}
	resp := SuppressionList{Data: make([]SuppressionResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, suppressionFromRow(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := EncodeSuppressionCursor(database.SuppressionCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func EncodeSuppressionCursor(c database.SuppressionCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func DecodeSuppressionCursor(token string) (database.SuppressionCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.SuppressionCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.SuppressionCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.SuppressionCursor{CreatedAt: t, ID: parts[1]}, err
}
