package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

func doRequest(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestPersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "quests.json")

	s, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile (seed): %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("seed file was not created: %v", err)
	}

	// 状態変更と名声合計の変更がファイルに残ること
	if rec := doRequest(t, s, http.MethodPatch, "/api/quests/eternal-love-bouquet", `{"status":"completed"}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH: expected 200, got %d", rec.Code)
	}
	if rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame: expected 200, got %d", rec.Code)
	}

	// 再起動相当: 同じファイルから読み直して反映されていること
	s2, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile (reload): %v", err)
	}
	rec := doRequest(t, s2, http.MethodGet, "/api/quests", "")
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	if len(quests) == 0 || quests[0].Status != domain.StatusCompleted {
		t.Errorf("expected first quest completed after reload, got %+v", quests)
	}
	rec = doRequest(t, s2, http.MethodGet, "/api/fame", "")
	var fame fameResponse
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != 5000 {
		t.Errorf("expected fame total 5000 after reload, got %d", fame.Total)
	}
}

func TestNewWithDataFileCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewWithDataFile(path); err == nil {
		t.Fatal("expected error for corrupt data file, got nil")
	}
	// 壊れたファイルが上書きされていないこと
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "{not json" {
		t.Errorf("corrupt file was overwritten: %q", data)
	}
}

func TestFameEndpoints(t *testing.T) {
	s := New(domain.SeedQuests())

	rec := doRequest(t, s, http.MethodGet, "/api/fame", "")
	var fame fameResponse
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != domain.SeedFameTotal {
		t.Errorf("expected seed fame %d, got %d", domain.SeedFameTotal, fame.Total)
	}

	// total の欠落・null・未知フィールドは 400 で、値は変わらない
	for _, body := range []string{`{}`, `{"total":null}`, `{"total":100,"bogus":1}`} {
		if rec := doRequest(t, s, http.MethodPut, "/api/fame", body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT fame %s: expected 400, got %d", body, rec.Code)
		}
	}
	rec = doRequest(t, s, http.MethodGet, "/api/fame", "")
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != domain.SeedFameTotal {
		t.Errorf("expected fame unchanged %d after rejected PUTs, got %d", domain.SeedFameTotal, fame.Total)
	}

	// 明示的な 0 は受理される
	if rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":0}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT fame total 0: expected 200, got %d", rec.Code)
	}

	// 負数は 0 にクランプ
	rec = doRequest(t, s, http.MethodPut, "/api/fame", `{"total":-100}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT fame: expected 200, got %d", rec.Code)
	}
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != 0 {
		t.Errorf("expected clamped fame 0, got %d", fame.Total)
	}
}

func TestExport(t *testing.T) {
	s := New(domain.SeedQuests())
	doRequest(t, s, http.MethodPut, "/api/fame", `{"total":6000}`)

	rec := doRequest(t, s, http.MethodGet, "/api/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export: expected 200, got %d", rec.Code)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("export: expected attachment disposition, got %q", cd)
	}
	// エクスポートは保存形式そのままなので、decodeState で
	// 読み戻せること（手元バックアップとしての完全性）
	st, err := decodeState(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("decode exported state: %v", err)
	}
	if st.FameTotal != 6000 {
		t.Errorf("expected exported fame 6000, got %d", st.FameTotal)
	}
	if len(st.Quests) != len(domain.SeedQuests()) {
		t.Errorf("expected %d exported quests, got %d", len(domain.SeedQuests()), len(st.Quests))
	}
	if st.CurrentDate != domain.SeedCurrentDate {
		t.Errorf("expected exported date %q, got %q", domain.SeedCurrentDate, st.CurrentDate)
	}
}

// TestImportRejectsIncomplete covers the destructive paths: payloads
// that decode to a zero state must be rejected, and the stored
// state must survive every rejection untouched.

