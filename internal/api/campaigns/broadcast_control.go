package campaigns

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
)

func (h *BroadcastHandler) HandleCancel(w http.ResponseWriter, r *http.Request) {
	b, err := h.DB.CancelBroadcast(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if err != nil {
		httpx.WriteError(w, r, broadcastControlError(err))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, broadcastFromRow(b))
}

func (h *BroadcastHandler) HandleReschedule(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req struct {
		SendAt *string `json:"send_at"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body must contain one JSON object"))
		return
	}
	if req.SendAt == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "missing_send_at", "send_at is required"))
		return
	}
	sendAt, aerr := httpx.ParseSendAt(req.SendAt, h.Now())
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	b, err := h.DB.RescheduleBroadcast(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), *sendAt)
	if err != nil {
		httpx.WriteError(w, r, broadcastControlError(err))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, broadcastFromRow(b))
}

func broadcastControlError(err error) *httpx.APIError {
	switch {
	case errors.Is(err, database.ErrNotFound):
		return httpx.NewError(httpx.ErrNotFoundType, "broadcast_not_found", "no broadcast found with that id")
	case errors.Is(err, database.ErrBroadcastStateConflict):
		return httpx.NewError(httpx.ErrConflictType, "broadcast_state_conflict", "the broadcast cannot be changed in its current state")
	case errors.Is(err, database.ErrInvalidBroadcastSchedule):
		return httpx.NewError(httpx.ErrValidation, "invalid_send_at", "send_at must be in the future")
	default:
		return httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update broadcast")
	}
}
