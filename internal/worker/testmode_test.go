package worker

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ferousco-dev/mailx/internal/database"
	"github.com/Ferousco-dev/mailx/internal/delivery"
	"github.com/Ferousco-dev/mailx/internal/mail"
	"github.com/Ferousco-dev/mailx/internal/queue"
	"github.com/Ferousco-dev/mailx/internal/retry"
	"github.com/Ferousco-dev/mailx/internal/storage"
)

type testModeFakeStore struct {
	mu       sync.Mutex
	recorded []struct{ msgID, outcome, recipient string }
}

func (s *testModeFakeStore) Load(context.Context, string) (DurableDeliveryState, error) {
	return DurableDeliveryState{RetryState: &retry.State{}}, nil
}

func (s *testModeFakeStore) Persist(context.Context, string, retry.DeliveryAttempt, retry.Outcome) error {
	return nil
}

func (s *testModeFakeStore) RecordTestOutcomes(_ context.Context, messageID string, outcomes []database.TestOutcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range outcomes {
		s.recorded = append(s.recorded, struct{ msgID, outcome, recipient string }{messageID, o.Outcome, o.Recipient})
	}
	return nil
}

type panicDeliverer struct {
	calls atomic.Int32
}

func (d *panicDeliverer) Deliver(context.Context, delivery.Request) (delivery.Result, error) {
	d.calls.Add(1)
	return delivery.Result{}, nil
}

// TestWorkerTestModeNeverLeavesServer proves Item 14 at the worker boundary:
// delivered@test.mailx.dev, bounced@test.mailx.dev, and complained@test.mailx.dev
// produce zero Deliver/SMTP calls and record the matching test outcomes.
func TestWorkerTestModeNeverLeavesServer(t *testing.T) {
	store, err := storage.NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	q, err := queue.NewMemoryQueue(16)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	del := &panicDeliverer{}
	coord, err := retry.NewCoordinator(del, retry.DefaultBackoffPolicy(), retry.DefaultAttemptLimit())
	if err != nil {
		t.Fatal(err)
	}
	outcomes := &testModeFakeStore{}
	pool, err := NewPool(q, store, coord, outcomes, Config{Workers: 1})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		id      string
		rcpt    string
		wantOut string
	}{
		{"00000000000000000000000000000001", "<delivered@test.mailx.dev>", "delivered"},
		{"00000000000000000000000000000002", "<bounced+hard@test.mailx.dev>", "bounced"},
		{"00000000000000000000000000000003", "<complained@test.mailx.dev>", "complained"},
	}
	for _, tc := range cases {
		if err := store.Save(storage.MessageRecord{
			ID: tc.id, ReceivedAt: time.Now().UTC(),
			Envelope: mail.Envelope{MailFrom: "<a@example.com>", Recipients: []string{tc.rcpt}},
			Message:  mail.Message{Raw: "From: a@example.com\r\nTo: " + tc.rcpt + "\r\nSubject: hi\r\n\r\nbody\r\n"},
		}); err != nil {
			t.Fatal(err)
		}
		if err := q.Enqueue(context.Background(), queue.Job{ID: tc.id, MessageID: tc.id}); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- pool.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		outcomes.mu.Lock()
		n := len(outcomes.recorded)
		outcomes.mu.Unlock()
		if n == len(cases) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if del.calls.Load() != 0 {
		t.Fatalf("Deliver called %d times for @test.mailx.dev, want 0", del.calls.Load())
	}
	outcomes.mu.Lock()
	defer outcomes.mu.Unlock()
	if len(outcomes.recorded) != len(cases) {
		t.Fatalf("recorded = %d, want %d", len(outcomes.recorded), len(cases))
	}
	got := map[string]string{}
	for _, r := range outcomes.recorded {
		got[r.msgID] = r.outcome
	}
	for _, tc := range cases {
		if got[tc.id] != tc.wantOut {
			t.Fatalf("%s outcome = %q, want %q", tc.id, got[tc.id], tc.wantOut)
		}
	}
}
