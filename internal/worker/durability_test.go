package worker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/queue"
	"github.com/Ferousco-dev/mailx/internal/retry"
)

type spyForgetter struct {
	calls atomic.Int32
}

func (s *spyForgetter) Forget(_ context.Context, _ string) error {
	s.calls.Add(1)
	return nil
}

type blockingDeliverer struct {
	entered chan struct{}
}

func (b *blockingDeliverer) Deliver(ctx context.Context, req delivery.Request) (delivery.Result, error) {
	select {
	case b.entered <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return delivery.Result{
		Domain: req.Domain,
		Kind:   delivery.KindContext,
	}, &delivery.Error{Kind: delivery.KindContext, Domain: req.Domain, Temporary: true, Err: ctx.Err()}
}

// TestWorkerShutdownDuringInFlightDeliveryReleasesInsteadOfFailingOrForgetting
// proves C4: canceling the pool context (SIGTERM/SIGINT) while a delivery is in
// flight must release the claim back to the queue without persisting a terminal
// failure, acking the job, or deleting the message body.
func TestWorkerShutdownDuringInFlightDeliveryReleasesInsteadOfFailingOrForgetting(t *testing.T) {
	q := mustQ(t, 4)
	l := newFakeLoader()
	l.put("m1", envelopeFor("<a@x.example>", "<b@y.example>"), "Subject: hi\r\n\r\nbody\r\n")
	store := newFakeOutcomeStore()
	forgetter := &spyForgetter{}
	deliv := &blockingDeliverer{entered: make(chan struct{}, 1)}
	coord, err := retry.NewCoordinator(deliv, retry.DefaultBackoffPolicy(), retry.DefaultAttemptLimit())
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPool(q, l, coord, store, Config{Workers: 1}, WithForgetter(forgetter))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = p.Run(ctx); close(done) }()

	select {
	case <-deliv.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("worker never entered Deliver")
	}
	cancel()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pool did not shut down promptly")
	}

	if forgetter.calls.Load() != 0 {
		t.Fatalf("Forgetter.Forget called %d times on shutdown, want 0 (content must not be deleted)", forgetter.calls.Load())
	}
	durable, err := store.Load(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if durable.Terminal || durable.RetryState.Count() != 0 {
		t.Fatalf("shutdown persisted an outcome: terminal=%v attempts=%d, want false/0", durable.Terminal, durable.RetryState.Count())
	}
	if q.Len() != 1 {
		t.Fatalf("job must stay queued after shutdown release, Len=%d", q.Len())
	}
}

