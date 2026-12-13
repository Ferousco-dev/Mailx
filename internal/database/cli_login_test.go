package database

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestCLILoginLifecycle(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	l, err := db.CreateCLILogin(ctx, "  laptop  ", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.UserCode) != 8 || len(l.DeviceCode) < 40 {
		t.Fatalf("codes: %+v", l)
	}
	if _, _, _, err := db.ClaimCLILogin(ctx, l.DeviceCode, now); !errors.Is(err, ErrCLILoginPending) {
		t.Fatalf("first poll: %v", err)
	}
	// Polling again at once is too fast.
	if _, _, _, err := db.ClaimCLILogin(ctx, l.DeviceCode, now.Add(time.Second)); !errors.Is(err, ErrCLILoginSlowDown) {
		t.Fatalf("fast poll: %v", err)
	}
	// Past the expiry the code is dead for both sides.
	later := now.Add(CLILoginTTL + time.Second)
	if _, err := db.GetPendingCLILogin(ctx, l.UserCode, later); !errors.Is(err, ErrNotFound) {
		t.Fatalf("view expired: %v", err)
	}
	if _, _, _, err := db.ClaimCLILogin(ctx, l.DeviceCode, later); !errors.Is(err, ErrCLILoginExpired) {
		t.Fatalf("poll expired: %v", err)
	}
	got, err := db.GetPendingCLILogin(ctx, "  "+FormatUserCode(l.UserCode)+" ", now)
	if err != nil || got.ClientName != "laptop" {
		t.Fatalf("view by typed code: %+v %v", got, err)
	}
}

func TestUserCodeAlphabet(t *testing.T) {
	for i := 0; i < 200; i++ {
		c, err := randomUserCode()
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range c {
			if r == 'A' || r == 'E' || r == 'I' || r == 'O' || r == 'U' || r == 'Y' {
				t.Fatalf("vowel in %q", c)
			}
		}
	}
}

// Two polls racing after approval: exactly one gets the tenant, so exactly
// one key is minted.
func TestCLILoginClaimedOnce(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	h, err := db.CreateHuman(ctx, "Ada", "ada-cli@example.com", "x")
	if err != nil {
		t.Fatal(err)
	}
	org, err := db.CreateOrganization(ctx, h.ID, "Acme")
	if err != nil {
		t.Fatal(err)
	}
	l, err := db.CreateCLILogin(ctx, "laptop", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ApproveCLILogin(ctx, l.UserCode, org.ID, h.ID, now); err != nil {
		t.Fatal(err)
	}
	const racers = 10
	wins := make(chan string, racers)
	errs := make(chan error, racers)
	for i := 0; i < racers; i++ {
		go func() {
			tenant, _, _, err := db.ClaimCLILogin(ctx, l.DeviceCode, now.Add(5*time.Second))
			if err != nil {
				errs <- err
				return
			}
			wins <- tenant
		}()
	}
	won := 0
	for i := 0; i < racers; i++ {
		select {
		case tenant := <-wins:
			if tenant != org.ID {
				t.Fatalf("tenant %q", tenant)
			}
			won++
		case err := <-errs:
			if !errors.Is(err, ErrCLILoginExpired) {
				t.Fatalf("loser: %v", err)
			}
		}
	}
	if won != 1 {
		t.Fatalf("%d racers collected the login, want 1", won)
	}
}

// A login approved between the claim and the status read is still live:
// the CLI keeps polling and claims it next time, instead of being told it
// expired.
func TestCLILoginPollStateApprovedIsPending(t *testing.T) {
	now := time.Now()
	if err := cliLoginPollState("approved", now.Add(time.Minute), nil, now); !errors.Is(err, ErrCLILoginPending) {
		t.Fatalf("live approval: want pending, got %v", err)
	}
	if err := cliLoginPollState("approved", now.Add(-time.Second), nil, now); !errors.Is(err, ErrCLILoginExpired) {
		t.Fatalf("expired approval: want expired, got %v", err)
	}
	if err := cliLoginPollState("consumed", now.Add(time.Minute), nil, now); !errors.Is(err, ErrCLILoginExpired) {
		t.Fatalf("consumed: want expired, got %v", err)
	}
}
