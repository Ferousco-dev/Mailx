package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestFileStoreAtomicSaveConcurrentAndFreshPartialRepair proves H15:
//   - concurrent Save calls for the same ID have exactly 1 winner and never
//     leave partial directories or corrupt the committed message;
//   - a fresh (<5s) partial directory is repaired immediately rather than
//     falsely returning ErrRecordExists for repairGracePeriod.
func TestFileStoreAtomicSaveConcurrentAndFreshPartialRepair(t *testing.T) {
	store, err := NewFileStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// 1. Fresh (<5s) incomplete dir is repaired immediately, not ErrRecordExists.
	partialID := strings.Repeat("e", 32)
	partialDir := filepath.Join(store.MessagesDir(), partialID)
	if err := os.MkdirAll(partialDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(partialDir, messageFile), []byte("truncated"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(testRecord(partialID, "complete body")); err != nil {
		t.Fatalf("Save on fresh incomplete dir = %v, want nil (repaired)", err)
	}
	loaded, err := store.Load(partialID)
	if err != nil || string(loaded.Raw) != "complete body" {
		t.Fatalf("loaded repaired record = (%q, %v), want complete body", string(loaded.Raw), err)
	}

	// 2. 8 concurrent Save racers for the same ID: exactly 1 succeeds, 7 get
	// ErrRecordExists, committed record is intact, and zero .tmp-* dirs linger.
	raceID := strings.Repeat("f", 32)
	const racers = 8
	start := make(chan struct{})
	var wins, exists atomic.Int32
	var wg sync.WaitGroup
	for range racers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := store.Save(testRecord(raceID, "atomic winner"))
			switch {
			case err == nil:
				wins.Add(1)
			case errors.Is(err, ErrRecordExists):
				exists.Add(1)
			default:
				t.Errorf("unexpected Save error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 || exists.Load() != racers-1 {
		t.Fatalf("wins=%d exists=%d, want 1 and %d", wins.Load(), exists.Load(), racers-1)
	}
	loaded, err = store.Load(raceID)
	if err != nil || string(loaded.Raw) != "atomic winner" {
		t.Fatalf("committed record corrupted: (%q, %v)", string(loaded.Raw), err)
	}
	entries, err := os.ReadDir(store.MessagesDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			t.Fatalf("leftover temp dir %q", e.Name())
		}
	}
}
