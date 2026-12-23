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

func TestExportImportRoundTrip(t *testing.T) {
	s := New(domain.SeedQuests())
	doRequest(t, s, http.MethodPut, "/api/fame", `{"total":6000}`)

	rec := doRequest(t, s, http.MethodGet, "/api/export", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export: expected 200, got %d", rec.Code)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("export: expected attachment disposition, got %q", cd)
	}
	exported := rec.Body.String()

	// 別のサーバーにインポートして同じ状態になること
	s2 := New(nil)
	rec = doRequest(t, s2, http.MethodPost, "/api/import", exported)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: expected 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	rec = doRequest(t, s2, http.MethodGet, "/api/fame", "")
	var fame fameResponse
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != 6000 {
		t.Errorf("expected imported fame 6000, got %d", fame.Total)
	}
	rec = doRequest(t, s2, http.MethodGet, "/api/quests", "")
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	if len(quests) != len(domain.SeedQuests()) {
		t.Errorf("expected %d imported quests, got %d", len(domain.SeedQuests()), len(quests))
	}
}

func TestImportValidation(t *testing.T) {
	s := New(domain.SeedQuests())
	cases := []struct {
		name string
		body string
	}{
		{"not json", `{`},
		{"invalid status", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"bogus"}]}`},
		{"duplicate id", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"completed"},{"id":"a","name":"B","points":10,"route":"カイ編","status":"completed"}]}`},
		{"empty id", `{"version":1,"fameTotal":0,"quests":[{"id":"","name":"A","points":10,"route":"カイ編","status":"completed"}]}`},
		{"bad delivery", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"in_progress","delivery":{"item":"野菜","collected":0,"required":0}}]}`},
	}
	for _, c := range cases {
		rec := doRequest(t, s, http.MethodPost, "/api/import", c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", c.name, rec.Code)
		}
	}
	// 失敗したインポートで既存データが壊れていないこと
	rec := doRequest(t, s, http.MethodGet, "/api/quests", "")
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	if len(quests) != len(domain.SeedQuests()) {
		t.Errorf("quests changed after failed imports: %d", len(quests))
	}
}

func TestImportRequiresTokenWhenSet(t *testing.T) {
	s := New(domain.SeedQuests())
	s.SetAPIToken("secret-token")
	rec := doRequest(t, s, http.MethodPost, "/api/import", `{"version":1,"fameTotal":0,"quests":[]}`)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("import without token: expected 401, got %d", rec.Code)
	}
	rec = doRequest(t, s, http.MethodPut, "/api/fame", `{"total":1}`)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("PUT fame without token: expected 401, got %d", rec.Code)
	}
}

func TestImportOversizedBody(t *testing.T) {
	s := New(domain.SeedQuests())
	// サイズ以外は有効な本文にして、上限そのものを検査する
	body := `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"` +
		strings.Repeat("x", maxImportBodyBytes) +
		`","points":10,"route":"カイ編","status":"completed"}]}`
	rec := doRequest(t, s, http.MethodPost, "/api/import", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

// TestImportRejectsIncomplete covers the destructive paths: payloads
// that decode to a zero state must be rejected, and the stored
// state must survive every rejection untouched.
func TestImportRejectsIncomplete(t *testing.T) {
	s := New(domain.SeedQuests())
	cases := []struct {
		name string
		body string
	}{
		{"empty object", `{}`},
		{"null", `null`},
		{"missing fameTotal", `{"version":1,"quests":[]}`},
		{"missing quests", `{"version":1,"fameTotal":100}`},
		{"null fameTotal", `{"version":1,"fameTotal":null,"quests":[]}`},
		{"null quests", `{"version":1,"fameTotal":100,"quests":null}`},
		{"unrelated json", `{"foo":"bar"}`},
		{"missing version", `{"fameTotal":100,"quests":[]}`},
		{"wrong version", `{"version":3,"fameTotal":100,"quests":[]}`},
		{"unknown field", `{"version":1,"fameTotal":100,"quests":[],"extra":1}`},
		{"id with slash", `{"version":1,"fameTotal":0,"quests":[{"id":"a/b","name":"A","points":10,"route":"カイ編","status":"completed"}]}`},
		{"negative points", `{"version":1,"fameTotal":0,"quests":[{"id":"a","name":"A","points":-1,"route":"カイ編","status":"completed"}]}`},
		{"invalid currentDate", `{"version":2,"fameTotal":100,"currentDate":"13/1","quests":[]}`},
		{"null currentDate", `{"version":2,"fameTotal":100,"currentDate":null,"quests":[]}`},
		{"invalid deadline", `{"version":2,"fameTotal":100,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","deadline":"9/31","status":"in_progress"}]}`},
	}
	for _, c := range cases {
		rec := doRequest(t, s, http.MethodPost, "/api/import", c.body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", c.name, rec.Code)
		}
	}
	// どの拒否でも既存データが無事なこと
	rec := doRequest(t, s, http.MethodGet, "/api/quests", "")
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests: %v", err)
	}
	if len(quests) != len(domain.SeedQuests()) {
		t.Errorf("quests changed after rejected imports: %d", len(quests))
	}
	rec = doRequest(t, s, http.MethodGet, "/api/fame", "")
	var fame fameResponse
	if err := json.NewDecoder(rec.Body).Decode(&fame); err != nil {
		t.Fatalf("decode fame: %v", err)
	}
	if fame.Total != domain.SeedFameTotal {
		t.Errorf("fame changed after rejected imports: %d", fame.Total)
	}
}

