package senders

import (
	"context"
	"errors"
	"net/http"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/spf"
)

// SPFHandler exposes SPF guidance and verification. SPF state is derived from
// public DNS on demand and is never stored, so there is nothing to go stale.
// Nothing here grants, changes or reads From-domain authorization or DKIM state.
type SPFHandler struct{ Service *spf.Service }

type spfRecordResource struct {
	Action string `json:"action"`
	Type   string `json:"type,omitempty"`
	Name   string `json:"name,omitempty"`
	Value  string `json:"value,omitempty"`
}

type spfSendingResource struct {
	IPs          []string `json:"ips,omitempty"`
	RelayInclude string   `json:"relay_include,omitempty"`
}

type SPFResource struct {
	DomainID    string             `json:"domain_id"`
	Domain      string             `json:"domain"`
	Mode        string             `json:"mode"`
	Checked     bool               `json:"checked"`
	Status      string             `json:"status"`
	Reason      string             `json:"reason,omitempty"`
	Sending     spfSendingResource `json:"sending"`
	Published   string             `json:"published_record,omitempty"`
	Expected    spfRecordResource  `json:"expected"`
	Warnings    []string           `json:"warnings"`
	Unevaluated bool               `json:"unevaluated_mechanisms"`
}

func spfResourceFrom(id string, cfg spf.Config, res spf.Result) SPFResource {
	out := SPFResource{
		DomainID: id, Domain: res.Domain, Mode: string(res.Mode), Checked: res.Status != spf.StatusUnchecked &&
			res.Status != spf.StatusSendingUnknown,
		Status: string(res.Status), Reason: res.Reason, Published: res.Published, Warnings: res.Warnings,
		Unevaluated: res.Unevaluated,
		Expected:    spfRecordResource{Action: res.Expected.Action, Type: res.Expected.Type, Name: res.Expected.Name, Value: res.Expected.Value},
		Sending:     spfSendingResource{RelayInclude: cfg.RelayInclude},
	}
	for _, ip := range cfg.IPs {
		out.Sending.IPs = append(out.Sending.IPs, ip.String())
	}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	return out
}

func (h *SPFHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, database.ErrNotFound):
		// Another tenant's domain and a missing one are indistinguishable.
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "domain_not_found", "no domain found with that id"))
	case errors.Is(err, spf.ErrDomainNotVerified):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "domain_not_verified", "the domain must be verified before its SPF can be checked"))
	case errors.Is(err, spf.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "spf_verification_busy", "SPF verification is busy; retry shortly"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "SPF operation failed"))
	}
}

func (h *SPFHandler) available(w http.ResponseWriter, r *http.Request) bool {
	if h.Service == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "spf_not_configured", "SPF guidance is not configured on this server"))
		return false
	}
	return true
}

// HandleGet returns what to publish. It performs no DNS query.
func (h *SPFHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	id := r.PathValue("id")
	res, err := h.Service.Describe(r.Context(), httpx.TenantFromContext(r.Context()), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, spfResourceFrom(id, h.Service.Config(), res))
}

// HandleVerify performs one bounded public TXT lookup and reports the result.
// It changes no state.
func (h *SPFHandler) HandleVerify(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	id := r.PathValue("id")
	res, err := h.Service.Verify(r.Context(), httpx.TenantFromContext(r.Context()), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, spfResourceFrom(id, h.Service.Config(), res))
}
