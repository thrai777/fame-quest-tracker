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

func postQuest(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/quests", strings.NewReader(body))
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestCreateQuest(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := postQuest(t, s, `{"name":"新しい人助け","points":150,"route":"カイ編","deadline":"10/5","note":"メモ"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body)
	}
	var created domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created quest: %v", err)
	}
	if !questIDPattern.MatchString(created.ID) {
		t.Errorf("created id %q does not match the id pattern", created.ID)
	}
	if created.Name != "新しい人助け" || created.Points != 150 ||
		created.Route != "カイ編" || created.Deadline != "10/5" ||
		created.Note != "メモ" {
		t.Errorf("unexpected created quest: %+v", created)
	}
	if created.Status != domain.StatusNotAccepted {
		t.Errorf("expected status not_accepted, got %q", created.Status)
	}
	if created.Delivery != nil {
		t.Errorf("expected no delivery, got %+v", created.Delivery)
	}

	// The new quest is visible in the list endpoint too.
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
	s.Handler().ServeHTTP(rec, req)
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests response: %v", err)
	}
	if len(quests) != len(domain.SeedQuests())+1 {
		t.Fatalf("expected %d quests, got %d", len(domain.SeedQuests())+1, len(quests))
	}
	if quests[len(quests)-1].ID != created.ID {
		t.Errorf("created quest not at the end of the list: %+v", quests[len(quests)-1])
	}
}

func TestCreateQuestMinimal(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := postQuest(t, s, `{"name":"最小"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body)
	}
	var created domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created quest: %v", err)
	}
	if created.Points != 0 || created.Route != "" || created.Deadline != "" {
		t.Errorf("expected zero defaults, got %+v", created)
	}
}

func TestCreateQuestDelivery(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := postQuest(t, s, `{"name":"納入","delivery":{"item":"野菜","required":30}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body)
	}
	var created domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created quest: %v", err)
	}
	if created.Delivery == nil || created.Delivery.Item != "野菜" ||
		created.Delivery.Required != 30 || created.Delivery.Collected != 0 {
		t.Errorf("unexpected delivery: %+v", created.Delivery)
	}
}

func TestCreateQuestInvalid(t *testing.T) {
	cases := map[string]string{
		"missing name":           `{"points":100}`,
		"empty name":             `{"name":""}`,
		"null name":              `{"name":null}`,
		"negative points":        `{"name":"x","points":-1}`,
		"invalid deadline":       `{"name":"x","deadline":"13/1"}`,
		"free-form deadline":     `{"name":"x","deadline":"未定"}`,
		"unknown field":          `{"name":"x","status":"completed"}`,
		"client id":              `{"name":"x","id":"my-id"}`,
		"delivery no item":       `{"name":"x","delivery":{"required":3}}`,
		"delivery empty item":    `{"name":"x","delivery":{"item":"","required":3}}`,
		"delivery required zero": `{"name":"x","delivery":{"item":"野菜","required":0}}`,
		"delivery collected":     `{"name":"x","delivery":{"item":"野菜","required":3,"collected":1}}`,
		"not json":               `not json`,
		"NUL in name":            "{\"name\":\"a\\u0000b\"}",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s := New(domain.SeedQuests())
			rec := postQuest(t, s, body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body)
			}
			if len(s.quests) != len(domain.SeedQuests()) {
				t.Errorf("invalid create must not add a quest")
			}
		})
	}
}

func TestCreateQuestOversizedBody(t *testing.T) {
	s := New(domain.SeedQuests())
	body := `{"name":"` + strings.Repeat("x", maxPatchBodyBytes) + `"}`
	rec := postQuest(t, s, body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}

// TestCreateQuestIdempotencyKey covers retrying a creation whose
// result was unknown: the same key and content returns the
// already-created quest (200, same id, no duplicate), while the
// same key with different content is a 409.
func TestCreateQuestIdempotencyKey(t *testing.T) {
	s := New(domain.SeedQuests())
	body := `{"name":"再送テスト","points":100,"idempotencyKey":"test-key-1"}`

	rec := postQuest(t, s, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first create: expected 201, got %d: %s", rec.Code, rec.Body)
	}
	var created domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&created); err != nil {
		t.Fatalf("decode created quest: %v", err)
	}

	// 状態が進んでいても、同じキー・同じ内容の再送は既存を返す
	if rec := patchQuest(t, s, created.ID, `{"status":"in_progress"}`); rec.Code != http.StatusOK {
		t.Fatalf("patch created quest: expected 200, got %d", rec.Code)
	}
	rec = postQuest(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry: expected 200, got %d: %s", rec.Code, rec.Body)
	}
	var retried domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&retried); err != nil {
		t.Fatalf("decode retried quest: %v", err)
	}
	if retried.ID != created.ID || retried.Status != domain.StatusInProgress {
		t.Errorf("retry must return the existing quest, got %+v", retried)
	}
	if len(s.quests) != len(domain.SeedQuests())+1 {
		t.Errorf("retry must not add a duplicate: %d quests", len(s.quests))
	}

	// 同じキーで内容が違うのは再送ではなく409
	rec = postQuest(t, s, `{"name":"別のクエスト","idempotencyKey":"test-key-1"}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("same key, different content: expected 409, got %d", rec.Code)
	}
	if len(s.quests) != len(domain.SeedQuests())+1 {
		t.Errorf("conflicting key reuse must not add a quest")
	}

	// 違うキーなら同じ内容でも別クエストになる
	rec = postQuest(t, s, `{"name":"再送テスト","points":100,"idempotencyKey":"test-key-2"}`)
	if rec.Code != http.StatusCreated {
		t.Errorf("different key: expected 201, got %d", rec.Code)
	}
}

