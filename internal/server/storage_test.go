package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"testing"

	"github.com/thrai777/fame-quest-tracker/internal/api"
	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// fakeStorage records every call so tests can verify the server
// persists through the storage interface, and can be told to fail
// or to report a version conflict.
type fakeStorage struct {
	st       state
	version  int64
	loaded   bool
	saves    []state
	failSave bool
	failLoad bool
	// commitThenFail makes save persist the state but still
	// report an error, like a commit whose response was lost.
	commitThenFail bool
	conflict       bool
	otherFame      int // fame total another instance wrote, for conflicts
}

func (f *fakeStorage) load() (state, int64, error) {
	if f.failLoad {
		return state{}, 0, errors.New("load failed")
	}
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
	if f.commitThenFail {
		f.saves = append(f.saves, st)
		f.st = st
		f.version++
		return 0, errors.New("commit result unknown")
	}
	if expected != f.version {
		return 0, errVersionConflict
	}
	f.saves = append(f.saves, st)
	f.st = st
	f.version++
	return f.version, nil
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
	var fame api.Fame
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != domain.SeedFameTotal {
		t.Errorf("fame not resynced after save failure: %d", fame.Total)
	}
}

// TestFailedSaveWithoutResyncDoesNotLeakIntoLaterSave covers the
// storage-outage path: when both the save and the resync load
// fail, the change reported as failed must not stay in memory and
// persist with the next successful save after recovery.
func TestFailedSaveWithoutResyncDoesNotLeakIntoLaterSave(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	seedCount := len(domain.SeedQuests())

	// DB停止: 保存も再同期も失敗する
	fake.failSave = true
	fake.failLoad = true
	rec := doRequest(t, s, http.MethodPost, "/api/quests", `{"name":"失敗するクエスト"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("create during outage: expected 500, got %d", rec.Code)
	}
	// 停止中は読み書きとも再同期を試みて500になる（幻の状態を
	// 返したり、その上に変更を積んだりしない）
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/quests", ""},
		{http.MethodPut, "/api/fame", `{"total":5000}`},
		{http.MethodPatch, "/api/quests/" + domain.SeedQuests()[0].ID, `{"status":"completed"}`},
		{http.MethodPost, "/api/quests", `{"name":"再送クエスト"}`},
	} {
		if rec := doRequest(t, s, c.method, c.path, c.body); rec.Code != http.StatusInternalServerError {
			t.Errorf("%s %s during outage: expected 500, got %d", c.method, c.path, rec.Code)
		}
	}
	if len(fake.st.Quests) != seedCount || fake.st.FameTotal != domain.SeedFameTotal {
		t.Errorf("storage changed during outage: %+v", fake.st)
	}

	// DB復旧後の再送: 再送分だけが保存され、失敗した分は
	// 一緒に永続化されない
	fake.failSave = false
	fake.failLoad = false
	rec = doRequest(t, s, http.MethodPost, "/api/quests", `{"name":"再送クエスト"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create after recovery: expected 201, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, s, http.MethodGet, "/api/quests", "")
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	if len(quests) != seedCount+1 {
		t.Fatalf("expected %d quests after retry, got %d", seedCount+1, len(quests))
	}
	for _, q := range quests {
		if q.Name == "失敗するクエスト" {
			t.Errorf("failed quest leaked into persisted state: %+v", q)
		}
	}
	if len(fake.st.Quests) != seedCount+1 {
		t.Errorf("stored quests = %d, want %d", len(fake.st.Quests), seedCount+1)
	}
}

// TestAmbiguousCommitResyncsFromStorage covers the other
// direction: the commit landed but its response was lost, and the
// resync load failed too. After recovery the server must adopt
// the stored state (quest present exactly once) instead of
// treating the change as never happened.
func TestAmbiguousCommitResyncsFromStorage(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	seedCount := len(domain.SeedQuests())

	fake.commitThenFail = true
	fake.failLoad = true
	rec := doRequest(t, s, http.MethodPost, "/api/quests", `{"name":"実は保存されたクエスト"}`)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("create with ambiguous commit: expected 500, got %d", rec.Code)
	}

	fake.commitThenFail = false
	fake.failLoad = false
	rec = doRequest(t, s, http.MethodGet, "/api/quests", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list after recovery: expected 200, got %d", rec.Code)
	}
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	found := 0
	for _, q := range quests {
		if q.Name == "実は保存されたクエスト" {
			found++
		}
	}
	if len(quests) != seedCount+1 || found != 1 {
		t.Errorf("expected committed quest exactly once, got %d quests (%d matches)", len(quests), found)
	}
	// 次の変更も、再同期済みの状態の上に積まれること
	if rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame after recovery: expected 200, got %d", rec.Code)
	}
	if len(fake.st.Quests) != seedCount+1 || fake.st.FameTotal != 5000 {
		t.Errorf("stored state after recovery = %d quests, fame %d", len(fake.st.Quests), fake.st.FameTotal)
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
	var fame api.Fame
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != 6000 {
		t.Errorf("memory not resynced to other instance's state: %d", fame.Total)
	}
}

