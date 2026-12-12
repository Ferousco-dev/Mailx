package senders

import (
	"context"
	"errors"
	"net/http"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/bimi"
	"github.com/Ferousco-dev/mailx/internal/database"
)

// BIMIHandler exposes sender-side BIMI readiness. It is derived from public
// DNS, MailX's own DMARC readiness, and (only when requested) a fetched
// logo/certificate, and stores nothing. It never grants ownership, changes
// DMARC/DKIM/SPF, blocks sending, or claims that any mailbox provider will
// actually display the logo — every response's disclaimer field says so
// explicitly.
type BIMIHandler struct{ Service *bimi.Service }

type bimiDNSResource struct {
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Source     string `json:"source,omitempty"`
	RecordName string `json:"record_name,omitempty"`
	Published  string `json:"published_record,omitempty"`
	Location   string `json:"logo_location,omitempty"`
	Authority  string `json:"authority_location,omitempty"`
	Declined   bool   `json:"declined"`
}

type bimiDMARCResource struct {
	Checked              bool   `json:"checked"`
	EffectivePolicy      string `json:"effective_policy,omitempty"`
	OrganizationalDomain string `json:"organizational_domain,omitempty"`
}

type bimiLogoResource struct {
	Checked    bool     `json:"checked"`
	Valid      bool     `json:"valid,omitempty"`
	FetchError string   `json:"fetch_error,omitempty"`
	Reasons    []string `json:"reasons,omitempty"`
}

type bimiCertResource struct {
	Checked        bool   `json:"checked"`
	Parseable      bool   `json:"parseable,omitempty"`
	FetchError     string `json:"fetch_error,omitempty"`
	ParseError     string `json:"parse_error,omitempty"`
	Subject        string `json:"subject,omitempty"`
	Issuer         string `json:"issuer,omitempty"`
	CurrentlyValid bool   `json:"currently_valid,omitempty"`
}

type BIMIResource struct {
	DomainID    string            `json:"domain_id"`
	Domain      string            `json:"domain"`
	Selector    string            `json:"selector"`
	Readiness   string            `json:"readiness"`
	DNS         bimiDNSResource   `json:"dns"`
	DMARC       bimiDMARCResource `json:"dmarc"`
	Logo        bimiLogoResource  `json:"logo"`
	Certificate bimiCertResource  `json:"certificate"`
	Disclaimer  string            `json:"disclaimer"`
}

func bimiResourceFrom(id string, r bimi.Result) BIMIResource {
	return BIMIResource{
		DomainID: id, Domain: r.Domain, Selector: r.Selector, Readiness: r.Readiness,
		DNS: bimiDNSResource{
			Status: string(r.DNS.Status), Reason: r.DNS.Reason, Source: r.DNS.Source, RecordName: r.DNS.RecordName,
			Published: r.DNS.Published, Location: r.DNS.Record.Location, Authority: r.DNS.Record.Authority, Declined: r.DNS.Record.Declined,
		},
		DMARC: bimiDMARCResource{Checked: r.DMARC.Checked, EffectivePolicy: r.DMARC.EffectivePolicy, OrganizationalDomain: r.DMARC.OrgDomain},
		Logo:  bimiLogoResource{Checked: r.Logo.Checked, Valid: r.Logo.SVG.Valid, FetchError: r.Logo.FetchErr, Reasons: r.Logo.SVG.Reasons},
		Certificate: bimiCertResource{
			Checked: r.Cert.Checked, Parseable: r.Cert.Cert.Parseable, FetchError: r.Cert.FetchErr, ParseError: r.Cert.Cert.ParseError,
			Subject: r.Cert.Cert.Subject, Issuer: r.Cert.Cert.Issuer, CurrentlyValid: r.Cert.Cert.CurrentlyValid,
		},
		Disclaimer: r.Disclaimer,
	}
}

func (h *BIMIHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, database.ErrNotFound):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "domain_not_found", "no domain found with that id"))
	case errors.Is(err, bimi.ErrDomainNotVerified):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrConflictType, "domain_not_verified", "the domain must be verified before its BIMI readiness can be checked"))
	case errors.Is(err, bimi.ErrBusy), errors.Is(err, context.DeadlineExceeded):
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "bimi_verification_busy", "BIMI verification is busy; retry shortly"))
	default:
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "BIMI operation failed"))
	}
}

func (h *BIMIHandler) available(w http.ResponseWriter, r *http.Request) bool {
	if h.Service == nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrTemporarilyUnavailable, "bimi_not_configured", "BIMI guidance is not configured on this server"))
		return false
	}
	return true
}

// HandleGet returns the identity model with NO DNS query.
func (h *BIMIHandler) HandleGet(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	id := r.PathValue("id")
	res, err := h.Service.Describe(r.Context(), httpx.TenantFromContext(r.Context()), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, bimiResourceFrom(id, res))
}

// HandleVerify inspects public DNS (bounded) and reports readiness. Pass
// ?validate_assets=true to also fetch and structurally validate the
// referenced logo (and certificate, if published) — this adds up to two
// bounded outbound HTTPS fetches, so it is opt-in rather than the default.
// It changes no state.
func (h *BIMIHandler) HandleVerify(w http.ResponseWriter, r *http.Request) {
	if !h.available(w, r) {
		return
	}
	id := r.PathValue("id")
	fetchAssets := r.URL.Query().Get("validate_assets") == "true"
	res, err := h.Service.Verify(r.Context(), httpx.TenantFromContext(r.Context()), id, fetchAssets)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, bimiResourceFrom(id, res))
}
