package insights

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/Ferousco-dev/mailx/internal/api/httpx"

	"github.com/Ferousco-dev/mailx/internal/database"
)

// AnalyticsHandler exposes read-only, tenant-scoped sending analytics
// derived from existing durable facts (internal/database/analytics.go) —
// it never becomes a second delivery-truth source and never writes
// anything. See that file's package doc for the exact metric vocabulary.
type AnalyticsHandler struct {
	DB  *database.DB
	Now func() time.Time
}

// analyticsCounts is the wire shape of database.AnalyticsCounts.
type analyticsCounts struct {
	Queued     int `json:"queued"`
	Delivered  int `json:"delivered"`
	Deferred   int `json:"deferred"`
	Bounced    int `json:"bounced"`
	Failed     int `json:"failed"`
	Suppressed int `json:"suppressed"`
	Complained int `json:"complained"`
	Opened     int `json:"opened"`
	Clicked    int `json:"clicked"`
}

func countsFromRow(c database.AnalyticsCounts) analyticsCounts {
	return analyticsCounts{
		Queued: c.Queued, Delivered: c.Delivered, Deferred: c.Deferred,
		Bounced: c.Bounced, Failed: c.Failed, Suppressed: c.Suppressed, Complained: c.Complained,
		Opened: c.Opened, Clicked: c.Clicked,
	}
}

// deliverabilityRates are plain ratios derived from analyticsCounts, always
// against Queued (the durable acceptance count, MailX's only stable
// denominator — see the package doc in internal/database/analytics.go for
// why Delivered/Bounced/etc. are not mutually exclusive and cannot serve as
// each other's denominator). A zero Queued yields all-zero rates rather
// than dividing by zero, since "no sends in range" is not an error.
type deliverabilityRates struct {
	DeliveryRate  float64 `json:"delivery_rate"`
	BounceRate    float64 `json:"bounce_rate"`
	FailureRate   float64 `json:"failure_rate"`
	ComplaintRate float64 `json:"complaint_rate"`
	OpenRate      float64 `json:"open_rate"`
	ClickRate     float64 `json:"click_rate"`
}

func ratesFromCounts(c analyticsCounts) deliverabilityRates {
	if c.Queued == 0 {
		return deliverabilityRates{}
	}
	q := float64(c.Queued)
	return deliverabilityRates{
		DeliveryRate:  float64(c.Delivered) / q,
		BounceRate:    float64(c.Bounced) / q,
		FailureRate:   float64(c.Failed) / q,
		ComplaintRate: float64(c.Complained) / q,
		OpenRate:      float64(c.Opened) / q,
		ClickRate:     float64(c.Clicked) / q,
	}
}

type AnalyticsOverviewResponse struct {
	From                string              `json:"from"`
	To                  string              `json:"to"`
	Counts              analyticsCounts     `json:"counts"`
	Rates               deliverabilityRates `json:"rates"`
	CurrentlySuppressed int                 `json:"currently_suppressed"`
}

// parseAnalyticsRange validates the shared from/to/range query contract:
// both required, RFC 3339, to > from, and the span bounded by
// database.AnalyticsMaxRange so a request can never force an unbounded
// aggregate scan.
func parseAnalyticsRange(r *http.Request) (from, to time.Time, aerr *httpx.APIError) {
	fromRaw, toRaw := r.URL.Query().Get("from"), r.URL.Query().Get("to")
	if fromRaw == "" || toRaw == "" {
		return time.Time{}, time.Time{}, httpx.NewError(httpx.ErrValidation, "missing_range", "from and to are both required (RFC 3339)")
	}
	from, err := time.Parse(time.RFC3339, fromRaw)
	if err != nil {
		return time.Time{}, time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_from", "from must be an RFC 3339 timestamp")
	}
	to, err = time.Parse(time.RFC3339, toRaw)
	if err != nil {
		return time.Time{}, time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_to", "to must be an RFC 3339 timestamp")
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, httpx.NewError(httpx.ErrValidation, "invalid_range", "to must be after from")
	}
	if to.Sub(from) > database.AnalyticsMaxRange {
		return time.Time{}, time.Time{}, httpx.NewError(httpx.ErrValidation, "range_too_large",
			fmt.Sprintf("the requested range must not exceed %s", database.AnalyticsMaxRange))
	}
	return from, to, nil
}

