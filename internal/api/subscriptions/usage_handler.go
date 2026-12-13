package subscriptions

import (
	"net/http"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"
	"github.com/Ferousco-dev/mailx/internal/database"
)

// UsageHandler serves GET /v1/usage: the calling key's account balance and
// today's sending allowance (DEC-259). It is read with an API key so the CLI
// and scripts can check it without a browser sign-in.
type UsageHandler struct {
	DB *database.DB
}

// Usage is the GET /v1/usage response. When Metered is false (a self-hosted
// server without billing) nothing is counted or charged and the other
// numbers are informational only.
type Usage struct {
	Metered       bool   `json:"metered"`
	Plan          string `json:"plan"`
	CreditEmails  int64  `json:"credit_emails"`
	UsedToday     int64  `json:"used_today"`
	FreeDaily     int64  `json:"free_daily"`
	FreeLeftToday int64  `json:"free_left_today"`
	DailyCap      int64  `json:"daily_cap"`
}

func (h *UsageHandler) HandleUsage(w http.ResponseWriter, r *http.Request) {
	u, err := h.DB.GetUsage(r.Context(), httpx.TenantFromContext(r.Context()))
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load usage"))
		return
	}
	left := u.FreeDaily - u.UsedToday
	if left < 0 {
		left = 0
	}
	httpx.WriteJSON(w, http.StatusOK, Usage{
		Metered: u.Metered, Plan: u.Plan, CreditEmails: u.CreditEmails, UsedToday: u.UsedToday,
		FreeDaily: u.FreeDaily, FreeLeftToday: left, DailyCap: u.DailyCap,
	})
}
