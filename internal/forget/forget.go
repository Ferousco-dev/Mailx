// Package forget implements MailX's deliver-and-forget promise (v0.48):
// a message's content exists only while it is in flight. Once its outcome
// is terminal (delivered, failed, bounced, suppressed) the raw MIME and
// attachments are deleted from disk and the subject and From header are
// cleared from the database. What stays is the delivery receipt: status,
// recipients, attempts and the remote server's replies, which the regular
// retention purge deletes later.
package forget

import (
	"context"
	"errors"
	"fmt"
)

// ContentStore deletes a message's on-disk content. Deleting content that
// is already gone must succeed. *storage.FileStore satisfies it.
type ContentStore interface {
	Delete(id string) error
}

// Records is the database side. *database.DB satisfies it.
type Records interface {
	MessageIsTerminal(ctx context.Context, messageID string) (bool, error)
	MarkContentForgotten(ctx context.Context, messageID string) error
	ListUnforgottenMessages(ctx context.Context, limit int) ([]string, error)
}

// Forgetter deletes the content of messages whose outcome is terminal.
type Forgetter struct {
	store   ContentStore
	records Records
}

func New(store ContentStore, records Records) (*Forgetter, error) {
	if store == nil || records == nil {
		return nil, errors.New("forget: store and records are required")
	}
	return &Forgetter{store: store, records: records}, nil
}

// ErrNotTerminal means the message is still in flight, so its content is
// still needed and nothing was deleted.
var ErrNotTerminal = errors.New("forget: message is not terminal")

// Forget deletes one message's content. It first confirms in the database
// that the outcome is terminal and refuses otherwise, so content still
// needed for delivery is never deleted. The disk content goes before the
// database mark, so a crash in between leaves a row the sweep will find
// again, never a row that claims content is gone while it is still on disk.
func (f *Forgetter) Forget(ctx context.Context, messageID string) error {
	terminal, err := f.records.MessageIsTerminal(ctx, messageID)
	if err != nil {
		return fmt.Errorf("forget: check status of %s: %w", messageID, err)
	}
	if !terminal {
		return fmt.Errorf("%w: %s", ErrNotTerminal, messageID)
	}
	if err := f.store.Delete(messageID); err != nil {
		return fmt.Errorf("forget: delete content of %s: %w", messageID, err)
	}
	if err := f.records.MarkContentForgotten(ctx, messageID); err != nil {
		return fmt.Errorf("forget: mark %s forgotten: %w", messageID, err)
	}
	return nil
}

// SweepBatch is how many messages one sweep round loads at a time.
const SweepBatch = 500

// Sweep forgets every terminal message whose content is still recorded,
// batch by batch, until none are left or ctx ends. It returns how many
// messages it forgot. A message that fails is reported in the returned
// error and retried on the next sweep; it does not stop the others.
func (f *Forgetter) Sweep(ctx context.Context) (int, error) {
	forgotten := 0
	var errs []error
	failed := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return forgotten, errors.Join(append(errs, err)...)
		}
		ids, err := f.records.ListUnforgottenMessages(ctx, SweepBatch)
		if err != nil {
			return forgotten, errors.Join(append(errs, err)...)
		}
		progressed := false
		for _, id := range ids {
			if failed[id] {
				continue
			}
			if err := f.Forget(ctx, id); err != nil {
				failed[id] = true
				errs = append(errs, err)
				continue
			}
			forgotten++
			progressed = true
		}
		// Stop when the batch was the last one, or when every id in it has
		// already failed this round (otherwise we would loop on them).
		if len(ids) < SweepBatch || !progressed {
			return forgotten, errors.Join(errs...)
		}
	}
}