// HandleOverview implements GET /v1/analytics/overview?from=&to=.
func (h *AnalyticsHandler) HandleOverview(w http.ResponseWriter, r *http.Request) {
	from, to, aerr := parseAnalyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	tenantID := httpx.TenantFromContext(r.Context())
	overview, err := h.DB.AnalyticsOverview(r.Context(), tenantID, from, to)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load analytics overview"))
		return
	}
	counts := countsFromRow(overview.Counts)
	httpx.WriteJSON(w, http.StatusOK, AnalyticsOverviewResponse{
		From: overview.From.UTC().Format(time.RFC3339), To: overview.To.UTC().Format(time.RFC3339),
		Counts: counts, Rates: ratesFromCounts(counts), CurrentlySuppressed: overview.CurrentlySuppressed,
	})
}

type AnalyticsBucketResponse struct {
	Timestamp string          `json:"timestamp"`
	Counts    analyticsCounts `json:"counts"`
}

// HandleTimeseries implements GET /v1/analytics/timeseries?from=&to=&interval=hour|day.
func (h *AnalyticsHandler) HandleTimeseries(w http.ResponseWriter, r *http.Request) {
	from, to, aerr := parseAnalyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	interval := r.URL.Query().Get("interval")
	if interval != "hour" && interval != "day" {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "invalid_interval", "interval must be \"hour\" or \"day\""))
		return
	}
	tenantID := httpx.TenantFromContext(r.Context())
	buckets, err := h.DB.AnalyticsTimeseries(r.Context(), tenantID, from, to, interval)
	if errors.Is(err, database.ErrTooManyBuckets) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrValidation, "range_too_large", "the requested range/interval would return too many buckets; use a shorter range or a larger interval"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load analytics timeseries"))
		return
	}
	resp := make([]AnalyticsBucketResponse, 0, len(buckets))
	for _, b := range buckets {
		resp = append(resp, AnalyticsBucketResponse{Timestamp: b.Timestamp.UTC().Format(time.RFC3339), Counts: countsFromRow(b.Counts)})
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}

type BroadcastAnalyticsResponse struct {
	BroadcastID     string `json:"broadcast_id"`
	Intended        int    `json:"intended"`
	Pending         int    `json:"pending"`
	Cancelled       int    `json:"cancelled"`
	Suppressed      int    `json:"suppressed"`
	Materialized    int    `json:"materialized"`
	RecipientFailed int    `json:"recipient_failed"`
	Delivered       int    `json:"delivered"`
	Bounced         int    `json:"bounced"`
	Complained      int    `json:"complained"`
	Failed          int    `json:"failed"`
}

// HandleBroadcast implements GET /v1/analytics/broadcasts/{id}.
func (h *AnalyticsHandler) HandleBroadcast(w http.ResponseWriter, r *http.Request) {
	tenantID := httpx.TenantFromContext(r.Context())
	a, err := h.DB.BroadcastAnalytics(r.Context(), tenantID, r.PathValue("id"))
	if errors.Is(err, database.ErrNotFound) {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrNotFoundType, "broadcast_not_found", "no broadcast found with that id"))
		return
	}
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load broadcast analytics"))
		return
	}
	httpx.WriteJSON(w, http.StatusOK, BroadcastAnalyticsResponse{
		BroadcastID: a.BroadcastID, Intended: a.Intended, Pending: a.Pending, Cancelled: a.Cancelled, Suppressed: a.Suppressed,
		Materialized: a.Materialized, RecipientFailed: a.RecipientFailed,
		Delivered: a.Delivered, Bounced: a.Bounced, Complained: a.Complained, Failed: a.Failed,
	})
}

type DomainBreakdownResponse struct {
	Domain     string `json:"domain"`
	Total      int    `json:"total"`
	Delivered  int    `json:"delivered"`
	Failed     int    `json:"failed"`
	Suppressed int    `json:"suppressed"`
	Pending    int    `json:"pending"`
}

// HandleDomains implements GET /v1/analytics/domains?from=&to=.
func (h *AnalyticsHandler) HandleDomains(w http.ResponseWriter, r *http.Request) {
	from, to, aerr := parseAnalyticsRange(r)
	if aerr != nil {
		httpx.WriteError(w, r, aerr)
		return
	}
	tenantID := httpx.TenantFromContext(r.Context())
	rows, err := h.DB.DomainBreakdown(r.Context(), tenantID, from, to)
	if err != nil {
		httpx.WriteError(w, r, httpx.NewError(httpx.ErrInternal, "internal_error", "failed to load domain breakdown"))
		return
	}
	resp := make([]DomainBreakdownResponse, 0, len(rows))
	for _, d := range rows {
		resp = append(resp, DomainBreakdownResponse{
			Domain: d.Domain, Total: d.Total, Delivered: d.Delivered,
			Failed: d.Failed, Suppressed: d.Suppressed, Pending: d.Pending,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, resp)
}
