package worker

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/queue"
)

// TestModeDomain is the reserved sink domain whose recipients never leave the
// MailX server and instead produce synthetic delivered, bounced, or complained
// lifecycle events for developer webhook testing (Item 14).
const TestModeDomain = "test.mailx.dev"

// TestModeGate is an optional interface implemented by durable OutcomeStores
// (production databaseOutcomeStore) to record simulated test-mode outcomes.
type TestModeGate interface {
	RecordTestOutcomes(ctx context.Context, messageID string, outcomes []database.TestOutcome) error
}

// ClassifyTestAddress returns the simulated outcome ("delivered", "bounced", or
// "complained") and bare address when addr targets TestModeDomain.
func ClassifyTestAddress(addr string) (outcome, bare string, ok bool) {
	bare = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(addr), "<"), ">"))
	local, dom, found := strings.Cut(bare, "@")
	if !found || !strings.EqualFold(dom, TestModeDomain) {
		return "", "", false
	}
	base, _, _ := strings.Cut(strings.ToLower(local), "+")
	switch base {
	case "bounced", "bounce":
		return "bounced", bare, true
	case "complained", "complaint":
		return "complained", bare, true
	default:
		return "delivered", bare, true
	}
}

func (p *Pool) handleTestMode(ctx context.Context, c queue.Claim, domain string, recipients []string) bool {
	if !strings.EqualFold(domain, TestModeDomain) {
		return false
	}
	// Every recipient gets its own simulated outcome. recipients are the
	// ones the suppression check left deliverable.
	outcomes := make([]database.TestOutcome, 0, len(recipients))
	for _, r := range recipients {
		outcome, bare, ok := ClassifyTestAddress(r)
		if !ok {
			continue
		}
		outcomes = append(outcomes, database.TestOutcome{Recipient: bare, Outcome: outcome})
	}
	outcome := "none"
	if len(outcomes) > 0 {
		outcome = outcomes[0].Outcome
	}
	if gate, ok := p.outcomes.(TestModeGate); ok && len(outcomes) > 0 {
		persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := gate.RecordTestOutcomes(persistCtx, c.Job.MessageID, outcomes)
		cancel()
		if err != nil {
			p.onError(fmt.Errorf("worker: test mode outcome for job %s: %w", c.Job.ID, err))
			p.release(c, p.now().Add(p.errorReleaseDelay()))
			return true
		}
	}
	p.log.Info("test_mode_simulated", "job_id", c.Job.ID, "message_id", c.Job.MessageID, "outcome", outcome)
	p.finishTerminal(c)
	return true
}
