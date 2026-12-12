package senders

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/subscriptions"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	maildomain "github.com/Ferousco-dev/mailx/internal/domain"
)

type domainHandler struct {
	service *maildomain.Service
	DB      *database.DB // for the plan domain cap; nil skips it
}

func NewDomainHandler(service *maildomain.Service) *domainHandler {
	return &domainHandler{service: service}
}

type createDomainRequest struct {
	Name string `json:"name"`
}

type dnsRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

type DomainResource struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	OwnershipState string      `json:"ownership_state"`
	Records        []dnsRecord `json:"records"`
	CreatedAt      time.Time   `json:"created_at"`
	VerifiedAt     *time.Time  `json:"verified_at,omitempty"`
	LastCheckedAt  *time.Time  `json:"last_checked_at,omitempty"`
}

type DomainList struct {
	Data       []DomainResource `json:"data"`
	NextCursor *string          `json:"next_cursor"`
}

func domainFromRow(d database.Domain) DomainResource {
	return DomainResource{
		ID: d.ID, Name: d.Name, OwnershipState: string(d.VerificationStatus),
		Records:   []dnsRecord{{Type: "TXT", Name: maildomain.RecordName(d.Name), Value: maildomain.RecordValue(d.VerificationToken)}},
		CreatedAt: d.CreatedAt, VerifiedAt: d.VerifiedAt, LastCheckedAt: d.LastCheckedAt,
	}
}

func (h *domainHandler) HandleCreate(w http.ResponseWriter, r *http.Request) {
	if !httpx.AcceptsJSONContentType(r.Header.Get("Content-Type")) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json"))
		return
	}
	var req createDomainRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "malformed_json", "request body is not valid JSON"))
		return
	}
	if h.DB != nil {
		if err := h.DB.CheckDomainLimit(r.Context(), httpx.TenantFromContext(r.Context())); err != nil {
			if aerr := subscriptions.PlanLimitAPIError(err, false); aerr != nil {
				httpx.WriteError(w, r, aerr)
				return
			}
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to check plan limits"))
			return
		}
	}
	created, err := h.service.Create(r.Context(), httpx.TenantFromContext(r.Context()), req.Name)
	switch {
	case errors.Is(err, maildomain.ErrInvalidName):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_domain", "name must be a valid public ASCII domain name"))
	case errors.Is(err, maildomain.ErrAlreadyExists):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "domain_already_exists", "this tenant already has an active resource for that domain"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to create domain"))
	default:
		httpx.WriteJSON(w, http.StatusCreated, domainFromRow(created))
	}
}

func (h *domainHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	d, err := h.service.Get(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "domain_not_found", "no domain found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load domain"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, domainFromRow(d))
}

func (h *domainHandler) HandleList(w http.ResponseWriter, r *http.Request) {
	limit := httpx.DefaultLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > httpx.MaxLimit {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_limit", fmt.Sprintf("limit must be an integer between 1 and %d", httpx.MaxLimit)))
			return
		}
		limit = n
	}
	var after *database.DomainCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		cursor, err := decodeDomainCursor(raw)
		if err != nil {
			httpx.WriteError(w, r, httpx.NewError(httpx.ErrInvalidRequest, "invalid_cursor", "cursor is not valid"))
			return
		}
		after = &cursor
	}
	rows, err := h.service.List(r.Context(), httpx.TenantFromContext(r.Context()), limit+1, after)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to list domains"))
		return
	}
	resp := DomainList{Data: make([]DomainResource, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		resp.Data = append(resp.Data, domainFromRow(row))
	}
	if len(rows) > limit {
		last := rows[limit-1]
		token := encodeDomainCursor(database.DomainCursor{CreatedAt: last.CreatedAt, ID: last.ID})
		resp.NextCursor = &token
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

func (h *domainHandler) HandleVerify(w http.ResponseWriter, r *http.Request) {
	d, err := h.service.Verify(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "domain_not_found", "no domain found with that id"))
	case errors.Is(err, maildomain.ErrOwnershipConflict):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "domain_ownership_conflict", "this domain is already verified by another account"))
	case errors.Is(err, maildomain.ErrDNSUnavailable):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "dns_lookup_failed", "DNS verification is temporarily unavailable; retry later"))
	case err != nil:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to verify domain"))
	default:
		httpx.WriteJSON(w, http.StatusOK, domainFromRow(d))
	}
}

func (h *domainHandler) HandleDelete(w http.ResponseWriter, r *http.Request) {
	err := h.service.Delete(r.Context(), httpx.TenantFromContext(r.Context()), r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "domain_not_found", "no domain found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to delete domain"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func encodeDomainCursor(c database.DomainCursor) string {
	raw := c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeDomainCursor(token string) (database.DomainCursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return database.DomainCursor{}, err
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || parts[1] == "" {
		return database.DomainCursor{}, errors.New("malformed cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	return database.DomainCursor{CreatedAt: t, ID: parts[1]}, err
}
