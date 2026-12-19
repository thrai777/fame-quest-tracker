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
		{"invalid status", `{"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"bogus"}]}`},
		{"duplicate id", `{"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"completed"},{"id":"a","name":"B","points":10,"route":"カイ編","status":"completed"}]}`},
		{"empty id", `{"fameTotal":0,"quests":[{"id":"","name":"A","points":10,"route":"カイ編","status":"completed"}]}`},
		{"bad delivery", `{"fameTotal":0,"quests":[{"id":"a","name":"A","points":10,"route":"カイ編","status":"in_progress","delivery":{"item":"野菜","collected":0,"required":0}}]}`},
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
	rec := doRequest(t, s, http.MethodPost, "/api/import", `{"fameTotal":0,"quests":[]}`)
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
	body := `{"fameTotal":0,"quests":[],"pad":"` + strings.Repeat("x", maxImportBodyBytes) + `"}`
	rec := doRequest(t, s, http.MethodPost, "/api/import", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}
