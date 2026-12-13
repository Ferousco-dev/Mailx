package database

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestAttemptMFAChallengeSerializesConcurrentChecks proves M4 deterministically:
// when only 1 attempt remains on an MFA challenge, a concurrent AttemptMFAChallenge
// blocks on SELECT ... FOR UPDATE instead of entering checkFn simultaneously
// (eliminating the TOCTOU bypass of maxAttempts).
func TestAttemptMFAChallengeSerializesConcurrentChecks(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	h, err := db.CreateHuman(ctx, "Ada", "ada-m4@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := db.CreateMFAChallenge(ctx, h.ID, "tok-hash-m4", now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}

	entered1 := make(chan struct{})
	release1 := make(chan struct{})
	var checks atomic.Int32
	var wg sync.WaitGroup
	wg.Add(2)

	// Racer 1 holds the challenge inside checkFn on the final allowed attempt (maxAttempts=1).
	go func() {
		defer wg.Done()
		_, _ = db.AttemptMFAChallenge(ctx, "tok-hash-m4", 1, now, func(MFAChallenge, MFASecrets) (*int64, string, error) {
			checks.Add(1)
			close(entered1)
			<-release1
			return nil, "", ErrMFAConsumed
		})
	}()
	<-entered1

	// Racer 2 starts while Racer 1 is inside checkFn. With FOR UPDATE, Racer 2
	// waits on the PostgreSQL row lock (wait_event_type='Lock') and once Racer 1
	// commits failure #1, Racer 2 observes used_at != NULL and never enters checkFn.
	go func() {
		defer wg.Done()
		_, _ = db.AttemptMFAChallenge(ctx, "tok-hash-m4", 1, now, func(MFAChallenge, MFASecrets) (*int64, string, error) {
			checks.Add(1)
			return nil, "", ErrMFAConsumed
		})
	}()

	waitDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(waitDeadline) {
		if checks.Load() > 1 {
			break // TOCTOU happened!
		}
		var waiting int
		_ = db.pool.QueryRow(ctx, `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database()
			  AND pid <> pg_backend_pid()
			  AND wait_event_type = 'Lock'`).Scan(&waiting)
		if waiting > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	close(release1)
	wg.Wait()

	if got := checks.Load(); got != 1 {
		t.Fatalf("concurrent checkFn invocations = %d, want 1 (TOCTOU bypass)", got)
	}
	c, err := db.GetMFAChallengeByHash(ctx, "tok-hash-m4")
	if err != nil {
		t.Fatal(err)
	}
	if c.FailedAttempts != 1 {
		t.Fatalf("failed_attempts = %d, want 1", c.FailedAttempts)
	}
}