func TestCreateQuestInvalidIdempotencyKey(t *testing.T) {
	cases := map[string]string{
		"empty":     `{"name":"x","idempotencyKey":""}`,
		"bad chars": `{"name":"x","idempotencyKey":"a b/c"}`,
		"too long":  `{"name":"x","idempotencyKey":"` + strings.Repeat("a", maxIdempotencyKeyLength+1) + `"}`,
		"leading -": `{"name":"x","idempotencyKey":"-abc"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s := New(domain.SeedQuests())
			rec := postQuest(t, s, body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body)
			}
			if len(s.quests) != len(domain.SeedQuests()) {
				t.Errorf("invalid key must not add a quest")
			}
		})
	}
}

func requestWithGeneration(t *testing.T, s *Server, method, path, body, generation string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if generation != "" {
		req.Header.Set(generationHeader, generation)
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}

// TestGenerationCheckOnMutations covers the stale-screen guard:
// responses report the state generation, mutations echoing a
// different generation (a screen loaded before the whole state
// was replaced, e.g. by an older version's import during a
// rollout) are rejected with 409 and change nothing, and a
// missing header keeps plain curl calls working.
func TestGenerationCheckOnMutations(t *testing.T) {
	s := New(domain.SeedQuests())
	s.generation = 7
	target := domain.SeedQuests()[0]

	rec := requestWithGeneration(t, s, http.MethodGet, "/api/quests", "", "")
	if got := rec.Header().Get(generationHeader); got != "7" {
		t.Errorf("list generation header = %q; want 7", got)
	}

	// Matching generation: applied, and the response reports it.
	rec = requestWithGeneration(t, s, http.MethodPatch, "/api/quests/"+target.ID,
		`{"status":"completed"}`, "7")
	if rec.Code != http.StatusOK {
		t.Fatalf("matching generation: expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get(generationHeader); got != "7" {
		t.Errorf("patch generation header = %q; want 7", got)
	}

	// Stale generation: every mutation is a 409 and changes nothing.
	stale := []struct{ method, path, body string }{
		{http.MethodPatch, "/api/quests/" + target.ID, `{"status":"failed"}`},
		{http.MethodPost, "/api/quests", `{"name":"置換前の画面から"}`},
		{http.MethodPut, "/api/fame", `{"total":1}`},
		{http.MethodPut, "/api/date", `{"date":"1/1"}`},
	}
	for _, c := range stale {
		rec = requestWithGeneration(t, s, c.method, c.path, c.body, "6")
		if rec.Code != http.StatusConflict {
			t.Errorf("%s %s with stale generation: expected 409, got %d",
				c.method, c.path, rec.Code)
		}
		if got := rec.Header().Get(generationHeader); got != "7" {
			t.Errorf("%s %s stale response generation = %q; want 7",
				c.method, c.path, got)
		}
	}
	if s.quests[0].Status != domain.StatusCompleted {
		t.Errorf("stale patch must not apply: status = %q", s.quests[0].Status)
	}
	if len(s.quests) != len(domain.SeedQuests()) {
		t.Errorf("stale create must not add a quest")
	}
	if s.fameTotal != domain.SeedFameTotal {
		t.Errorf("stale fame PUT must not apply: total = %d", s.fameTotal)
	}
	if s.currentDate != domain.SeedCurrentDate {
		t.Errorf("stale date PUT must not apply: date = %q", s.currentDate)
	}

	// Malformed header: 400.
	rec = requestWithGeneration(t, s, http.MethodPatch, "/api/quests/"+target.ID,
		`{"status":"failed"}`, "not-a-number")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("malformed generation: expected 400, got %d", rec.Code)
	}

	// Missing header: accepted (curl compatibility).
	rec = requestWithGeneration(t, s, http.MethodPatch, "/api/quests/"+target.ID,
		`{"status":"in_progress"}`, "")
	if rec.Code != http.StatusOK {
		t.Errorf("missing generation: expected 200, got %d", rec.Code)
	}
}
