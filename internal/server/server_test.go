package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func deliveryQuestID() string {
	for _, q := range domain.SeedQuests() {
		if q.Delivery != nil {
			return q.ID
		}
	}
	return ""
}

func patchCollected(t *testing.T, s *Server, body string) domain.Quest {
	t.Helper()
	rec := patchQuest(t, s, deliveryQuestID(), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	var updated domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&updated); err != nil {
		t.Fatalf("decode updated quest: %v", err)
	}
	return updated
}

func TestUpdateQuestCollected(t *testing.T) {
	s := New(domain.SeedQuests())
	updated := patchCollected(t, s, `{"collected":20}`)
	if updated.Delivery == nil || updated.Delivery.Collected != 20 {
		t.Errorf("expected collected 20, got %+v", updated.Delivery)
	}
}

func TestUpdateQuestCollectedClamped(t *testing.T) {
	s := New(domain.SeedQuests())
	if got := patchCollected(t, s, `{"collected":100}`).Delivery.Collected; got != 30 {
		t.Errorf("expected collected clamped to 30, got %d", got)
	}
	if got := patchCollected(t, s, `{"collected":-3}`).Delivery.Collected; got != 0 {
		t.Errorf("expected collected clamped to 0, got %d", got)
	}
}

func TestUpdateQuestCollectedOnNonDelivery(t *testing.T) {
	s := New(domain.SeedQuests())
	// 最初のシードは納品クエストではない
	rec := patchQuest(t, s, domain.SeedQuests()[0].ID, `{"collected":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestUpdateQuestEmptyPatch(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := patchQuest(t, s, domain.SeedQuests()[0].ID, `{}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func patchWithToken(t *testing.T, s *Server, id, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPatch, "/api/quests/"+id, strings.NewReader(body))
	if token != "" {
		req.Header.Set("X-API-Token", token)
	}
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestUpdateQuestRequiresTokenWhenSet(t *testing.T) {
	s := New(domain.SeedQuests())
	s.SetAPIToken("secret-token")
	id := domain.SeedQuests()[0].ID

	if rec := patchWithToken(t, s, id, `{"status":"completed"}`, ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: expected 401, got %d", rec.Code)
	}
	if rec := patchWithToken(t, s, id, `{"status":"completed"}`, "wrong"); rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: expected 401, got %d", rec.Code)
	}
	if rec := patchWithToken(t, s, id, `{"status":"completed"}`, "secret-token"); rec.Code != http.StatusOK {
		t.Errorf("correct token: expected 200, got %d", rec.Code)
	}
}

func TestUpdateQuestCollectedDelta(t *testing.T) {
	s := New(domain.SeedQuests()) // シードは 16/30
	if got := patchCollected(t, s, `{"collectedDelta":1}`).Delivery.Collected; got != 17 {
		t.Errorf("delta +1: expected 17, got %d", got)
	}
	if got := patchCollected(t, s, `{"collectedDelta":-100}`).Delivery.Collected; got != 0 {
		t.Errorf("delta -100: expected clamp to 0, got %d", got)
	}
}

func TestUpdateQuestCollectedAndDeltaConflict(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := patchQuest(t, s, deliveryQuestID(), `{"collected":1,"collectedDelta":1}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestUpdateQuestOversizedBody(t *testing.T) {
	s := New(domain.SeedQuests())
	body := `{"status":"completed","pad":"` + strings.Repeat("x", maxPatchBodyBytes) + `"}`
	rec := patchQuest(t, s, domain.SeedQuests()[0].ID, body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

func TestUpdateQuestOversizedTrailingWhitespace(t *testing.T) {
	s := New(domain.SeedQuests()) // シードは 16/30
	// 有効な JSON の後ろに上限を超える空白だけを付けた場合も
	// 400 になり、更新が適用されないこと。
	body := `{"collectedDelta":1}` + strings.Repeat(" ", maxPatchBodyBytes)
	rec := patchQuest(t, s, deliveryQuestID(), body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
	if got := patchCollected(t, s, `{"collectedDelta":0}`); got.Delivery.Collected != 16 {
		t.Errorf("trailing-whitespace body must not apply: collected = %d; want 16", got.Delivery.Collected)
	}
}

// TestConcurrentListAndUpdate exercises GET and PATCH in parallel.
// Run with -race (as CI does) it fails if the list handler shares
// mutable state (the Delivery pointer) with the update handler.
func TestConcurrentListAndUpdate(t *testing.T) {
	s := New(domain.SeedQuests())
	h := s.Handler()
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
				h.ServeHTTP(httptest.NewRecorder(), req)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 25; j++ {
				body := strings.NewReader(`{"collectedDelta":1}`)
				req := httptest.NewRequest(http.MethodPatch, "/api/quests/"+deliveryQuestID(), body)
				h.ServeHTTP(httptest.NewRecorder(), req)
			}
		}()
	}
	wg.Wait()
}
