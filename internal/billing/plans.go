// Package billing holds MailX's plan table (Free and pay as you go) and the Paystack
// integration (Initialize Transaction + webhook signature verification).
// It deliberately imports nothing from internal/database so the database
// layer can use the plan table in its own enforcement queries.
package billing

// Unlimited is the sentinel for "no cap" in a Plan's numeric limits. It
// follows internal/ratelimit.Policy's convention that a zero count means
// the control is off (see Policy.Validate's count helper).
const Unlimited = 0

// Plan is one billing tier's limits. A zero numeric limit means Unlimited.
type Plan struct {
	ID            string
	PriceUSDCents int64 // 0 for free
	DailySends    int
	Domains       int
	Members       int
	RetentionDays int
	Broadcasts    bool
	Webhooks      bool
	// WebhookEndpoints caps active webhook endpoints (Unlimited = no cap).
	WebhookEndpoints int
}

const (
	PlanFree = "free"
	// PlanPayg is any tenant that has topped up at least once (DEC-259).
	// It keeps the paid features even at a zero balance; only sending past
	// the free daily allowance needs credits.
	PlanPayg = "payg"
	// PlanPlus and PlanPro are the retired monthly plans (DEC-258). Nothing
	// sells them, but tenants who paid keep them until their period ends,
	// and payments started before the switch still settle (DEC-264). While
	// active they need no credits: only their daily cap applies.
	PlanPlus = "plus"
	PlanPro  = "pro"
)

// Pay as you go pricing (DEC-259). Usage is counted per recipient: one
// email to three addresses uses three.
const (
	// FreeDailyEmails is every tenant's free allowance per UTC day.
	FreeDailyEmails = 500
	// CreditsPerCent is $1 per 1,000 emails: one US cent buys ten.
	CreditsPerCent = 10
	// MinTopUpCents and MaxTopUpCents bound one top-up ($10 to $1,000).
	MinTopUpCents = 1000
	MaxTopUpCents = 100_000
)

// CreditsFor returns the emails a top-up of cents buys.
func CreditsFor(cents int64) int64 { return cents * CreditsPerCent }

// Plans is the plan table. DailySends is the daily safety cap on accepted
// recipients (free allowance plus paid); the warm-up for new accounts will
// lower it further. Free is generous for a solo developer's transactional
// mail but has no broadcasts and one webhook endpoint, so it cannot be used
// for bulk sending.
var Plans = map[string]Plan{
	PlanFree: {ID: PlanFree, PriceUSDCents: 0, DailySends: FreeDailyEmails, Domains: 2, Members: 1, RetentionDays: 7, Broadcasts: false, Webhooks: true, WebhookEndpoints: 1},
	PlanPayg: {ID: PlanPayg, PriceUSDCents: 0, DailySends: 20_000, Domains: Unlimited, Members: 10, RetentionDays: 30, Broadcasts: true, Webhooks: true, WebhookEndpoints: Unlimited},
	PlanPlus: {ID: PlanPlus, PriceUSDCents: 600, DailySends: 10_000, Domains: 15, Members: 5, RetentionDays: 30, Broadcasts: true, Webhooks: true, WebhookEndpoints: Unlimited},
	PlanPro:  {ID: PlanPro, PriceUSDCents: 2000, DailySends: 20_000, Domains: Unlimited, Members: 10, RetentionDays: 30, Broadcasts: true, Webhooks: true, WebhookEndpoints: Unlimited},
}

// PlanFor returns the plan with this id; unknown or empty ids are Free.
func PlanFor(id string) Plan {
	if p, ok := Plans[id]; ok {
		return p
	}
	return Plans[PlanFree]
}

// IsPaid reports whether id names a monthly-priced plan (the retired Plus
// and Pro). Pay as you go is bought by top-up, not by plan.
func IsPaid(id string) bool {
	p, ok := Plans[id]
	return ok && p.PriceUSDCents > 0
}

// Within reports whether a current count leaves room for one more under
// limit (Unlimited always does).
func Within(current, limit int) bool {
	return limit == Unlimited || current < limit
}
