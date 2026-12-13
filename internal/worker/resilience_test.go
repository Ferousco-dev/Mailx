package worker

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/queue"
	"github.com/Ferousco-dev/mailx/internal/retry"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

type spyQueue struct {
	queue.Queue
	renews       atomic.Int32
	releasedAtCh chan time.Time
}

func (s *spyQueue) Renew(ctx context.Context, id string, token uint64) error {
	s.renews.Add(1)
	return s.Queue.Renew(ctx, id, token)
}

func (s *spyQueue) Release(ctx context.Context, id string, token uint64, availableAt time.Time) error {
	select {
	case s.releasedAtCh <- availableAt:
	default:
	}
	return s.Queue.Release(ctx, id, token, availableAt)
}

type slowCoord struct {
	delay time.Duration
}

func (c slowCoord) Attempt(ctx context.Context, state *retry.State, _ delivery.Request, now time.Time) (retry.Outcome, error) {
	select {
	case <-time.After(c.delay):
	case <-ctx.Done():
		return retry.Outcome{}, ctx.Err()
	}
	res := delivery.Result{Kind: delivery.KindAccepted, Accepted: true}
	_ = state.Record(res, nil)
	return retry.Outcome{Status: retry.StatusSucceeded, Result: res}, nil
}

// TestWorkerLeaseHeartbeatDuringSlowAttemptAndErrorReleaseBackoff proves H14
// (in-flight lease renewal heartbeat) and H15 (non-zero release backoff on
// load errors).
func TestWorkerLeaseHeartbeatDuringSlowAttemptAndErrorReleaseBackoff(t *testing.T) {
	// 1. Heartbeat renews lease while Attempt is in flight.
	mem, err := queue.NewMemoryQueue(16)
	if err != nil {
		t.Fatal(err)
	}
	sq := &spyQueue{Queue: mem, releasedAtCh: make(chan time.Time, 8)}
	msgID := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	loader := newFakeLoader()
	loader.put(msgID, storage.StoredEnvelope{MailFrom: "<a@example.com>", RcptTo: []string{"<b@example.com>"}}, "Subject: hi\r\n\r\nhello\r\n")
	outcomes := newFakeOutcomeStore()
	pool, err := NewPool(sq, loader, slowCoord{delay: 140 * time.Millisecond}, outcomes, Config{Workers: 1},
		WithRenewInterval(30*time.Millisecond),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := sq.Enqueue(context.Background(), queue.Job{ID: "j1", MessageID: msgID}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		pool.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if sq.renews.Load() >= 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(180 * time.Millisecond)
	cancel()
	<-done
	if sq.renews.Load() < 2 {
		t.Fatalf("expected >=2 lease heartbeat renewals during slow attempt, got %d", sq.renews.Load())
	}

	// 2. Load error releases with bounded non-zero backoff instead of p.now().
	mem2, err := queue.NewMemoryQueue(16)
	if err != nil {
		t.Fatal(err)
	}
	sq2 := &spyQueue{Queue: mem2, releasedAtCh: make(chan time.Time, 8)}
	fixedNow := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	failLoader := newFakeLoader()
	failLoader.errs[msgID] = errors.New("disk read failed")
	pool2, err := NewPool(sq2, failLoader, slowCoord{}, newFakeOutcomeStore(), Config{Workers: 1},
		WithClock(func() time.Time { return fixedNow }),
		WithErrorReleaseBackoff(3*time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := sq2.Enqueue(context.Background(), queue.Job{ID: "j2", MessageID: msgID}); err != nil {
		t.Fatal(err)
	}
	ctx2, cancel2 := context.WithCancel(context.Background())
	done2 := make(chan struct{})
	go func() {
		pool2.Run(ctx2)
		close(done2)
	}()
	select {
	case relAt := <-sq2.releasedAtCh:
		cancel2()
		<-done2
		if !relAt.Equal(fixedNow.Add(3 * time.Second)) {
			t.Fatalf("error release availableAt = %v, want %v", relAt, fixedNow.Add(3*time.Second))
		}
	case <-time.After(time.Second):
		cancel2()
		<-done2
		t.Fatal("timed out waiting for error release")
	}
}
