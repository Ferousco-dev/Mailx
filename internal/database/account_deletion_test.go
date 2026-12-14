package database

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRequestAccountDeletionConcurrencyExactlyOneWinner(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	h, err := db.CreateHuman(ctx, "Ada", "ada-race@example.com", "bcrypt-hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateOrganization(ctx, h.ID, "Solo"); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	purgeAfter := now.Add(30 * 24 * time.Hour)

	const racers = 12
	start := make(chan struct{})
	var winners, already atomic.Int32
	errs := make(chan error, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			<-start
			_, derr := db.RequestAccountDeletion(ctx, h.ID, "tok-"+string(rune('a'+n)), now, purgeAfter)
			switch {
			case derr == nil:
				winners.Add(1)
			case errors.Is(derr, ErrAccountAlreadyDeleting):
				already.Add(1)
			default:
				errs <- derr
			}
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatalf("unexpected error in concurrent deletion: %v", err)
	}
	if winners.Load() != 1 || already.Load() != racers-1 {
		t.Fatalf("winners=%d already=%d, want 1 and %d", winners.Load(), already.Load(), racers-1)
	}
}

func TestRequestAccountDeletionRefusesOwnerOfSharedWorkspace(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	owner, err := db.CreateHuman(ctx, "Owner", "owner-shared@example.com", "hash1")
	if err != nil {
		t.Fatal(err)
	}
	member, err := db.CreateHuman(ctx, "Member", "member-shared@example.com", "hash2")
	if err != nil {
		t.Fatal(err)
	}
	org, err := db.CreateOrganization(ctx, owner.ID, "Team Co")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := db.CreateOrgInvitation(ctx, org.ID, owner.ID, member.Email, "inv-hash-1", time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptOrgInvitationForExistingHuman(ctx, inv.ID, org.ID, member.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	_, err = db.RequestAccountDeletion(ctx, owner.ID, "undo-hash", now, now.Add(30*24*time.Hour))
	if !errors.Is(err, ErrMustTransferOwnership) {
		t.Fatalf("err = %v, want ErrMustTransferOwnership", err)
	}
	// Owner must remain completely untouched.
	got, err := db.GetHuman(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DeletionRequestedAt != nil || got.PurgeAfter != nil {
		t.Fatalf("refused deletion still mutated human row: %+v", got)
	}
}

func TestRequestAccountDeletionRevokesSessionsKeysCLITokensAndSoloWorkspace(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	owner, err := db.CreateHuman(ctx, "Solo", "solo@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	soloOrg, err := db.CreateOrganization(ctx, owner.ID, "Solo Org")
	if err != nil {
		t.Fatal(err)
	}
	// Also make owner a non-owner member of a shared org where they minted an API key.
	otherOwner, err := db.CreateHuman(ctx, "Other", "other@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	sharedOrg, err := db.CreateOrganization(ctx, otherOwner.ID, "Shared Org")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := db.CreateOrgInvitation(ctx, sharedOrg.ID, otherOwner.ID, owner.Email, "join-shared", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptOrgInvitationForExistingHuman(ctx, inv.ID, sharedOrg.ID, owner.ID, now); err != nil {
		t.Fatal(err)
	}

	// Active refresh session, solo org key, human-created key on shared org, CLI login, tokens.
	rt, err := db.CreateRefreshToken(ctx, owner.ID, "rt-hash", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	soloKey, err := db.InsertAPIKey(ctx, NewAPIKey{
		TenantID: soloOrg.ID, Name: "solo-key", KeyID: "solokey1", SecretHash: "sec1", Scopes: []string{"emails:send"},
	})
	if err != nil {
		t.Fatal(err)
	}
	humanKey, err := db.InsertAPIKey(ctx, NewAPIKey{
		TenantID: sharedOrg.ID, Name: "my-key", KeyID: "mykey1", SecretHash: "sec2", Scopes: []string{"emails:send"}, CreatedByHumanID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := db.InsertAPIKey(ctx, NewAPIKey{
		TenantID: sharedOrg.ID, Name: "other-key", KeyID: "otherkey1", SecretHash: "sec3", Scopes: []string{"emails:send"}, CreatedByHumanID: otherOwner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	cli, err := db.CreateCLILogin(ctx, "laptop", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ApproveCLILogin(ctx, cli.UserCode, soloOrg.ID, owner.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreatePasswordResetToken(ctx, owner.ID, "reset-hash", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateEmailVerificationToken(ctx, owner.ID, "verify-hash", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.CreateMFAChallenge(ctx, owner.ID, "mfa-hash", now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	res, err := db.RequestAccountDeletion(ctx, owner.ID, "undo-hash", now, now.Add(30*24*time.Hour))
	if err != nil {
		t.Fatalf("RequestAccountDeletion: %v", err)
	}
	if len(res.SoloTenantIDs) != 1 || res.SoloTenantIDs[0] != soloOrg.ID {
		t.Fatalf("SoloTenantIDs = %v, want [%s]", res.SoloTenantIDs, soloOrg.ID)
	}

	// Session must fail at once.
	active, err := db.RefreshSessionActive(ctx, rt.ID, owner.ID, now)
	if err != nil || active {
		t.Fatalf("RefreshSessionActive = (%v, %v), want (false, nil)", active, err)
	}
	// Solo workspace key and human-created shared key must be revoked; otherOwner's key stays active.
	if k, _ := db.GetAPIKeyByKeyID(ctx, soloKey.KeyID); k.RevokedAt == nil {
		t.Fatal("solo workspace API key was not revoked")
	}
	if k, _ := db.GetAPIKeyByKeyID(ctx, humanKey.KeyID); k.RevokedAt == nil {
		t.Fatal("human-created API key on shared workspace was not revoked")
	}
	if k, _ := db.GetAPIKeyByKeyID(ctx, otherKey.KeyID); k.RevokedAt != nil {
		t.Fatal("another member's API key on shared workspace must not be revoked")
	}
	// Approved CLI login must now be denied.
	if _, _, _, err := db.ClaimCLILogin(ctx, cli.DeviceCode, now.Add(10*time.Second)); !errors.Is(err, ErrCLILoginDenied) {
		t.Fatalf("ClaimCLILogin err = %v, want ErrCLILoginDenied", err)
	}
	// Reset token, verify token, and MFA challenge must be marked used.
	if tok, _ := db.GetPasswordResetTokenByHash(ctx, "reset-hash"); tok.UsedAt == nil {
		t.Fatal("password reset token was not cancelled")
	}
	if tok, _ := db.GetEmailVerificationTokenByHash(ctx, "verify-hash"); tok.UsedAt == nil {
		t.Fatal("email verification token was not cancelled")
	}
	if ch, _ := db.GetMFAChallengeByHash(ctx, "mfa-hash"); ch.UsedAt == nil {
		t.Fatal("MFA challenge was not cancelled")
	}

	// Undo within 30 days restores the human and solo workspace, and is single-use.
	if err := db.CancelAccountDeletion(ctx, "undo-hash", now.Add(time.Hour)); err != nil {
		t.Fatalf("CancelAccountDeletion: %v", err)
	}
	if err := db.CancelAccountDeletion(ctx, "undo-hash", now.Add(2*time.Hour)); !errors.Is(err, ErrAccountDeletionTokenInvalid) {
		t.Fatalf("second undo err = %v, want ErrAccountDeletionTokenInvalid", err)
	}
	restored, err := db.GetHuman(ctx, owner.ID)
	if err != nil || restored.DeletionRequestedAt != nil {
		t.Fatalf("expected restored human, got %+v %v", restored, err)
	}
}

func TestPurgeDeletedAccountsOnlyPast30DaysIdempotentAndBlocksEmailForever(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)

	// Account A: past 30 days, owns a solo workspace with message, webhook, suppression, API key, and avatar.
	dueUser, err := db.CreateHuman(ctx, "Due", "due-purge@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	dueOrg, err := db.CreateOrganization(ctx, dueUser.ID, "Due Org")
	if err != nil {
		t.Fatal(err)
	}
	dueMsg, err := db.InsertMessage(ctx, sampleNewMessage(t, dueOrg.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.InsertAPIKey(ctx, NewAPIKey{
		TenantID: dueOrg.ID, Name: "k", KeyID: "duekey1", SecretHash: "s", Scopes: []string{"emails:send"}, CreatedByHumanID: dueUser.ID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.CreateSuppression(ctx, NewSuppression{
		TenantID: dueOrg.ID, Email: "bounced@example.net", Reason: "manual", Source: "api",
	}); err != nil {
		t.Fatal(err)
	}
	dueTopic, err := db.CreateTopic(ctx, dueOrg.ID, "news", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UnsubscribeFromTopic(ctx, dueOrg.ID, dueTopic.ID, "left@example.net"); err != nil {
		t.Fatal(err)
	}
	avatarID, err := db.SetHumanAvatar(ctx, dueUser.ID, []byte("fake-jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	_ = avatarID
	if _, err := db.RequestAccountDeletion(ctx, dueUser.ID, "undo-due", now.Add(-31*24*time.Hour), now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	// Account B: only 10 days into the 30-day window -> must NOT be purged yet.
	notDueUser, err := db.CreateHuman(ctx, "NotDue", "not-due@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RequestAccountDeletion(ctx, notDueUser.ID, "undo-not-due", now.Add(-10*24*time.Hour), now.Add(20*24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	// Account C: past 30 days, plain member of a shared workspace -> member removed, workspace & its messages stay.
	sharedOwner, err := db.CreateHuman(ctx, "KeepOwner", "keep-owner@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	sharedOrg, err := db.CreateOrganization(ctx, sharedOwner.ID, "Keep Org")
	if err != nil {
		t.Fatal(err)
	}
	sharedMsg, err := db.InsertMessage(ctx, sampleNewMessage(t, sharedOrg.ID))
	if err != nil {
		t.Fatal(err)
	}
	sharedMember, err := db.CreateHuman(ctx, "LeavingMember", "leaving@example.com", "hash")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := db.CreateOrgInvitation(ctx, sharedOrg.ID, sharedOwner.ID, sharedMember.Email, "inv-leave", now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AcceptOrgInvitationForExistingHuman(ctx, inv.ID, sharedOrg.ID, sharedMember.ID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RequestAccountDeletion(ctx, sharedMember.ID, "undo-member", now.Add(-31*24*time.Hour), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	var deletedDiskIDs []string
	res, err := db.PurgeDeletedAccounts(ctx, now, 50, func(msgID string) error {
		deletedDiskIDs = append(deletedDiskIDs, msgID)
		return nil
	})
	if err != nil {
		t.Fatalf("PurgeDeletedAccounts: %v", err)
	}
	if res.AccountsPurged != 2 || res.WorkspacesPurged != 1 || res.MessagesPurged != 1 {
		t.Fatalf("purge result = %+v, want accounts=2 workspaces=1 messages=1", res)
	}
	if len(deletedDiskIDs) != 1 || deletedDiskIDs[0] != dueMsg.ID {
		t.Fatalf("deletedDiskIDs = %v, want [%s]", deletedDiskIDs, dueMsg.ID)
	}

	// Running purge a second time is a safe idempotent no-op.
	res2, err := db.PurgeDeletedAccounts(ctx, now, 50, func(msgID string) error {
		t.Fatalf("second purge should not touch disk (%s)", msgID)
		return nil
	})
	if err != nil || res2.AccountsPurged != 0 || res2.WorkspacesPurged != 0 {
		t.Fatalf("second purge = (%+v, %v), want zero/nil", res2, err)
	}

	// Due user, avatar, and solo workspace are gone; not-due user survives; shared workspace & message survive.
	if _, err := db.GetHuman(ctx, dueUser.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dueUser still exists: %v", err)
	}
	if _, err := db.GetAvatarImage(ctx, avatarID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dueUser avatar still exists: %v", err)
	}
	if _, err := db.GetTenant(ctx, dueOrg.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("dueOrg still exists: %v", err)
	}
	if _, err := db.GetHuman(ctx, notDueUser.ID); err != nil {
		t.Fatalf("notDueUser was wrongly purged: %v", err)
	}
	if _, err := db.GetTenant(ctx, sharedOrg.ID); err != nil {
		t.Fatalf("sharedOrg was wrongly purged: %v", err)
	}
	if _, err := db.GetMessage(ctx, sharedOrg.ID, sharedMsg.ID); err != nil {
		t.Fatalf("sharedOrg message was wrongly purged: %v", err)
	}

	// Permanently purged email can NEVER be registered again (password or OAuth).
	if _, err := db.CreateHuman(ctx, "Again", "DUE-PURGE@example.com", "hash"); !errors.Is(err, ErrEmailPermanentlyBlocked) {
		t.Fatalf("re-creating purged email err = %v, want ErrEmailPermanentlyBlocked", err)
	}
	if _, _, err := db.ResolveOAuthHuman(ctx, "github", "gh-999", "due-purge@example.com", "Again", nil, true); !errors.Is(err, ErrEmailPermanentlyBlocked) {
		t.Fatalf("OAuth re-creating purged email err = %v, want ErrEmailPermanentlyBlocked", err)
	}
}
