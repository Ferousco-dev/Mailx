package worker

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/queue"
	"github.com/Ferousco-dev/mailx/internal/retry"
	"github.com/Ferousco-dev/mailx/internal/smtp/smtptest"
)

// recordingForgetter records which messages the pool asked to forget.
type recordingForgetter struct {
	mu  sync.Mutex
	ids []string
	err error
}

func (f *recordingForgetter) Forget(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ids = append(f.ids, id)
	return f.err
}

func (f *recordingForgetter) forgotten() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.ids...)
}

func runOneOutcome(t *testing.T, outcome retry.Outcome, fg *recordingForgetter, opts ...Option) *queue.MemoryQueue {
	t.Helper()
	q := mustQ(t, 4)
	l := newFakeLoader()
	l.put("m1", envelopeFor("<a@x>", "<b@y>"), "Subject: x\r\n\r\nbody\r\n")
	c := newScriptedCoordinator()
	c.script("<a@x>", coordOutcome{outcome: outcome})
	p := mustPool(t, q, l, c, Config{Workers: 1}, append(opts, WithForgetter(fg))...)
	if err := q.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	runPoolForAttempts(t, p, q, 1, 2*time.Second)
	return q
}

func TestContentForgottenOnEveryTerminalOutcome(t *testing.T) {
	cases := map[string]retry.Outcome{
		"delivered": {Status: retry.StatusSucceeded, Result: delivery.Result{Accepted: true, Kind: delivery.KindAccepted}},
		"failed":    {Status: retry.StatusFailed, Result: delivery.Result{Kind: delivery.KindTransferPermanent, FinalCode: 550}},
		"exhausted": {Status: retry.StatusExhausted, Result: delivery.Result{Kind: delivery.KindTransferTemporary, FinalCode: 451}},
	}
	for name, outcome := range cases {
		t.Run(name, func(t *testing.T) {
			fg := &recordingForgetter{}
			q := runOneOutcome(t, outcome, fg)
			waitFor(t, func() bool { return len(fg.forgotten()) == 1 })
			if got := fg.forgotten(); got[0] != "m1" || q.Len() != 0 {
				t.Fatalf("forgotten=%v Len=%d; want [m1] and an acked job", got, q.Len())
			}
		})
	}
}

func TestContentKeptWhileRetrying(t *testing.T) {
	frozen := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	schedule := retry.Schedule{Attempt: 1, Delay: time.Minute, NextRetryAt: frozen.Add(time.Minute)}
	fg := &recordingForgetter{}
	q := runOneOutcome(t, retry.Outcome{
		Status: retry.StatusRetryable, Result: delivery.Result{Kind: delivery.KindTransferTemporary, FinalCode: 451}, Schedule: &schedule,
	}, fg, WithClock(func() time.Time { return frozen }))
	if q.Len() != 1 {
		t.Fatalf("retryable job must stay queued, Len=%d", q.Len())
	}
	if got := fg.forgotten(); len(got) != 0 {
		t.Fatalf("content forgotten while still retrying: %v", got)
	}
}

func TestForgetFailureIsReportedNotFatal(t *testing.T) {
	fg := &recordingForgetter{err: errors.New("disk busy")}
	errFn, errs, mu := collectErrors()
	q := runOneOutcome(t, retry.Outcome{Status: retry.StatusSucceeded, Result: delivery.Result{Accepted: true, Kind: delivery.KindAccepted}}, fg, WithOnError(*errFn))
	waitFor(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(*errs) == 1 })
	if q.Len() != 0 {
		t.Fatalf("a failed forget must not undo the ack, Len=%d", q.Len())
	}
}

func TestContentForgottenWhenEveryRecipientIsSuppressed(t *testing.T) {
	store := newSuppStore("bob@dest.example")
	rig, mk := newSuppRig(t, smtptest.Options{}, false, store)
	rig.message("m1", "<bob@dest.example>")
	fg := &recordingForgetter{}
	runUntil(t, mk(1, WithForgetter(fg)), func() bool { return rig.base.Len() == 0 && len(fg.forgotten()) == 1 })
	if got := fg.forgotten(); got[0] != "m1" {
		t.Fatalf("forgotten=%v; want [m1]", got)
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
