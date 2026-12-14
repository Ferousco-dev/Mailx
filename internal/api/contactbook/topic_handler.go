package contactbook

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/suppression"
)

// TopicHandler serves /v1/topics CRUD and per-topic unsubscribe management
// (Item 15). Uses existing audiences:read and audiences:write scopes.
type TopicHandler struct {
	DB *database.DB
}

func (h *TopicHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 128 {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_topic", "name must be between 1 and 128 characters"))
		return
	}
	if len(strings.TrimSpace(req.Description)) > 500 {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_topic", "description must be at most 500 characters"))
		return
	}
	topic, err := h.DB.CreateTopic(r.Context(), httpx.TenantFromContext(r.Context()), name, req.Description)
	if err != nil {
		if errors.Is(err, database.ErrConflict) {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "topic_already_exists", "a topic with that name already exists"))
			return
		}
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create topic"))
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, topic)
}

func (h *TopicHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	topics, err := h.DB.ListTopics(r.Context(), httpx.TenantFromContext(r.Context()), 200)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list topics"))
		return
	}
	if topics == nil {
		topics = []database.SubscriptionTopic{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": topics})
}

func (h *TopicHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	err := h.DB.DeleteTopic(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "topic_not_found", "no topic found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to delete topic"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *TopicHandler) HandleUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req struct {
		Email string `json:"email"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if _, err := suppression.Normalize(req.Email); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_email", "a valid email address is required"))
		return
	}
	u, err := h.DB.UnsubscribeFromTopic(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), req.Email)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "topic_not_found", "no topic found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to unsubscribe address from topic"))
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, u)
}

func (h *TopicHandler) HandleListUnsubscribes(w http.ResponseWriter, r *http.Request) {
	items, err := h.DB.ListTopicUnsubscribes(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), 200)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "topic_not_found", "no topic found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list topic unsubscribes"))
		return
	}
	if items == nil {
		items = []database.TopicUnsubscribe{}
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]any{"data": items})
}

func (h *TopicHandler) HandleResubscribe(w http.ResponseWriter, r *http.Request) {
	err := h.DB.ResubscribeToTopic(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), r.PathValue("email"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "unsubscribe_not_found", "no topic unsubscribe found for that email"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to resubscribe address"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
