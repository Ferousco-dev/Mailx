package forget

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
)

// fakeRecords is an in-memory messages table: status by id, plus which ids
// have been marked forgotten.
type fakeRecords struct {
	status    map[string]string
	forgotten map[string]bool
	markErr   map[string]error
	calls     []string
}

func newFakeRecords() *fakeRecords {
	return &fakeRecords{status: map[string]string{}, forgotten: map[string]bool{}, markErr: map[string]error{}}
}

func terminalStatus(s string) bool {
	switch s {
	case "delivered", "failed", "bounced", "suppressed":
		return true
	}
	return false
}

func (r *fakeRecords) MessageIsTerminal(_ context.Context, id string) (bool, error) {
	r.calls = append(r.calls, "check:"+id)
	s, ok := r.status[id]
	if !ok {
		return false, errors.New("not found")
	}
	return terminalStatus(s), nil
}

func (r *fakeRecords) MarkContentForgotten(_ context.Context, id string) error {
	r.calls = append(r.calls, "mark:"+id)
	if err := r.markErr[id]; err != nil {
		return err
	}
	if terminalStatus(r.status[id]) {
		r.forgotten[id] = true
	}
	return nil
}

func (r *fakeRecords) ListUnforgottenMessages(_ context.Context, limit int) ([]string, error) {
	var ids []string
	for id, s := range r.status {
		if terminalStatus(s) && !r.forgotten[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	if len(ids) > limit {
		ids = ids[:limit]
	}
	return ids, nil
}

type fakeStore struct {
	content   map[string]bool
	deleteErr map[string]error
	records   *fakeRecords
}

func (s *fakeStore) Delete(id string) error {
	if s.records != nil {
		s.records.calls = append(s.records.calls, "delete:"+id)
	}
	if err := s.deleteErr[id]; err != nil {
		return err
	}
	delete(s.content, id)
	return nil
}

func setup(t *testing.T) (*Forgetter, *fakeStore, *fakeRecords) {
	t.Helper()
	records := newFakeRecords()
	store := &fakeStore{content: map[string]bool{}, deleteErr: map[string]error{}, records: records}
	f, err := New(store, records)
	if err != nil {
		t.Fatal(err)
	}
	return f, store, records
}

func TestNewRequiresDependencies(t *testing.T) {
	if _, err := New(nil, newFakeRecords()); err == nil {
		t.Fatal("nil store accepted")
	}
	if _, err := New(&fakeStore{}, nil); err == nil {
		t.Fatal("nil records accepted")
	}
}

func TestForgetRefusesMessageStillInFlight(t *testing.T) {
	for _, status := range []string{"queued", "processing", "retrying"} {
		f, store, records := setup(t)
		records.status["m1"] = status
		store.content["m1"] = true

		err := f.Forget(context.Background(), "m1")
		if !errors.Is(err, ErrNotTerminal) {
			t.Fatalf("%s: Forget err = %v; want ErrNotTerminal", status, err)
		}
		if !store.content["m1"] {
			t.Fatalf("%s: content of an in-flight message was deleted", status)
		}
	}
}

func TestForgetDeletesContentThenMarks(t *testing.T) {
	for _, status := range []string{"delivered", "failed", "bounced", "suppressed"} {
		f, store, records := setup(t)
		records.status["m1"] = status
		store.content["m1"] = true

		if err := f.Forget(context.Background(), "m1"); err != nil {
			t.Fatalf("%s: %v", status, err)
		}
		if store.content["m1"] || !records.forgotten["m1"] {
			t.Fatalf("%s: content left behind", status)
		}
		want := []string{"check:m1", "delete:m1", "mark:m1"}
		if fmt.Sprint(records.calls) != fmt.Sprint(want) {
			t.Fatalf("%s: call order = %v; want %v", status, records.calls, want)
		}
	}
}

func TestForgetDoesNotMarkWhenDiskDeleteFails(t *testing.T) {
	f, store, records := setup(t)
	records.status["m1"] = "delivered"
	store.content["m1"] = true
	store.deleteErr["m1"] = errors.New("disk busy")

	if err := f.Forget(context.Background(), "m1"); err == nil {
		t.Fatal("Forget hid a disk delete failure")
	}
	if records.forgotten["m1"] {
		t.Fatal("row marked forgotten while content is still on disk")
	}
}

func TestSweepForgetsLeftoversAndSurvivesFailures(t *testing.T) {
	f, store, records := setup(t)
	total := SweepBatch + 7 // more than one batch
	for i := 0; i < total; i++ {
		id := fmt.Sprintf("d%04d", i)
		records.status[id] = "delivered"
		store.content[id] = true
	}
	records.status["live"] = "queued"
	store.content["live"] = true
	store.deleteErr["d0003"] = errors.New("disk busy")

	n, err := f.Sweep(context.Background())
	if err == nil {
		t.Fatal("Sweep hid a failure")
	}
	if n != total-1 {
		t.Fatalf("Sweep forgot %d; want %d", n, total-1)
	}
	if !store.content["live"] {
		t.Fatal("Sweep deleted an in-flight message")
	}
	if !store.content["d0003"] || records.forgotten["d0003"] {
		t.Fatal("failed message should stay for the next sweep")
	}

	// Next sweep, the disk is fine again.
	delete(store.deleteErr, "d0003")
	n, err = f.Sweep(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("second Sweep = %d, %v; want 1, nil", n, err)
	}
}

func TestSweepStopsWhenEveryMessageInABatchFails(t *testing.T) {
	f, store, records := setup(t)
	for i := 0; i < SweepBatch; i++ {
		id := fmt.Sprintf("d%04d", i)
		records.status[id] = "delivered"
		store.deleteErr[id] = errors.New("disk gone")
	}
	n, err := f.Sweep(context.Background())
	if err == nil || n != 0 {
		t.Fatalf("Sweep = %d, %v; want 0 and an error, without looping forever", n, err)
	}
}
