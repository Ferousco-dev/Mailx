package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Ferousco-dev/mailx/internal/bounce"
	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/queue"
	"github.com/Ferousco-dev/mailx/internal/retry"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

// processOne drives one claimed job through exactly one retry-level
// delivery operation, then Acks or Releases it based on the outcome.
func (p *Pool) processOne(ctx context.Context, c queue.Claim, activeState **retry.State) {
	durable, err := p.outcomes.Load(ctx, c.Job.MessageID)
	if err != nil {
		p.onError(fmt.Errorf("worker: load durable outcome for job %s: %w", c.Job.ID, err))
		p.release(c, p.now().Add(p.errorReleaseDelay()))
		return
	}
	if durable.Terminal {
		p.log.Info("terminal_reclaim", "job_id", c.Job.ID, "message_id", c.Job.MessageID)
		p.finishTerminal(c)
		return
	}
	if durable.NextRetryAt != nil && p.now().Before(*durable.NextRetryAt) {
		p.release(c, *durable.NextRetryAt)
		return
	}
	if durable.SendingMemberID != nil && p.holdIfMemberDisabled(ctx, c, *durable.SendingMemberID) {
		return
	}
	// Always use a fresh, claim-local retry.State reconstructed from the
	// durable OutcomeStore: never cache retry.State across claims in process
	// memory (prevents stale multi-node attempt numbers, concurrent claim
	// races on the unsynchronized State struct, and unbounded memory leaks).
	state := durable.RetryState
	if state == nil {
		state = &retry.State{}
	}
	if activeState != nil {
		*activeState = state
	}

	loaded, err := p.loader.Load(c.Job.MessageID)
	if err != nil {
		p.onError(fmt.Errorf("worker: load message for job %s: %w", c.Job.ID, err))
		p.release(c, p.now().Add(p.errorReleaseDelay()))
		return
	}

	recipients, handled := p.enforceSuppression(ctx, c, loaded.Metadata.Envelope.RcptTo)
	if handled {
		return
	}

	domain, err := recipientDomain(recipients)
	if err != nil {
		p.onError(fmt.Errorf("worker: job %s: %w", c.Job.ID, err))
		p.release(c, p.now().Add(p.errorReleaseDelay()))
		return
	}

	// Reserved @test.mailx.dev recipients never leave the server (Item 14).
	if p.handleTestMode(ctx, c, domain, recipients) {
		return
	}

	// Concurrency permits come AFTER suppression (a suppressed job never holds a
	// slot) and BEFORE the coordinator/transport. On refusal the job is already
	// released with a jittered delay and no attempt is recorded.
	donePermits, permitted := p.acquirePermits(ctx, c, domain)
	if !permitted {
		return
	}
	defer donePermits()

	var memberID string
	if durable.SendingMemberID != nil {
		memberID = *durable.SendingMemberID
	}
	req := delivery.Request{
		Domain: domain,
		Envelope: mail.Envelope{
			MailFrom:   loaded.Metadata.Envelope.MailFrom,
			Recipients: recipients,
		},
		Raw:      string(loaded.Raw),
		MemberID: memberID,
	}

	stopHeartbeat := p.startClaimHeartbeat(c)
	outcome, attemptErr := p.coordinator.Attempt(ctx, state, req, p.now())
	stopHeartbeat()
	if attemptErr != nil {
		if ctx.Err() != nil {
			p.release(c, p.now())
			return
		}
		p.handleAttemptError(c, attemptErr)
		return
	}
	// If shutdown (SIGTERM/SIGINT) cut this attempt short, the engine reports
	// KindContext: never commit a terminal failure or delete message content,
	// release the claim so another worker retries it. An attempt that finished
	// on its own (accepted, or a real remote answer) just before shutdown is
	// still recorded below, with persistOutcome's one bounded try.
	if ctx.Err() != nil && outcome.Result.Kind == delivery.KindContext {
		p.release(c, p.now())
		return
	}
	latest, ok := state.Latest()
	if !ok {
		p.onError(fmt.Errorf("worker: job %s: coordinator returned without recording an attempt", c.Job.ID))
		p.release(c, p.now().Add(p.errorReleaseDelay()))
		return
	}
	if !p.persistOutcome(ctx, c, latest, outcome) {
		return
	}
	p.observeOutcome(c, latest)

	switch outcome.Status {
	case retry.StatusSucceeded:
		p.finishTerminal(c)

	case retry.StatusFailed, retry.StatusExhausted:
		p.handleTerminalFailure(loaded, state, outcome.Status, c.Job.ID)
		p.finishTerminal(c)

	case retry.StatusRetryable:
		if outcome.Schedule == nil {
			p.onError(fmt.Errorf("worker: job %s: retryable outcome missing schedule", c.Job.ID))
			p.release(c, p.now().Add(p.errorReleaseDelay()))
			return
		}
		p.release(c, outcome.Schedule.NextRetryAt)

	default:
		p.onError(fmt.Errorf("worker: job %s: unrecognized lifecycle status %v", c.Job.ID, outcome.Status))
		p.release(c, p.now())
	}
}