// TestDecodeStateRejectsInvalid covers the destructive paths: a
// stored document that decodes to a zero or inconsistent state
// must be rejected at load instead of wiping data on the next
// save. Date fields stay lenient (legacy free-form deadlines).
func TestDecodeStateRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"not json", `{`},
		{"empty object", `{}`},
		{"null", `null`},
		{"missing fameTotal", `{"version":1,"quests":[]}`},
		{"missing quests", `{"version":1,"fameTotal":100}`},
		{"null fameTotal", `{"version":1,"fameTotal":null,"quests":[]}`},
		{"null quests", `{"version":1,"fameTotal":100,"quests":null}`},
		{"unrelated json", `{"foo":"bar"}`},
		{"wrong version", `{"version":3,"fameTotal":100,"quests":[]}`},
		{"unknown field", `{"version":1,"fameTotal":100,"quests":[],"extra":1}`},
		{"null currentDate", `{"version":2,"fameTotal":100,"currentDate":null,"quests":[]}`},
		{"invalid status", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"bogus"}]}`},
		{"duplicate id", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"completed"},{"id":"a","name":"B","points":10,"route":"カイ編","status":"completed"}]}`},
		{"empty id", `{"version":1,"fameTotal":0,"quests":[{"id":"","name":"A","points":10,"route":"カイ編","status":"completed"}]}`},
		{"id with slash", `{"version":1,"fameTotal":0,"quests":[{"id":"a/b","name":"A","points":10,"route":"カイ編","status":"completed"}]}`},
		{"negative points", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":-1,"route":"カイ編","status":"completed"}]}`},
		{"bad delivery", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"in_progress","delivery":{"item":"野菜","collected":0,"required":0}}]}`},
	}
	for _, c := range cases {
		if _, err := decodeState([]byte(c.body)); err == nil {
			t.Errorf("%s: expected error, got nil", c.name)
		}
	}
	// バージョンなし・currentDate なしの旧形式は受理される
	for _, body := range []string{
		`{"fameTotal":100,"quests":[]}`,
		`{"version":1,"fameTotal":100,"quests":[]}`,
		`{"version":2,"fameTotal":100,"currentDate":"10/3","quests":[]}`,
	} {
		if _, err := decodeState([]byte(body)); err != nil {
			t.Errorf("valid document %s rejected: %v", body, err)
		}
	}
}

func TestExportIsCompact(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := doRequest(t, s, http.MethodGet, "/api/export", "")
	if n := strings.Count(rec.Body.String(), "\n"); n != 1 {
		t.Errorf("expected compact export (1 trailing newline), got %d newlines", n)
	}
}

func getDate(t *testing.T, s *Server) string {
	t.Helper()
	rec := doRequest(t, s, http.MethodGet, "/api/date", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/date: expected 200, got %d", rec.Code)
	}
	var resp dateResponse
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode date: %v", err)
	}
	return resp.Date
}

func TestDateEndpoints(t *testing.T) {
	s := New(domain.SeedQuests())
	if got := getDate(t, s); got != domain.SeedCurrentDate {
		t.Errorf("expected seed date %q, got %q", domain.SeedCurrentDate, got)
	}

	// 先行ゼロは正規化される
	if rec := doRequest(t, s, http.MethodPut, "/api/date", `{"date":"08/05"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/date: expected 200, got %d", rec.Code)
	}
	if got := getDate(t, s); got != "8/5" {
		t.Errorf("expected normalized date 8/5, got %q", got)
	}

	// 欠落・null・未知フィールド・不正な日付は 400 で、値は変わらない
	for _, body := range []string{`{}`, `{"date":null}`, `{"date":"8/6","bogus":1}`, `{"date":"13/1"}`, `{"date":"8/31"}`, `{"date":"abc"}`} {
		if rec := doRequest(t, s, http.MethodPut, "/api/date", body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT /api/date %s: expected 400, got %d", body, rec.Code)
		}
	}
	if got := getDate(t, s); got != "8/5" {
		t.Errorf("date changed after rejected PUTs: %q", got)
	}

	// 空文字でクリアできる
	if rec := doRequest(t, s, http.MethodPut, "/api/date", `{"date":""}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/date clear: expected 200, got %d", rec.Code)
	}
	if got := getDate(t, s); got != "" {
		t.Errorf("expected cleared date, got %q", got)
	}
}

func TestLoadLegacyDeadline(t *testing.T) {
	// 期日検証が入る前のデータファイル（自由形式の期日）でも
	// 起動でき、期日はそのまま保持されること
	path := filepath.Join(t.TempDir(), "quests.json")
	legacy := `{"version":1,"fameTotal":100,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","deadline":"未定","status":"in_progress"}]}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}
	s, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile with legacy deadline: %v", err)
	}
	rec := doRequest(t, s, http.MethodGet, "/api/quests", "")
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	if len(quests) != 1 || quests[0].Deadline != "未定" {
		t.Errorf("legacy deadline not preserved: %+v", quests)
	}
}