func TestGenerationConflict(t *testing.T) {
	s := New(domain.SeedQuests())

	rec := doRequest(t, s, http.MethodGet, "/api/quests", "")
	gen := rec.Header().Get(headerStateGeneration)
	if gen == "" {
		t.Fatal("expected generation header on GET /api/quests")
	}

	// インポートで世代が進む
	rec = doRequest(t, s, http.MethodPost, "/api/import",
		`{"version":1,"fameTotal":100,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"in_progress"}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: expected 200, got %d", rec.Code)
	}
	newGen := rec.Header().Get(headerStateGeneration)
	if newGen == "" || newGen == gen {
		t.Fatalf("expected generation to change after import: %q -> %q", gen, newGen)
	}

	patch := func(generation string) int {
		req := httptest.NewRequest(http.MethodPatch, "/api/quests/a", strings.NewReader(`{"status":"completed"}`))
		if generation != "" {
			req.Header.Set(headerStateGeneration, generation)
		}
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, req)
		return rec.Code
	}
	if code := patch(gen); code != http.StatusConflict {
		t.Errorf("stale generation: expected 409, got %d", code)
	}
	if code := patch(newGen); code != http.StatusOK {
		t.Errorf("current generation: expected 200, got %d", code)
	}
	if code := patch(""); code != http.StatusOK {
		t.Errorf("no generation header: expected 200, got %d", code)
	}

	// 古い世代からのインポートも拒否されること
	req := httptest.NewRequest(http.MethodPost, "/api/import",
		strings.NewReader(`{"version":1,"fameTotal":0,"quests":[]}`))
	req.Header.Set(headerStateGeneration, gen)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusConflict {
		t.Errorf("stale generation import: expected 409, got %d", rec.Code)
	}
}

func TestImportCreatesBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.json")
	s, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile: %v", err)
	}
	rec := doRequest(t, s, http.MethodPost, "/api/import", `{"version":1,"fameTotal":100,"quests":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("import: expected 200, got %d", rec.Code)
	}
	data, err := os.ReadFile(path + ".bak")
	if err != nil {
		t.Fatalf("backup file not created: %v", err)
	}
	var bak state
	if err := json.Unmarshal(data, &bak); err != nil {
		t.Fatalf("decode backup: %v", err)
	}
	if bak.FameTotal != domain.SeedFameTotal || len(bak.Quests) != len(domain.SeedQuests()) {
		t.Errorf("backup does not hold pre-import state: %+v", bak)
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

func TestImportCurrentDate(t *testing.T) {
	s := New(domain.SeedQuests())

	// version 1（currentDate なし）のインポートでは現在の日付を保つ
	rec := doRequest(t, s, http.MethodPost, "/api/import", `{"version":1,"fameTotal":100,"quests":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("v1 import: expected 200, got %d", rec.Code)
	}
	if got := getDate(t, s); got != domain.SeedCurrentDate {
		t.Errorf("v1 import changed date: %q", got)
	}

	// version 2 の currentDate は反映される
	rec = doRequest(t, s, http.MethodPost, "/api/import", `{"version":2,"fameTotal":100,"currentDate":"10/3","quests":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("v2 import: expected 200, got %d", rec.Code)
	}
	if got := getDate(t, s); got != "10/3" {
		t.Errorf("v2 import date = %q, want 10/3", got)
	}

	// 明示的な空文字はクリアとして扱う
	rec = doRequest(t, s, http.MethodPost, "/api/import", `{"version":2,"fameTotal":100,"currentDate":"","quests":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("v2 import clear: expected 200, got %d", rec.Code)
	}
	if got := getDate(t, s); got != "" {
		t.Errorf("v2 import clear date = %q, want empty", got)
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
	// 同じ内容のインポートは厳格に拒否される
	rec = doRequest(t, s, http.MethodPost, "/api/import", legacy)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("import legacy deadline: expected 400, got %d", rec.Code)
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
