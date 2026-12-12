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

	"github.com/Ferousco-dev/mailx/internal/contact"
	"github.com/Ferousco-dev/mailx/internal/database"
)

// ContactHandler manages a tenant's contacts: "this tenant knows this
// recipient", independent of suppressions and message recipients. Every
// query is tenant-scoped; another tenant's contact is indistinguishable
// from a missing one (404).
type ContactHandler struct{ DB *database.DB }

type createContactRequest struct {
	Email      string            `json:"email"`
	Name       string            `json:"name"`
	Attributes map[string]string `json:"attributes"`
}

type updateContactRequest struct {
	Email      *string           `json:"email"`
	Name       *string           `json:"name"`
	Attributes map[string]string `json:"attributes"`
}

type ContactResource struct {
	ID         string            `json:"id"`
	Email      string            `json:"email"`
	Name       string            `json:"name"`
	Attributes map[string]string `json:"attributes"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

type ContactList struct {
	Data       []ContactResource `json:"data"`
	NextCursor *string           `json:"next_cursor"`
}

func contactFromRow(c database.Contact) ContactResource {
	attrs := c.Attributes
	if attrs == nil {
		attrs = map[string]string{}
	}
	return ContactResource{ID: c.ID, Email: c.Email, Name: c.Name, Attributes: attrs, CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt}
}

func (h *ContactHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req createContactRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if aerr := validateContactInput(req.Name, req.Attributes); aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	c, err := h.DB.CreateContact(r.Context(), database.NewContact{
		TenantID: httpx.TenantFromContext(r.Context()), Email: req.Email, Name: req.Name, Attributes: req.Attributes,
	})
	switch {
	case errors.Is(err, database.ErrInvalidContact):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_email", "email must be a plain ASCII address such as person@example.com"))
	case errors.Is(err, database.ErrConflict):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "contact_exists", "a contact with this email already exists"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create contact"))
	default:
		httpx.WriteJSON(w, http.StatusCreated, contactFromRow(c))
	}
}

func (h *ContactHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	c, err := h.DB.GetContact(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "contact_not_found", "no contact found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load contact"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, contactFromRow(c))
}

func (h *ContactHandler) HandleUpdate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req updateContactRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	name := ""
	if req.Name != nil {
		name = *req.Name
	}
	if aerr := validateContactInput(name, req.Attributes); aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	tenantID := httpx.TenantFromContext(r.Context())
	c, err := h.DB.UpdateContact(r.Context(), tenantID, r.PathValue("id"), database.ContactUpdate{
		Email: req.Email, Name: req.Name, Attributes: req.Attributes,
	})
	switch {
	case errors.Is(err, database.ErrInvalidContact):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_email", "email must be a plain ASCII address such as person@example.com"))
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "contact_not_found", "no contact found with that id"))
	case errors.Is(err, database.ErrConflict):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "contact_exists", "a contact with this email already exists"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to update contact"))
	default:
		httpx.WriteJSON(w, http.StatusOK, contactFromRow(c))
	}
}

// HandleDelete is a hard delete. It touches only the contact row: no
// suppression, no message/delivery/feedback history is affected.
func (h *ContactHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	err := h.DB.DeleteContact(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "contact_not_found", "no contact found with that id"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to delete contact"))
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *ContactHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.ContactCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		c, err := decodeContactCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &c
	}
	rows, err := h.DB.ListContacts(r.Context(), httpx.TenantFromContext(r.Context()), limit+1, after)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list contacts"))
		return
	}
	resp := ContactList{Data: make([]ContactResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, contactFromRow(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := encodeContactCursor(database.ContactCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func validateContactInput(name string, attrs map[string]string) *httpx.APIError {
	if err := contact.ValidateName(name); err != nil {
		return httpx.NewError(httpx.ErrValidation, "name_too_long", err.Error())
	}
	if err := contact.ValidateAttributes(attrs); err != nil {
		return httpx.NewError(httpx.ErrValidation, "invalid_attributes", err.Error())
	}
	return nil
}

func encodeContactCursor(c database.ContactCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeContactCursor(token string) (database.ContactCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.ContactCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.ContactCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.ContactCursor{CreatedAt: t, ID: parts[1]}, err
}
