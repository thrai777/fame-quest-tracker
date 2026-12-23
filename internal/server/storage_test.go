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
// persists through the storage interface, and can be told to fail
// or to report a version conflict.
type fakeStorage struct {
	st        state
	version   int64
	loaded    bool
	saves     []state
	replaces  []state
	failSave  bool
	conflict  bool
	otherFame int // fame total another instance wrote, for conflicts
}

func (f *fakeStorage) load() (state, int64, error) {
	if !f.loaded {
		f.st = seedState()
		f.loaded = true
	}
	return f.st, f.version, nil
}

func (f *fakeStorage) save(st state, expected int64) (int64, error) {
	if f.conflict {
		// Another instance wrote first; storage now holds its state.
		f.st.FameTotal = f.otherFame
		f.version++
		return 0, errVersionConflict
	}
	if f.failSave {
		return 0, errors.New("save failed")
	}
	if expected != f.version {
		return 0, errVersionConflict
	}
	f.saves = append(f.saves, st)
	f.st = st
	f.version++
	return f.version, nil
}

func (f *fakeStorage) replace(st state, expected int64) (int64, error) {
	f.replaces = append(f.replaces, st)
	return f.save(st, expected)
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

	// インポートは replace 経由で原子的に置き換える
	rec := doRequest(t, s, http.MethodPost, "/api/import",
		`{"version":2,"fameTotal":100,"currentDate":"8/1","quests":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: expected 200, got %d", rec.Code)
	}
	if len(fake.replaces) != 1 || fake.replaces[0].FameTotal != 100 {
		t.Errorf("expected one replace with fame 100, got %+v", fake.replaces)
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
		t.Errorf("fame not resynced after save failure: %d", fame.Total)
	}
}

func TestServerConflictResyncsAndReturns409(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	// 別インスタンスが先に名声6000を保存した想定
	fake.conflict = true
	fake.otherFame = 6000
	rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("PUT /api/fame with conflict: expected 409, got %d", rec.Code)
	}
	rec = doRequest(t, s, http.MethodGet, "/api/fame", "")
	var fame fameResponse
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != 6000 {
		t.Errorf("memory not resynced to other instance's state: %d", fame.Total)
	}
}

// TestPostgresStorage exercises the real Postgres backend. It runs
// only when FQT_TEST_DATABASE_URL points at a disposable database
// (CI provides one; locally a Neon dev branch works too).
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

	st, version, err := store.load()
	if err != nil {
		t.Fatalf("load (seed): %v", err)
	}
	if st.FameTotal != domain.SeedFameTotal || version != 0 {
		t.Errorf("seed = fame %d version %d, want %d / 0", st.FameTotal, version, domain.SeedFameTotal)
	}

	st.FameTotal = 6000
	version, err = store.save(st, version)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if version != 1 {
		t.Errorf("version after save = %d, want 1", version)
	}

	// 古いバージョンでの保存は競合として拒否され、履歴も増えない
	if _, err := store.save(st, 0); !errors.Is(err, errVersionConflict) {
		t.Errorf("stale save: expected errVersionConflict, got %v", err)
	}

	st.FameTotal = 7000
	version, err = store.replace(st, version)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}

	loaded, loadedVersion, err := store.load()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if loaded.FameTotal != 7000 || loadedVersion != version {
		t.Errorf("loaded = fame %d version %d, want 7000 / %d", loaded.FameTotal, loadedVersion, version)
	}

	var historyCount int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM state_history`).Scan(&historyCount); err != nil {
		t.Fatalf("count history: %v", err)
	}
	// The 6000 save archives the seed; the failed stale save
	// archives nothing; replace archives the 6000 state.
	if historyCount != 2 {
		t.Errorf("history rows = %d, want 2", historyCount)
	}
	var importCount int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM state_history WHERE reason = 'import'`).Scan(&importCount); err != nil {
		t.Fatalf("count import history: %v", err)
	}
	if importCount != 1 {
		t.Errorf("import history rows = %d, want 1", importCount)
	}
}

func TestImportRejectsNULCharacter(t *testing.T) {
	s := New(domain.SeedQuests())
	body := "{\"version\":2,\"fameTotal\":100,\"quests\":[{\"id\":\"q1\",\"name\":\"a\\u0000b\",\"points\":10,\"status\":\"in_progress\"}]}"
	rec := doRequest(t, s, http.MethodPost, "/api/import", body)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("import with NUL in name: expected 400, got %d", rec.Code)
	}
}
