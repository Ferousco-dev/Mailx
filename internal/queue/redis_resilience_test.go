package queue

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestRedisQueueCloseIdempotentConcurrentAndInFlightAckSurvives proves H19
// and M9 against real Redis.
func TestRedisQueueCloseIdempotentConcurrentAndInFlightAckSurvives(t *testing.T) {
	q := newTestRedisQueue(t, 8, 5*time.Second)
	ctx := context.Background()

	// M9: With a future job scheduled 1 hour out, waitHint must cap at q.poll
	// (20ms), NOT maxPollInterval (2s).
	now := time.Now().UTC()
	if err := q.Enqueue(ctx, Job{ID: "future-1", MessageID: "m-future", AvailableAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	hint, err := q.waitHint(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if hint > 20*time.Millisecond {
		t.Fatalf("waitHint = %v, want <= PollInterval (20ms)", hint)
	}

	// H19: Claim a due job, close the queue concurrently from 16 goroutines
	// (must never panic), verify Enqueue returns ErrQueueClosed, and verify
	// the in-flight claim can still Renew and Ack cleanly.
	if err := q.Enqueue(ctx, Job{ID: "inflight-1", MessageID: "m-inflight", AvailableAt: now.Add(-time.Second)}); err != nil {
		t.Fatal(err)
	}
	claim, err := q.Claim(ctx)
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if cerr := q.Close(); cerr != nil {
				t.Errorf("Close() error: %v", cerr)
			}
		}()
	}
	close(start)
	wg.Wait()

	if err := q.Enqueue(ctx, Job{ID: "after-close", MessageID: "m-after"}); !errors.Is(err, ErrQueueClosed) {
		t.Fatalf("Enqueue after Close = %v, want ErrQueueClosed", err)
	}
	if err := q.Renew(ctx, claim.Job.ID, claim.Token); err != nil {
		t.Fatalf("in-flight Renew after Close failed: %v", err)
	}
	if err := q.Ack(ctx, claim.Job.ID, claim.Token); err != nil {
		t.Fatalf("in-flight Ack after Close failed: %v", err)
	}
}
