package contactbook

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
)

const MaxAudienceNameLen = 200

// AudienceHandler manages audiences (named groups of existing Contacts) and
// their membership. v0.35 is membership only: no sending, no queue jobs, no
// template/MIME/DKIM/SMTP involvement anywhere in this file.
type AudienceHandler struct{ DB *database.DB }

type createAudienceRequest struct {
	Name string `json:"name"`
}

type updateAudienceRequest struct {
	Name string `json:"name"`
}

type addMemberRequest struct {
	ContactID string `json:"contact_id"`
}

type AudienceResource struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type AudienceList struct {
	Data       []AudienceResource `json:"data"`
	NextCursor *string            `json:"next_cursor"`
}

func audienceFromRow(a database.Audience) AudienceResource {
	return AudienceResource{ID: a.ID, Name: a.Name, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt}
}

func validateAudienceName(name string) *httpx.APIError {
	if strings.TrimSpace(name) == "" {
		return httpx.NewError(httpx.ErrValidation, "invalid_name", "name is required")
	}
	if len(name) > MaxAudienceNameLen {
		return httpx.NewError(httpx.ErrValidation, "invalid_name", fmt.Sprintf("name must be at most %d characters", MaxAudienceNameLen))
	}
	return nil
}

func (h *AudienceHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req createAudienceRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if aerr := validateAudienceName(req.Name); aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	a, err := h.DB.CreateAudience(r.Context(), database.NewAudience{TenantID: httpx.TenantFromContext(r.Context()), Name: req.Name})
	switch {
	case errors.Is(err, database.ErrConflict):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "audience_name_taken", "an audience with this name already exists"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create audience"))
	default:
		httpx.WriteJSON(w, http.StatusCreated, audienceFromRow(a))
	}
}

func (h *AudienceHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	a, err := h.DB.GetAudience(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "audience_not_found", "no audience found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load audience"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, audienceFromRow(a))
}

func (h *AudienceHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req updateAudienceRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if aerr := validateAudienceName(req.Name); aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	a, err := h.DB.UpdateAudience(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), req.Name)
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "audience_not_found", "no audience found with that id"))
	case errors.Is(err, database.ErrConflict):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "audience_name_taken", "an audience with this name already exists"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update audience"))
	default:
		httpx.WriteJSON(w, http.StatusOK, audienceFromRow(a))
	}
}

// HandleDelete removes the audience and its membership rows (DB cascade) —
// never the underlying contacts, suppressions, or any delivery history.
func (h *AudienceHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	err := h.DB.DeleteAudience(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "audience_not_found", "no audience found with that id"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to delete audience"))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *AudienceHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.AudienceCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := decodeAudienceCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}
	rows, err := h.DB.ListAudiences(r.Context(), httpx.TenantFromContext(r.Context()), limit+1, after)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list audiences"))
		return
	}
	resp := AudienceList{Data: make([]AudienceResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, audienceFromRow(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := encodeAudienceCursor(database.AudienceCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

// HandleAddMember requires BOTH the audience and the contact to belong to the
// caller's tenant (enforced in database.AddAudienceMember); a foreign or
// unknown id is 404 either way, never disclosing which.
func (h *AudienceHandler) HandleAddMember(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req addMemberRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if strings.TrimSpace(req.ContactID) == "" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "missing_contact_id", "contact_id is required"))
		return
	}
	tenantID := httpx.TenantFromContext(r.Context())
	err := h.DB.AddAudienceMember(r.Context(), tenantID, r.PathValue("id"), req.ContactID)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "not_found", "the audience or contact was not found"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to add member"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// HandleRemoveMember removes ONLY the membership row: the contact, its
// suppression state, and all historical data are untouched.
func (h *AudienceHandler) HandleRemoveMember(w http.ResponseWriter, r *http.Request) {
	err := h.DB.RemoveAudienceMember(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), r.PathValue("contact_id"))
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "not_found", "the membership was not found"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to remove member"))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *AudienceHandler) HandleListMembers(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.MembershipCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := decodeMembershipCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}
	rows, err := h.DB.ListAudienceMembers(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"), limit+1, after)
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "audience_not_found", "no audience found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list audience members"))
		return
	}
	resp := ContactList{Data: make([]ContactResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, contactFromRow(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := encodeMembershipCursor(database.MembershipCursor{CreatedAt: last.MembershipCreatedAt, ContactID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func encodeAudienceCursor(c database.AudienceCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeAudienceCursor(token string) (database.AudienceCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.AudienceCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.AudienceCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.AudienceCursor{CreatedAt: t, ID: parts[1]}, err
}

func encodeMembershipCursor(c database.MembershipCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ContactID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeMembershipCursor(token string) (database.MembershipCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.MembershipCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.MembershipCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.MembershipCursor{CreatedAt: t, ContactID: parts[1]}, err
}