// TestCreateRetryAfterAmbiguousCommit covers the lost-confirmation
// path: the commit landed but the API answered 500, and the client
// retries with the same idempotency key. Exactly one quest must
// exist afterwards.
func TestCreateRetryAfterAmbiguousCommit(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	seedCount := len(domain.SeedQuests())
	body := `{"name":"結果不明の作成","idempotencyKey":"retry-key-1"}`

	fake.commitThenFail = true
	rec := doRequest(t, s, http.MethodPost, "/api/quests", body)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("ambiguous create: expected 500, got %d", rec.Code)
	}

	fake.commitThenFail = false
	rec = doRequest(t, s, http.MethodPost, "/api/quests", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry after ambiguous commit: expected 200, got %d: %s", rec.Code, rec.Body)
	}
	var quest domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quest); err != nil {
		t.Fatalf("decode retried quest: %v", err)
	}
	found := 0
	for _, q := range fake.st.Quests {
		if q.ID == quest.ID {
			found++
		}
	}
	if len(fake.st.Quests) != seedCount+1 || found != 1 {
		t.Errorf("expected the quest exactly once in storage, got %d quests (%d matches)",
			len(fake.st.Quests), found)
	}
}

// TestStaleScreenAfterReplacementByOlderVersion mirrors a rollout
// where the older version (with import) replaces the whole state
// in the shared storage: a screen loaded before the replacement
// must not update a same-id quest in the replaced state. The
// first stale mutation still hits the storage version conflict
// and resyncs; after that, the generation check rejects it.
func TestStaleScreenAfterReplacementByOlderVersion(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	target := domain.SeedQuests()[0]

	// 旧版のインポートが状態を丸ごと置き換えた想定: 同じidの
	// クエストが別の状態で入り、世代が進む
	replaced := seedState()
	replaced.Generation = 1
	replaced.Quests[0].Status = domain.StatusCompleted
	fake.st = replaced
	fake.version++

	// 置換前の画面（世代0）からの操作は409で、置換後の状態は
	// 変わらない
	rec := requestWithGeneration(t, s, http.MethodPatch, "/api/quests/"+target.ID,
		`{"status":"failed"}`, "0")
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale patch before resync: expected 409, got %d", rec.Code)
	}
	if fake.st.Quests[0].Status != domain.StatusCompleted {
		t.Errorf("replaced state must not change: status = %q", fake.st.Quests[0].Status)
	}

	// 再同期後も世代0の操作は世代照合で409になる
	rec = requestWithGeneration(t, s, http.MethodPatch, "/api/quests/"+target.ID,
		`{"status":"failed"}`, "0")
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale patch after resync: expected 409, got %d", rec.Code)
	}
	if s.quests[0].Status != domain.StatusCompleted {
		t.Errorf("stale patch must not apply after resync: status = %q", s.quests[0].Status)
	}

	// 置換後の画面（世代1）からは通常どおり操作できる
	rec = requestWithGeneration(t, s, http.MethodPatch, "/api/quests/"+target.ID,
		`{"status":"in_progress"}`, "1")
	if rec.Code != http.StatusOK {
		t.Fatalf("current-generation patch: expected 200, got %d", rec.Code)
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
	version, err = store.save(st, version)
	if err != nil {
		t.Fatalf("second save: %v", err)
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
	// archives nothing; the 7000 save archives the 6000 state.
	if historyCount != 2 {
		t.Errorf("history rows = %d, want 2", historyCount)
	}
	var saveCount int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM state_history WHERE reason = 'save'`).Scan(&saveCount); err != nil {
		t.Fatalf("count save history: %v", err)
	}
	if saveCount != 2 {
		t.Errorf("save history rows = %d, want 2", saveCount)
	}
}

func fameSeqOf(t *testing.T, rec interface{ Header() http.Header }) int64 {
	t.Helper()
	seq, err := strconv.ParseInt(rec.Header().Get(fameSeqHeader), 10, 64)
	if err != nil {
		t.Fatalf("parse %s %q: %v", fameSeqHeader,
			rec.Header().Get(fameSeqHeader), err)
	}
	return seq
}

// TestFameSeqAcrossInstances: instance A reaches a high storage
// version through non-fame saves, instance B loads and publishes
// a seq anchored to that version, and A's next fame write must
// publish above it, not restart from a low in-memory counter.
func TestFameSeqAcrossInstances(t *testing.T) {
	fake := &fakeStorage{}
	a, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage A: %v", err)
	}
	for range 5 {
		if rec := doRequest(t, a, http.MethodPut, "/api/date",
			`{"date":"7/29"}`); rec.Code != http.StatusOK {
			t.Fatalf("PUT /api/date: expected 200, got %d", rec.Code)
		}
	}
	b, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage B: %v", err)
	}
	seen := fameSeqOf(t, doRequest(t, b, http.MethodGet, "/api/fame", ""))
	if seen == 0 {
		t.Fatalf("seq published by B = 0; want anchored to storage version")
	}
	rec := doRequest(t, a, http.MethodPut, "/api/fame", `{"total":5000}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame on A: expected 200, got %d", rec.Code)
	}
	if seq := fameSeqOf(t, rec); seq <= seen {
		t.Errorf("fame write seq from A = %d; want > %d seen from B", seq, seen)
	}
}