// TestWorkerReloadsDurableStateAcrossMultiNodeAttempts proves C2: when Node A
// runs attempt 1, Node B runs attempt 2, and Node A reclaims the job for
// attempt 3, Node A must load durable history (2 attempts) and record attempt 3
// rather than re-using a stale process-local state with attempt 2.
func TestWorkerReloadsDurableStateAcrossMultiNodeAttempts(t *testing.T) {
	frozen := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	q := mustQ(t, 4, queue.WithClock(func() time.Time { return frozen }))
	l := newFakeLoader()
	l.put("m1", envelopeFor("<a@x.example>", "<b@y.example>"), "Subject: hi\r\n\r\nbody\r\n")
	store := newFakeOutcomeStore()

	c := newScriptedCoordinator()
	sched1 := retry.Schedule{Attempt: 1, Delay: time.Minute, NextRetryAt: frozen.Add(time.Minute)}
	c.script("<a@x.example>",
		coordOutcome{outcome: retry.Outcome{Status: retry.StatusRetryable, Result: delivery.Result{Kind: delivery.KindTransferTemporary, FinalCode: 451}, Schedule: &sched1}},
		coordOutcome{outcome: retry.Outcome{Status: retry.StatusSucceeded, Result: delivery.Result{Kind: delivery.KindAccepted, Accepted: true, FinalCode: 250}}},
	)

	var persistedNumbers []int
	var mu sync.Mutex
	store.persist = func(_ context.Context, _ string, attempt retry.DeliveryAttempt, _ retry.Outcome) error {
		mu.Lock()
		persistedNumbers = append(persistedNumbers, attempt.Number)
		mu.Unlock()
		return nil
	}

	p, err := NewPool(q, l, c, store, Config{Workers: 1}, WithClock(func() time.Time { return frozen }))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	runPoolForAttempts(t, p, q, 1, 2*time.Second)

	// Simulate Node B committing attempt 2 directly into the durable store.
	sched2 := retry.Schedule{Attempt: 2, Delay: 5 * time.Minute, NextRetryAt: frozen.Add(6 * time.Minute)}
	if err := store.Persist(context.Background(), "m1", retry.DeliveryAttempt{
		Number:   2,
		Decision: retry.Retry,
		Result:   delivery.Result{Kind: delivery.KindTransferTemporary, FinalCode: 421},
	}, retry.Outcome{Status: retry.StatusRetryable, Schedule: &sched2}); err != nil {
		t.Fatal(err)
	}

	// Node A reclaims the same job ID after sched2.NextRetryAt.
	t3 := sched2.NextRetryAt.Add(time.Second)
	q2 := mustQ(t, 4, queue.WithClock(func() time.Time { return t3 }))
	if err := q2.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: "m1", AvailableAt: t3}); err != nil {
		t.Fatal(err)
	}
	p.q = q2
	p.now = func() time.Time { return t3 }
	runPoolForAttempts(t, p, q2, 2, 2*time.Second)

	mu.Lock()
	got := append([]int(nil), persistedNumbers...)
	mu.Unlock()
	// Calls observed on store.persist: Node A attempt 1, simulated Node B attempt 2, Node A attempt 3.
	if len(got) != 3 || got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("persisted attempt numbers = %v, want [1 2 3]", got)
	}
}