func TestPutRejectsTrailingData(t *testing.T) {
	s := New(domain.SeedQuests())
	for _, c := range []struct{ path, body string }{
		{"/api/date", `{"date":"8/5"} garbage`},
		{"/api/date", `{"date":"8/5"}{"date":"8/6"}`},
		{"/api/fame", `{"total":100} garbage`},
	} {
		if rec := doRequest(t, s, http.MethodPut, c.path, c.body); rec.Code != http.StatusBadRequest {
			t.Errorf("PUT %s %s: expected 400, got %d", c.path, c.body, rec.Code)
		}
	}
	if got := getDate(t, s); got != domain.SeedCurrentDate {
		t.Errorf("date changed after rejected PUTs: %q", got)
	}
}

// TestCreationRecordsRoundTrip: the idempotency ledger survives
// a save/load cycle, and invalid ledger entries are rejected.
func TestCreationRecordsRoundTrip(t *testing.T) {
	st := seedState()
	st.CreationRecords = []creationRecord{
		recordOf(domain.Quest{
			ID: "q-abc", Name: "台帳", Points: 10,
			Delivery: &domain.Delivery{Item: "野菜", Required: 3, Collected: 2},
		}),
	}
	data, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	got, err := decodeState(data)
	if err != nil {
		t.Fatalf("decodeState with ledger: %v", err)
	}
	if len(got.CreationRecords) != 1 || got.CreationRecords[0].ID != "q-abc" ||
		got.CreationRecords[0].Delivery == nil ||
		got.CreationRecords[0].Delivery.Required != 3 {
		t.Errorf("ledger not preserved: %+v", got.CreationRecords)
	}

	invalid := `{"version":2,"fameTotal":0,"quests":[],"creationRecords":[` +
		`{"id":"q-abc","name":"x","points":0},{"id":"q-abc","name":"y","points":0}]}`
	if _, err := decodeState([]byte(invalid)); err == nil {
		t.Errorf("duplicate ledger ids must be rejected")
	}
}

// TestFameAutoAddPersistence: the automatic fame addition is
// saved in the same state write as the status change, so it
// survives a restart (and is not re-applied on reload).
func TestFameAutoAddPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.json")
	s, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile: %v", err)
	}
	if rec := doRequest(t, s, http.MethodPatch,
		"/api/quests/eternal-love-bouquet", `{"status":"completed"}`); rec.Code != http.StatusOK {
		t.Fatalf("PATCH complete: expected 200, got %d", rec.Code)
	}

	s2, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile (reload): %v", err)
	}
	if s2.fameTotal != 5000 {
		t.Errorf("fame after reload = %d; want 5000 (4870 + 130)", s2.fameTotal)
	}
}

// TestFameSeqCompatRead: a state document carrying fameSeq (as a
// later version writes it) must decode, and a server loaded from
// a document without the field must not start writing it, so
// rollback to a pre-field version stays possible.
func TestFameSeqCompatRead(t *testing.T) {
	st, err := decodeState([]byte(
		`{"version":2,"fameTotal":5000,"currentDate":"7/29",` +
			`"generation":0,"quests":[],"fameSeq":42}`))
	if err != nil {
		t.Fatalf("decodeState with fameSeq: %v", err)
	}
	if st.FameSeq != 42 {
		t.Errorf("decoded FameSeq = %d; want 42", st.FameSeq)
	}
	if _, err := decodeState([]byte(
		`{"version":2,"fameTotal":5000,"quests":[],"fameSeq":-1}`)); err == nil {
		t.Error("decodeState with negative fameSeq: expected error")
	}

	// Without the field on load, saves must not introduce it.
	fake := &fakeStorage{}
	s, err := newWithStorage(fake)
	if err != nil {
		t.Fatalf("newWithStorage: %v", err)
	}
	if rec := doRequest(t, s, http.MethodPut, "/api/fame",
		`{"total":5000}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame: expected 200, got %d", rec.Code)
	}
	data, err := json.Marshal(fake.saves[len(fake.saves)-1])
	if err != nil {
		t.Fatalf("marshal saved state: %v", err)
	}
	if strings.Contains(string(data), "fameSeq") {
		t.Errorf("saved state introduced fameSeq: %s", data)
	}

	// With the field on load, it is preserved (and kept current).
	fake2 := &fakeStorage{st: seedState(), loaded: true}
	fake2.st.FameSeq = 42
	s2, err := newWithStorage(fake2)
	if err != nil {
		t.Fatalf("newWithStorage (with fameSeq): %v", err)
	}
	if rec := doRequest(t, s2, http.MethodPut, "/api/fame",
		`{"total":5000}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/fame: expected 200, got %d", rec.Code)
	}
	if got := fake2.saves[len(fake2.saves)-1].FameSeq; got != 42 {
		t.Errorf("preserved FameSeq = %d; want 42", got)
	}
}