// TestFameSeqSaveFailureDoesNotPublishUnpersisted: increments
// from failed saves must not leak into a later GET, and a
// restart after such failures must not undercut the seq the
// screen already saw.
func TestFameSeqSaveFailureDoesNotPublishUnpersisted(t *testing.T) {
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame: expected 200, got %d", rec.Code)
	}
	persisted := fameSeqOf(t, rec)

	fake.failSave = true
	for range 2 {
		if rec := doRequest(t, s, http.MethodPut, "/api/fame",
			`{"total":6000}`); rec.Code != http.StatusInternalServerError {
			t.Fatalf("PUT /api/fame with failing storage: "+
				"expected 500, got %d", rec.Code)
		}
	}
	fake.failSave = false
	seen := fameSeqOf(t, doRequest(t, s, http.MethodGet, "/api/fame", ""))
	if seen != persisted {
		t.Errorf("seq after failed saves = %d; want persisted %d",
			seen, persisted)
	}

	// Restart over the same storage: seq must not reset below
	// what the screen saw, and the next write must advance past it.
	s2, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage (restart): %v", err)
	}
	if seq := fameSeqOf(t, doRequest(t, s2, http.MethodGet,
		"/api/fame", "")); seq < seen {
		t.Errorf("seq after restart = %d; want >= %d", seq, seen)
	}
	rec = doRequest(t, s2, http.MethodPut, "/api/fame", `{"total":6000}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame after restart: expected 200, got %d",
			rec.Code)
	}
	if seq := fameSeqOf(t, rec); seq <= seen {
		t.Errorf("write seq after restart = %d; want > %d", seq, seen)
	}
}
