package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

func TestHealth(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var body map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&body); err != nil {
		t.Fatalf("decode health response: %v", err)
	}
	if body["status"] != "ok" {
		t.Errorf("expected status ok, got %q", body["status"])
	}
}

func TestListQuests(t *testing.T) {
	seed := domain.SeedQuests()
	s := New(seed)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
	s.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests response: %v", err)
	}
	if len(quests) != len(seed) {
		t.Fatalf("expected %d quests, got %d", len(seed), len(quests))
	}
	if quests[0].Name != seed[0].Name {
		t.Errorf("expected first quest %q, got %q", seed[0].Name, quests[0].Name)
	}
}

func patchQuest(t *testing.T, s *Server, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/quests/"+id, strings.NewReader(body))
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestUpdateQuestStatus(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0]

	rec := patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var updated domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&updated); err != nil {
		t.Fatalf("decode updated quest: %v", err)
	}
	if updated.Status != domain.StatusCompleted {
		t.Errorf("expected status completed, got %q", updated.Status)
	}

	// The change is visible in the list endpoint too.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
	s.Handler().ServeHTTP(rec, req)
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests response: %v", err)
	}
	if quests[0].Status != domain.StatusCompleted {
		t.Errorf("expected listed status completed, got %q", quests[0].Status)
	}
}

func TestUpdateQuestInvalidStatus(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := patchQuest(t, s, domain.SeedQuests()[0].ID, `{"status":"unknown"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestUpdateQuestInvalidBody(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := patchQuest(t, s, domain.SeedQuests()[0].ID, `not json`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestUpdateQuestNotFound(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := patchQuest(t, s, "no-such-quest", `{"status":"completed"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}