// TestWorkerPersistOutcomeStopsOnErrOutcomeConflict proves C2: a conflicting
// attempt number never traps a worker goroutine in an infinite 250ms retry loop
// (the single worker must stop retrying j1 and move on to deliver j2).
func TestWorkerPersistOutcomeStopsOnErrOutcomeConflict(t *testing.T) {
	q := mustQ(t, 4)
	l := newFakeLoader()
	l.put("m1", envelopeFor("<conflict@x.example>", "<b@y.example>"), "Subject: 1\r\n\r\nbody\r\n")
	l.put("m2", envelopeFor("<ok@x.example>", "<b@y.example>"), "Subject: 2\r\n\r\nbody\r\n")
	store := newFakeOutcomeStore()
	var conflictPersistCalls atomic.Int32
	store.persist = func(_ context.Context, msgID string, _ retry.DeliveryAttempt, _ retry.Outcome) error {
		if msgID == "m1" {
			conflictPersistCalls.Add(1)
			return ErrOutcomeConflict
		}
		return nil
	}

	c := newScriptedCoordinator()
	c.script("<conflict@x.example>", coordOutcome{outcome: retry.Outcome{
		Status: retry.StatusRetryable,
		Result: delivery.Result{Kind: delivery.KindTransferTemporary, FinalCode: 451},
		Schedule: &retry.Schedule{
			Attempt:     1,
			Delay:       time.Minute,
			NextRetryAt: time.Now().Add(time.Minute),
		},
	}})
	c.script("<ok@x.example>", coordOutcome{outcome: retry.Outcome{
		Status: retry.StatusSucceeded,
		Result: delivery.Result{Kind: delivery.KindAccepted, Accepted: true, FinalCode: 250},
	}})

	errFn, errs, mu := collectErrors()
	p, err := NewPool(q, l, c, store, Config{Workers: 1}, WithOnError(*errFn))
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), queue.Job{ID: "j2", MessageID: "m2"}); err != nil {
		t.Fatal(err)
	}

	// Keep the pool context live so a looping persistOutcome cannot be rescued
	// by cancellation; wait until the single worker finishes j2.
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = p.Run(ctx); close(done) }()

	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		d2, _ := store.Load(context.Background(), "m2")
		if d2.Terminal {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	d2, err := store.Load(context.Background(), "m2")
	if err != nil || !d2.Terminal {
		t.Fatalf("worker wedged on j1 conflict and failed to deliver j2 (m1 persist calls=%d)", conflictPersistCalls.Load())
	}
	if got := conflictPersistCalls.Load(); got != 1 {
		t.Fatalf("Persist called %d times on ErrOutcomeConflict, want 1", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(*errs) == 0 || !errors.Is((*errs)[0], ErrOutcomeConflict) {
		t.Fatalf("expected ErrOutcomeConflict to be reported via onError, got %v", *errs)
	}
}

// TestWorkerConcurrentSameJobClaimsHaveNoStateRace proves C2: two workers in
// the same process simultaneously processing the same job ID (e.g. after lease
// expiry) never race on a shared *retry.State pointer.
func TestWorkerConcurrentSameJobClaimsHaveNoStateRace(t *testing.T) {
	q := mustQ(t, 8)
	l := newFakeLoader()
	l.put("m1", envelopeFor("<a@x.example>", "<b@y.example>"), "Subject: hi\r\n\r\nbody\r\n")
	store := newFakeOutcomeStore()

	c := newScriptedCoordinator()
	sched := retry.Schedule{Attempt: 1, Delay: time.Minute, NextRetryAt: time.Now().Add(time.Minute)}
	for range 2 {
		c.script("<a@x.example>", coordOutcome{outcome: retry.Outcome{
			Status:   retry.StatusRetryable,
			Result:   delivery.Result{Kind: delivery.KindTransferTemporary, FinalCode: 451},
			Schedule: &sched,
		}})
	}

	p, err := NewPool(q, l, c, store, Config{Workers: 2})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := range 2 {
		wg.Add(1)
		go func(tok uint64) {
			defer wg.Done()
			p.safeProcess(context.Background(), queue.Claim{
				Job:   queue.Job{ID: "same-job", MessageID: "m1"},
				Token: tok,
			})
		}(uint64(i + 1))
	}
	wg.Wait()
}

// finishedThenShutdownDeliverer returns a real remote "try later" (451) and
// triggers shutdown just before returning: the attempt finished on its own,
// shutdown arrived afterwards.
type finishedThenShutdownDeliverer struct{ shutdown func() }

func (d *finishedThenShutdownDeliverer) Deliver(_ context.Context, req delivery.Request) (delivery.Result, error) {
	d.shutdown()
	return delivery.Result{Domain: req.Domain, Kind: delivery.KindTransferTemporary, FinalCode: 451},
		&delivery.Error{Kind: delivery.KindTransferTemporary, Domain: req.Domain, Temporary: true, Err: errors.New("451 try later")}
}

// TestShutdownAfterAFinishedAttemptStillRecordsIt: a delivery that got a real
// answer from the remote server must be recorded even if shutdown begins
// before the worker saves it. Only an attempt cut short by shutdown
// (KindContext) is released unrecorded.
func TestShutdownAfterAFinishedAttemptStillRecordsIt(t *testing.T) {
	q := mustQ(t, 4)
	l := newFakeLoader()
	l.put("m1", envelopeFor("<a@x.example>", "<b@y.example>"), "Subject: hi\r\n\r\nbody\r\n")
	store := newFakeOutcomeStore()
	ctx, cancel := context.WithCancel(context.Background())
	coord, err := retry.NewCoordinator(&finishedThenShutdownDeliverer{shutdown: cancel}, retry.DefaultBackoffPolicy(), retry.DefaultAttemptLimit())
	if err != nil {
		t.Fatal(err)
	}
	p, err := NewPool(q, l, coord, store, Config{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: "m1"}); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = p.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("pool did not shut down promptly")
	}
	durable, err := store.Load(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if durable.Terminal || durable.RetryState.Count() != 1 {
		t.Fatalf("finished attempt not recorded on shutdown: terminal=%v attempts=%d, want false/1", durable.Terminal, durable.RetryState.Count())
	}
}
