package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"testing"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// fakeStorage records every call so tests can verify the server
// persists through the storage interface, and can be told to fail.
type fakeStorage struct {
	st       state
	loaded   bool
	saves    []state
	backups  []state
	failSave bool
}

func (f *fakeStorage) load() (state, error) {
	if !f.loaded {
		f.st = seedState()
		f.loaded = true
	}
	return f.st, nil
}

func (f *fakeStorage) save(st state) error {
	if f.failSave {
		return errors.New("save failed")
	}
	f.saves = append(f.saves, st)
	f.st = st
	return nil
}

func (f *fakeStorage) saveBackup(st state) error {
	f.backups = append(f.backups, st)
	return nil
}

func TestServerPersistsThroughStorage(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}

	if rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame: expected 200, got %d", rec.Code)
	}
	if len(fake.saves) != 1 || fake.saves[0].FameTotal != 5000 {
		t.Errorf("expected one save with fame 5000, got %+v", fake.saves)
	}

	// インポートでは置き換え前の状態がバックアップされる
	rec := doRequest(t, s, http.MethodPost, "/api/import",
		`{"version":2,"fameTotal":100,"currentDate":"8/1","quests":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: expected 200, got %d", rec.Code)
	}
	if len(fake.backups) != 1 || fake.backups[0].FameTotal != 5000 {
		t.Errorf("expected backup of pre-import state, got %+v", fake.backups)
	}
	if fake.st.FameTotal != 100 || fake.st.CurrentDate != "8/1" {
		t.Errorf("imported state not saved: %+v", fake.st)
	}
}

func TestServerRollsBackOnSaveFailure(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	fake.failSave = true
	rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("PUT /api/fame with failing storage: expected 500, got %d", rec.Code)
	}
	rec = doRequest(t, s, http.MethodGet, "/api/fame", "")
	var fame fameResponse
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != domain.SeedFameTotal {
		t.Errorf("fame not rolled back after save failure: %d", fame.Total)
	}
}

// TestPostgresStorage exercises the real Postgres backend. It runs
// only when FQT_TEST_DATABASE_URL points at a disposable database
// (e.g. a Neon dev branch); CI skips it.
func TestPostgresStorage(t *testing.T) {
	url := os.Getenv("FQT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FQT_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := newPostgresStorage(ctx, url)
	if err != nil {
		t.Fatalf("newPostgresStorage: %v", err)
	}
	defer store.pool.Close()
	// Start from an empty state regardless of previous runs.
	if _, err := store.pool.Exec(ctx, `DELETE FROM app_state; DELETE FROM state_history`); err != nil {
		t.Fatalf("reset tables: %v", err)
	}

	st, err := store.load()
	if err != nil {
		t.Fatalf("load (seed): %v", err)
	}
	if st.FameTotal != domain.SeedFameTotal {
		t.Errorf("seed fame = %d, want %d", st.FameTotal, domain.SeedFameTotal)
	}

	st.FameTotal = 6000
	if err := store.save(st); err != nil {
		t.Fatalf("save: %v", err)
	}
	if err := store.saveBackup(st); err != nil {
		t.Fatalf("saveBackup: %v", err)
	}

	loaded, err := store.load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.FameTotal != 6000 {
		t.Errorf("loaded fame = %d, want 6000", loaded.FameTotal)
	}

	var historyCount int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM state_history`).Scan(&historyCount); err != nil {
		t.Fatalf("count history: %v", err)
	}
	// seed save archives nothing; the 6000 save archives the seed,
	// and saveBackup adds one import row.
	if historyCount != 2 {
		t.Errorf("history rows = %d, want 2", historyCount)
	}
}