// persistOutcome retries only PostgreSQL persistence while this process still
// knows the SMTP result. It never re-enters Coordinator/SMTP. On shutdown the
// claim is deliberately left unfinalized; a later reclaim starts by loading
// durable state. The remaining hard-crash-before-commit ambiguity is inherent
// because SMTP and PostgreSQL cannot share a transaction.
func (p *Pool) persistOutcome(ctx context.Context, c queue.Claim, attempt retry.DeliveryAttempt, outcome retry.Outcome) bool {
	const retryDelay = 250 * time.Millisecond
	persistTimeout := bookkeepingTimeout
	if leased, ok := p.q.(interface{ ClaimLease() time.Duration }); ok {
		if halfLease := leased.ClaimLease() / 2; halfLease > 0 && halfLease < persistTimeout {
			persistTimeout = halfLease
		}
	}
	first := true
	for {
		// An SMTP operation that finished concurrently with shutdown still gets
		// one bounded chance to commit its outcome. Further retries stop with
		// the pool context so graceful shutdown cannot wait forever on a broken
		// database.
		if !first && ctx.Err() != nil {
			return false
		}
		first = false
		// Refresh before every bounded database attempt. Production's claim
		// lease is much longer than bookkeepingTimeout, so a live worker does
		// not lose ownership while PostgreSQL is unavailable.
		renewCtx, renewCancel := context.WithTimeout(context.Background(), persistTimeout)
		renewErr := p.q.Renew(renewCtx, c.Job.ID, c.Token)
		renewCancel()
		p.metrics.QueueOp("renew", renewErr)
		if renewErr != nil {
			p.log.Warn("claim_renew_failed", "job_id", c.Job.ID, "message_id", c.Job.MessageID)
			p.onError(fmt.Errorf("worker: renew claim for job %s during outcome persistence: %w", c.Job.ID, renewErr))
		}
		persistCtx, persistCancel := context.WithTimeout(context.Background(), persistTimeout)
		err := p.outcomes.Persist(persistCtx, c.Job.MessageID, attempt, outcome)
		persistCancel()
		p.metrics.QueueOp("persist", err)
		if err == nil {
			return true
		}
		if errors.Is(err, ErrOutcomeAlreadyTerminal) {
			p.finishTerminal(c)
			return false
		}
		if errors.Is(err, ErrOutcomeConflict) {
			p.onError(fmt.Errorf("worker: persist outcome conflict for job %s: %w", c.Job.ID, err))
			p.log.Error("outcome_persist_conflict", "job_id", c.Job.ID, "message_id", c.Job.MessageID, "attempt", attempt.Number)
			if !attempt.Result.Accepted {
				p.release(c, p.now().Add(time.Second))
			}
			return false
		}
		p.onError(fmt.Errorf("worker: persist outcome for job %s: %w", c.Job.ID, err))
		p.log.Error("outcome_persist_failed", "job_id", c.Job.ID, "message_id", c.Job.MessageID, "attempt", attempt.Number)
		timer := time.NewTimer(retryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
	}
}

// handleAttemptError covers the non-nil-error paths of Coordinator.Attempt,
// which normal operation never triggers.
func (p *Pool) handleAttemptError(c queue.Claim, err error) {
	switch {
	case errors.Is(err, retry.ErrNotRetryable), errors.Is(err, retry.ErrRetryExhausted):
		// State was already terminal; ack defensively to stop reprocessing.
		p.onError(fmt.Errorf("worker: job %s: reprocessed an already-terminal retry state: %w", c.Job.ID, err))
		p.finishTerminal(c)
	default:
		p.onError(fmt.Errorf("worker: job %s: coordinator attempt error: %w", c.Job.ID, err))
		p.release(c, p.now())
	}
}

// handleTerminalFailure proves the bounce/DSN path is compatible with a
// worker-driven terminal outcome. It builds and serializes a DSN when
// eligible but does not send it — that needs its own delivery path.
func (p *Pool) handleTerminalFailure(loaded storage.StoredMessage, state *retry.State, status retry.LifecycleStatus, jobID string) {
	failure, err := bounce.Classify(state, status)
	if err != nil {
		p.onError(fmt.Errorf("worker: job %s: bounce classify: %w", jobID, err))
		return
	}
	eligible, err := bounce.ShouldGenerate(loaded.Metadata.Envelope.MailFrom, failure)
	if err != nil || !eligible {
		return
	}
	dsn, err := bounce.NewDSN(failure, loaded.Metadata.Envelope.RcptTo, p.reportingMTA, jobID, p.now())
	if err != nil {
		p.onError(fmt.Errorf("worker: job %s: build DSN: %w", jobID, err))
		return
	}
	if _, err := bounce.Generate(dsn, bounce.MessageOptions{
		From: "MailX Mailer Daemon <postmaster@" + p.reportingMTA + ">",
		To:   loaded.Metadata.Envelope.MailFrom,
		Date: p.now(),
	}); err != nil {
		p.onError(fmt.Errorf("worker: job %s: generate DSN: %w", jobID, err))
	}
}

// recipientDomain uses the first recipient's domain; delivery.Engine
// itself rejects mixed-domain envelopes, so that is sufficient here.
func recipientDomain(recipients []string) (string, error) {
	if len(recipients) == 0 {
		return "", errors.New("envelope has no recipients")
	}
	addr := strings.TrimSpace(recipients[0])
	if !strings.HasPrefix(addr, "<") || !strings.HasSuffix(addr, ">") || len(addr) < 2 {
		return "", errors.New("recipient is not addressable")
	}
	inner := addr[1 : len(addr)-1]
	at := strings.LastIndexByte(inner, '@')
	if at < 0 || at == len(inner)-1 {
		return "", errors.New("recipient is not addressable")
	}
	return inner[at+1:], nil
}

// observeOutcome records one delivery operation after its outcome is
// durable. It logs IDs and bounded categories only: no recipient, domain, or
// remote SMTP text.
func (p *Pool) observeOutcome(c queue.Claim, a retry.DeliveryAttempt) {
	decision := "terminal_failure"
	switch a.Decision {
	case retry.Retry:
		decision = "retry"
	case retry.TerminalSuccess:
		decision = "terminal_success"
	}
	r := a.Result
	d := r.FinishedAt.Sub(r.StartedAt)
	p.metrics.DeliveryAttempt(string(r.Kind), decision, d)
	attrs := []any{"job_id", c.Job.ID, "message_id", c.Job.MessageID, "attempt", a.Number, "kind", string(r.Kind),
		"decision", decision, "accepted", r.Accepted, "duration_ms", d.Milliseconds()}
	if r.FinalCode != 0 {
		attrs = append(attrs, "smtp_code", r.FinalCode)
	}
	if r.Transport != "" {
		attrs = append(attrs, "transport", r.Transport)
	}
	// Bounded TLS facts from the last MX tried: category and version only,
	// never host names, certificates or raw TLS errors.
	if n := len(r.Attempts); n > 0 {
		if tls := r.Attempts[n-1].Transfer.TLS; tls.Outcome != "" {
			attrs = append(attrs, "tls_policy", tls.Policy.String(), "tls_outcome", string(tls.Outcome))
			if tls.Version != "" {
				attrs = append(attrs, "tls_version", tls.Version)
			}
		}
		// AUTH facts: mechanism category and outcome only, never credential data.
		if au := r.Attempts[n-1].Transfer.Auth; au.Outcome != "" {
			attrs = append(attrs, "auth_outcome", string(au.Outcome))
			if au.Mechanism != "" {
				attrs = append(attrs, "auth_mechanism", au.Mechanism)
			}
		}
	}
	p.log.Info("delivery_outcome", attrs...)
}

// finishTerminal runs once a job's terminal outcome is durable: it acks the
// queue job and then forgets the message's content. The forget runs even if
// the ack fails, because the terminal outcome is already committed; a
// failed forget is left to the sweep (see internal/forget).
func (p *Pool) finishTerminal(c queue.Claim) {
	p.ack(c)
	if p.forgetter == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), bookkeepingTimeout)
	defer cancel()
	if err := p.forgetter.Forget(ctx, c.Job.MessageID); err != nil {
		p.onError(fmt.Errorf("worker: forget content for job %s: %w", c.Job.ID, err))
		p.log.Warn("content_forget_failed", "job_id", c.Job.ID, "message_id", c.Job.MessageID)
	}
}

// startClaimHeartbeat periodically renews the queue lease while a delivery
// attempt is in flight so a legitimate slow SMTP delivery cannot lose its
// lease and trigger concurrent duplicate delivery.
func (p *Pool) startClaimHeartbeat(c queue.Claim) func() {
	interval := p.claimRenewInterval()
	if interval <= 0 {
		return func() {}
	}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), bookkeepingTimeout)
				err := p.q.Renew(ctx, c.Job.ID, c.Token)
				cancel()
				p.metrics.QueueOp("renew", err)
				if err != nil {
					p.log.Warn("claim_heartbeat_renew_failed", "job_id", c.Job.ID, "message_id", c.Job.MessageID)
					return
				}
			}
		}
	}()
	return func() {
		close(done)
		<-stopped
	}
}
