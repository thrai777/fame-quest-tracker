package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strconv"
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

func putQuest(t *testing.T, s *Server, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/quests/"+id, strings.NewReader(body))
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

// TestUpdateQuestNullField: an explicit null is rejected even
// alongside a valid field, instead of reading as absent through
// the generated api.QuestPatch nil pointers.
func TestUpdateQuestNullField(t *testing.T) {
	s := New(domain.SeedQuests())
	for _, body := range []string{
		`{"status":null}`,
		`{"status":"completed","collected":null}`,
		`{"collectedDelta":null}`,
		// encoding/json folds \u017f (ſ) to s, so this fills
		// Status too and must count as an explicit null.
		`{"\u017ftatus":null,"collected":17}`,
	} {
		rec := patchQuest(t, s, deliveryQuestID(), body)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: expected 400, got %d", body, rec.Code)
		}
	}
	for _, q := range s.quests {
		if q.ID == deliveryQuestID() &&
			(q.Status != domain.StatusInProgress || q.Delivery.Collected != 16) {
			t.Errorf("null patch must not apply: %+v", q)
		}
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

// TestCreateQuestDeliveryMergedDuplicate: a duplicated delivery
// object merges in the struct decode, as it did before the
// generated types; only a trailing null is rejected (covered in
// TestCreateQuestInvalid).
func TestCreateQuestDeliveryMergedDuplicate(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := postQuest(t, s,
		`{"name":"納入","delivery":{"item":"野菜"},"delivery":{"required":3}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body)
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
		// A trailing null after a value must not leave the
		// earlier value in place through the generated plain
		// string/int fields.
		"name value then null":        `{"name":"x","name":null}`,
		"name folded then null":       `{"NAME":"x","name":null}`,
		"delivery item then null":     `{"name":"x","delivery":{"item":"野菜","required":3,"item":null}}`,
		"delivery required then null": `{"name":"x","delivery":{"item":"野菜","required":3,"required":null}}`,
		"delivery merged null":        `{"name":"x","delivery":{"item":"野菜","required":3},"delivery":{"required":null}}`,
		"not json":                    `not json`,
		"NUL in name":                 "{\"name\":\"a\\u0000b\"}",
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
	// The matching-generation completion above added the
	// quest's 130pt; the stale fame PUT (total 1) must not
	// overwrite it.
	if s.fameTotal != domain.SeedFameTotal+target.Points {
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

func decodeQuest(t *testing.T, rec *httptest.ResponseRecorder) domain.Quest {
	t.Helper()
	var quest domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quest); err != nil {
		t.Fatalf("decode quest response: %v", err)
	}
	return quest
}

func TestEditQuestFields(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 永遠の愛の花束 130pt 期日9/1 メモあり

	rec := putQuest(t, s, target.ID,
		`{"name":"永遠の愛の花束（改）","points":0,"route":"","deadline":"","note":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	updated := decodeQuest(t, rec)
	// present zero values are real edits: points 0, cleared
	// route/deadline/note. Status is untouched.
	if updated.Name != "永遠の愛の花束（改）" || updated.Points != 0 ||
		updated.Route != "" || updated.Deadline != "" || updated.Note != "" {
		t.Errorf("unexpected edited quest: %+v", updated)
	}
	if updated.Status != target.Status {
		t.Errorf("status must be unchanged, got %q", updated.Status)
	}

	// Deadline is normalized like creation.
	rec = putQuest(t, s, target.ID, `{"deadline":"09/01"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if got := decodeQuest(t, rec).Deadline; got != "9/1" {
		t.Errorf("deadline not normalized: %q", got)
	}
}

func TestEditQuestDelivery(t *testing.T) {
	s := New(domain.SeedQuests()) // サラミス 16/30

	// Editing item/required keeps the collected count.
	rec := putQuest(t, s, deliveryQuestID(),
		`{"delivery":{"item":"新鮮な野菜","required":40}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	updated := decodeQuest(t, rec)
	if updated.Delivery == nil || updated.Delivery.Item != "新鮮な野菜" ||
		updated.Delivery.Required != 40 || updated.Delivery.Collected != 16 {
		t.Errorf("unexpected delivery after edit: %+v", updated.Delivery)
	}

	// Shrinking required below collected clamps the count.
	rec = putQuest(t, s, deliveryQuestID(),
		`{"delivery":{"item":"新鮮な野菜","required":10}}`)
	if got := decodeQuest(t, rec).Delivery.Collected; got != 10 {
		t.Errorf("collected must clamp to new required: got %d", got)
	}

	// A count change cannot ride along with an edit (unknown
	// field): the two operations are separate requests, so an
	// older version can never apply half of a combined one.
	rec = putQuest(t, s, deliveryQuestID(),
		`{"delivery":{"item":"野菜","required":30},"collectedDelta":5}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("edit+count together: expected 400, got %d: %s", rec.Code, rec.Body)
	}

	// delivery null removes the delivery.
	rec = putQuest(t, s, deliveryQuestID(), `{"delivery":null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if got := decodeQuest(t, rec).Delivery; got != nil {
		t.Errorf("delivery must be removed, got %+v", got)
	}

	// Adding a delivery to a quest that had none starts at 0.
	plain := domain.SeedQuests()[0]
	rec = putQuest(t, s, plain.ID, `{"delivery":{"item":"リナリア","required":1}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	updated = decodeQuest(t, rec)
	if updated.Delivery == nil || updated.Delivery.Collected != 0 {
		t.Errorf("new delivery must start at 0: %+v", updated.Delivery)
	}
}

func TestEditQuestInvalid(t *testing.T) {
	cases := map[string]string{
		"empty name":             `{"name":""}`,
		"null name":              `{"name":null}`,
		"null points":            `{"points":null}`,
		"status not editable":    `{"status":"completed"}`,
		"negative points":        `{"points":-1}`,
		"invalid deadline":       `{"deadline":"13/1"}`,
		"unknown field":          `{"id":"other"}`,
		"delivery no item":       `{"delivery":{"required":3}}`,
		"delivery empty item":    `{"delivery":{"item":"","required":3}}`,
		"delivery required zero": `{"delivery":{"item":"野菜","required":0}}`,
		"delivery collected":     `{"delivery":{"item":"野菜","required":3,"collected":1}}`,
		"count not editable":     `{"collected":1}`,
		"delta not editable":     `{"collectedDelta":1}`,
		"NUL in name":            "{\"name\":\"a\\u0000b\"}",
		"NUL in delivery item":   "{\"delivery\":{\"item\":\"a\\u0000b\",\"required\":3}}",
		"trailing data":          `{"name":"x"} {}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s := New(domain.SeedQuests())
			before := cloneQuests(s.quests)
			rec := putQuest(t, s, deliveryQuestID(), body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body)
			}
			if !reflect.DeepEqual(s.quests, before) {
				t.Errorf("invalid edit must not change any quest field: before=%+v after=%+v",
					before, s.quests)
			}
		})
	}
}

func TestEditQuestNotFound(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := putQuest(t, s, "no-such-quest", `{"name":"x"}`)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
}

func deleteQuest(t *testing.T, s *Server, id string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodDelete, "/api/quests/"+id, nil)
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func TestDeleteQuest(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0]

	rec := deleteQuest(t, s, target.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if deleted := decodeQuest(t, rec); deleted.ID != target.ID {
		t.Errorf("expected deleted quest %q, got %+v", target.ID, deleted)
	}
	if len(s.quests) != len(domain.SeedQuests())-1 {
		t.Fatalf("expected %d quests left, got %d",
			len(domain.SeedQuests())-1, len(s.quests))
	}

	// Deleting again is a 404, and the list no longer shows it.
	if rec := deleteQuest(t, s, target.ID); rec.Code != http.StatusNotFound {
		t.Errorf("second delete: expected 404, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/quests", nil)
	s.Handler().ServeHTTP(rec, req)
	var quests []domain.Quest
	if err := json.NewDecoder(rec.Body).Decode(&quests); err != nil {
		t.Fatalf("decode quests response: %v", err)
	}
	for _, q := range quests {
		if q.ID == target.ID {
			t.Errorf("deleted quest still listed")
		}
	}
}

func TestDeleteQuestNotFound(t *testing.T) {
	s := New(domain.SeedQuests())
	rec := deleteQuest(t, s, "no-such-quest")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}
	if len(s.quests) != len(domain.SeedQuests()) {
		t.Errorf("failed delete must not remove a quest")
	}
}

// TestEditAndDeleteGenerationCheck covers the stale-screen guard
// for the new mutations: a screen loaded before a whole-state
// replacement gets 409 for both edit and delete, changing nothing.
func TestEditAndDeleteGenerationCheck(t *testing.T) {
	s := New(domain.SeedQuests())
	s.generation = 7
	target := domain.SeedQuests()[0]

	rec := requestWithGeneration(t, s, http.MethodPut,
		"/api/quests/"+target.ID, `{"name":"置換前の画面から"}`, "6")
	if rec.Code != http.StatusConflict {
		t.Errorf("stale edit: expected 409, got %d", rec.Code)
	}
	rec = requestWithGeneration(t, s, http.MethodDelete,
		"/api/quests/"+target.ID, "", "6")
	if rec.Code != http.StatusConflict {
		t.Errorf("stale delete: expected 409, got %d", rec.Code)
	}
	if len(s.quests) != len(domain.SeedQuests()) ||
		s.quests[0].Name != target.Name {
		t.Errorf("stale edit/delete must change nothing")
	}

	rec = requestWithGeneration(t, s, http.MethodDelete,
		"/api/quests/"+target.ID, "", "7")
	if rec.Code != http.StatusOK {
		t.Errorf("matching generation delete: expected 200, got %d", rec.Code)
	}
	if got := rec.Header().Get(generationHeader); got != "7" {
		t.Errorf("delete generation header = %q; want 7", got)
	}
}

// TestEditQuestDuplicateFields: a duplicated field decodes into
// the same optional twice; the last occurrence must win outright
// instead of leaving the first one's null flag behind.
func TestEditQuestDuplicateFields(t *testing.T) {
	s := New(domain.SeedQuests()) // サラミス 16/30

	rec := putQuest(t, s, deliveryQuestID(),
		`{"delivery":null,"delivery":{"item":"野菜","required":30}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if got := decodeQuest(t, rec).Delivery; got == nil || got.Item != "野菜" {
		t.Errorf("last delivery occurrence must win, got %+v", got)
	}

	rec = putQuest(t, s, deliveryQuestID(),
		`{"delivery":{"item":"野菜","required":30},"delivery":null}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if got := decodeQuest(t, rec).Delivery; got != nil {
		t.Errorf("trailing null must remove the delivery, got %+v", got)
	}

	target := domain.SeedQuests()[0]
	rec = putQuest(t, s, target.ID, `{"name":null,"name":"重複テスト"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if got := decodeQuest(t, rec).Name; got != "重複テスト" {
		t.Errorf("last name occurrence must win, got %q", got)
	}
}

// TestEditQuestBaseConflict: base values pin the edit to what
// the editor saw; a same-field change in between is a 409 and
// changes nothing, while other fields may move freely.
func TestEditQuestBaseConflict(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0]

	rec := putQuest(t, s, target.ID,
		`{"note":"新しいメモ","base":{"note":"`+target.Note+`"}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("matching base: expected 200, got %d: %s", rec.Code, rec.Body)
	}

	// Same field edited since the base was taken: 409.
	rec = putQuest(t, s, target.ID,
		`{"note":"上書き","base":{"note":"`+target.Note+`"}}`)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale base: expected 409, got %d: %s", rec.Code, rec.Body)
	}
	if s.quests[0].Note != "新しいメモ" {
		t.Errorf("conflicting edit must not apply, note = %q", s.quests[0].Note)
	}

	// Delivery base: null means "no delivery when editing
	// started"; adding one over a delivery added meanwhile is
	// a conflict, matching item/required is not.
	delivery := domain.SeedQuests()[1]
	rec = putQuest(t, s, delivery.ID,
		`{"delivery":{"item":"野菜","required":30},"base":{"delivery":null}}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("delivery added meanwhile: expected 409, got %d", rec.Code)
	}
	rec = putQuest(t, s, delivery.ID,
		`{"delivery":null,"base":{"delivery":{"item":"`+delivery.Delivery.Item+
			`","required":30}}}`)
	if rec.Code != http.StatusOK {
		t.Errorf("matching delivery base: expected 200, got %d: %s", rec.Code, rec.Body)
	}
}

// TestCollectedDeltaItemBinding: the delta endpoint binds the
// move to the delivery item the caller saw.
func TestCollectedDeltaItemBinding(t *testing.T) {
	s := New(domain.SeedQuests()) // サラミス 野菜 16/30
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost,
			"/api/quests/"+deliveryQuestID()+"/collected-delta",
			strings.NewReader(body))
		s.Handler().ServeHTTP(rec, req)
		return rec
	}

	if rec := post(`{"delta":1,"item":"野菜"}`); rec.Code != http.StatusOK {
		t.Fatalf("matching item: expected 200, got %d: %s", rec.Code, rec.Body)
	} else if got := decodeQuest(t, rec).Delivery.Collected; got != 17 {
		t.Errorf("expected collected 17, got %d", got)
	}

	// Item edited in another tab: the stale move must not land
	// on the new item.
	if rec := putQuest(t, s, deliveryQuestID(),
		`{"delivery":{"item":"新鮮な野菜","required":30}}`); rec.Code != http.StatusOK {
		t.Fatalf("edit item: expected 200, got %d", rec.Code)
	}
	if rec := post(`{"delta":1,"item":"野菜"}`); rec.Code != http.StatusConflict {
		t.Errorf("stale item: expected 409, got %d", rec.Code)
	}
	for _, q := range s.quests {
		if q.ID == deliveryQuestID() && q.Delivery.Collected != 17 {
			t.Errorf("stale delta must not apply: collected = %d", q.Delivery.Collected)
		}
	}

	if rec := post(`{"delta":1}`); rec.Code != http.StatusBadRequest {
		t.Errorf("missing item: expected 400, got %d", rec.Code)
	}
	// A missing or null delta must not read as a present 0
	// through the generated plain int.
	for _, body := range []string{
		`{"item":"新鮮な野菜"}`,
		`{"delta":null,"item":"新鮮な野菜"}`,
		`{"delta":1,"item":null}`,
	} {
		if rec := post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("body %s: expected 400, got %d", body, rec.Code)
		}
	}
}

// TestCreateRetryAfterEditAndDelete: the creation ledger keeps
// retries matching after the quest is edited, and a retry after
// deletion conflicts instead of resurrecting the quest.
func TestCreateRetryAfterEditAndDelete(t *testing.T) {
	s := New(domain.SeedQuests())
	body := `{"name":"台帳テスト","points":50,"idempotencyKey":"ledger-key-1"}`

	rec := postQuest(t, s, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("first create: expected 201, got %d: %s", rec.Code, rec.Body)
	}
	created := decodeQuest(t, rec)

	// Edit the created quest, then retry the original creation:
	// still a match against the ledger, returning the edited
	// quest without duplicating.
	if rec := putQuest(t, s, created.ID, `{"name":"台帳テスト（改）","points":80}`); rec.Code != http.StatusOK {
		t.Fatalf("edit created: expected 200, got %d", rec.Code)
	}
	rec = postQuest(t, s, body)
	if rec.Code != http.StatusOK {
		t.Fatalf("retry after edit: expected 200, got %d: %s", rec.Code, rec.Body)
	}
	if got := decodeQuest(t, rec); got.ID != created.ID || got.Name != "台帳テスト（改）" {
		t.Errorf("retry must return the edited quest, got %+v", got)
	}
	if len(s.quests) != len(domain.SeedQuests())+1 {
		t.Errorf("retry after edit must not duplicate: %d quests", len(s.quests))
	}

	// Delete it, then retry: 409, and the quest stays deleted.
	if rec := deleteQuest(t, s, created.ID); rec.Code != http.StatusOK {
		t.Fatalf("delete created: expected 200, got %d", rec.Code)
	}
	rec = postQuest(t, s, body)
	if rec.Code != http.StatusConflict {
		t.Errorf("retry after delete: expected 409, got %d: %s", rec.Code, rec.Body)
	}
	if len(s.quests) != len(domain.SeedQuests()) {
		t.Errorf("retry after delete must not resurrect: %d quests", len(s.quests))
	}
}

// fameHeaders extracts the X-Fame-Total / X-Fame-Delta response
// headers of a quest mutation.
func fameHeaders(t *testing.T, rec *httptest.ResponseRecorder) (total, delta string) {
	t.Helper()
	return rec.Header().Get(fameTotalHeader), rec.Header().Get(fameDeltaHeader)
}

// TestFameAutoAddOnComplete: completing a quest adds its points
// to the fame total, un-completing subtracts them, and repeating
// the same transition (retry / double submit) never adds twice.
func TestFameAutoAddOnComplete(t *testing.T) {
	s := New(domain.SeedQuests()) // fame 4870, bouquet 130pt in progress
	target := domain.SeedQuests()[0]

	rec := patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete: expected 200, got %d", rec.Code)
	}
	if total, delta := fameHeaders(t, rec); total != "5000" || delta != "130" {
		t.Errorf("complete headers = total %q delta %q; want 5000/+130", total, delta)
	}
	if s.fameTotal != 5000 {
		t.Errorf("fame after complete = %d; want 5000", s.fameTotal)
	}

	// Repeating the completion (lost response retry, double
	// click) is completed -> completed and must not add again.
	rec = patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if total, delta := fameHeaders(t, rec); total != "5000" || delta != "0" {
		t.Errorf("repeat complete headers = total %q delta %q; want 5000/0", total, delta)
	}
	if s.fameTotal != 5000 {
		t.Errorf("fame after repeat complete = %d; want 5000", s.fameTotal)
	}

	// Un-completing subtracts the same points back.
	rec = patchQuest(t, s, target.ID, `{"status":"in_progress"}`)
	if total, delta := fameHeaders(t, rec); total != "4870" || delta != "-130" {
		t.Errorf("un-complete headers = total %q delta %q; want 4870/-130", total, delta)
	}
	if s.fameTotal != 4870 {
		t.Errorf("fame after un-complete = %d; want 4870", s.fameTotal)
	}
}

// TestFameAutoAddFailedTransitions: failing never adds points,
// completing from failed does, and completed -> failed
// subtracts like any other un-completion.
func TestFameAutoAddFailedTransitions(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 130pt

	patchQuest(t, s, target.ID, `{"status":"failed"}`)
	if s.fameTotal != 4870 {
		t.Errorf("fame after fail = %d; want 4870 (no addition)", s.fameTotal)
	}
	patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if s.fameTotal != 5000 {
		t.Errorf("fame after failed->completed = %d; want 5000", s.fameTotal)
	}
	patchQuest(t, s, target.ID, `{"status":"failed"}`)
	if s.fameTotal != 4870 {
		t.Errorf("fame after completed->failed = %d; want 4870", s.fameTotal)
	}
	patchQuest(t, s, target.ID, `{"status":"not_accepted"}`)
	if s.fameTotal != 4870 {
		t.Errorf("fame after failed->not_accepted = %d; want 4870", s.fameTotal)
	}
}

// TestFameAutoAddEditPoints: editing a completed quest's points
// applies only the difference; editing an uncompleted quest (or
// another field of a completed one) leaves the total alone.
func TestFameAutoAddEditPoints(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 130pt

	// Not completed yet: points edit does not move the total.
	rec := putQuest(t, s, target.ID, `{"points":200}`)
	if total, delta := fameHeaders(t, rec); total != "4870" || delta != "0" {
		t.Errorf("edit before complete headers = %q/%q; want 4870/0", total, delta)
	}

	patchQuest(t, s, target.ID, `{"status":"completed"}`) // +200
	if s.fameTotal != 5070 {
		t.Fatalf("fame after complete = %d; want 5070", s.fameTotal)
	}

	// Completed: 200 -> 150 applies -50 only.
	rec = putQuest(t, s, target.ID, `{"points":150}`)
	if total, delta := fameHeaders(t, rec); total != "5020" || delta != "-50" {
		t.Errorf("edit completed points headers = %q/%q; want 5020/-50", total, delta)
	}

	// Completed: editing another field leaves the total alone.
	rec = putQuest(t, s, target.ID, `{"note":"メモ"}`)
	if total, delta := fameHeaders(t, rec); total != "5020" || delta != "0" {
		t.Errorf("edit completed note headers = %q/%q; want 5020/0", total, delta)
	}
	if s.fameTotal != 5020 {
		t.Errorf("fame = %d; want 5020", s.fameTotal)
	}
}

// TestFameAutoAddDelete: deleting a completed quest subtracts
// its points (consistent with un-completing); deleting an
// uncompleted one does not move the total.
func TestFameAutoAddDelete(t *testing.T) {
	s := New(domain.SeedQuests())
	bouquet := domain.SeedQuests()[0] // 130pt
	salamis := domain.SeedQuests()[1] // 200pt

	patchQuest(t, s, bouquet.ID, `{"status":"completed"}`) // 5000
	rec := deleteQuest(t, s, bouquet.ID)
	if total, delta := fameHeaders(t, rec); total != "4870" || delta != "-130" {
		t.Errorf("delete completed headers = %q/%q; want 4870/-130", total, delta)
	}

	rec = deleteQuest(t, s, salamis.ID)
	if total, delta := fameHeaders(t, rec); total != "4870" || delta != "0" {
		t.Errorf("delete in-progress headers = %q/%q; want 4870/0", total, delta)
	}
	if s.fameTotal != 4870 {
		t.Errorf("fame = %d; want 4870", s.fameTotal)
	}
}

// TestFameAutoAddClampsAtZero: after a manual overwrite below a
// completed quest's points, un-completing clamps the total at 0
// and reports the change actually applied.
func TestFameAutoAddClampsAtZero(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 130pt

	patchQuest(t, s, target.ID, `{"status":"completed"}`) // 5000
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/fame",
		strings.NewReader(`{"total":100}`))
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual fame PUT: expected 200, got %d", rec.Code)
	}

	rec = patchQuest(t, s, target.ID, `{"status":"in_progress"}`)
	if total, delta := fameHeaders(t, rec); total != "0" || delta != "-100" {
		t.Errorf("clamped un-complete headers = %q/%q; want 0/-100", total, delta)
	}
	if s.fameTotal != 0 {
		t.Errorf("fame = %d; want 0", s.fameTotal)
	}
}

// TestFameAutoAddManualOverwriteStacks: a manual PUT /api/fame
// still overwrites the total, and later automatic additions
// stack on top of the overwritten value.
func TestFameAutoAddManualOverwriteStacks(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 130pt

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/fame",
		strings.NewReader(`{"total":6000}`))
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("manual fame PUT: expected 200, got %d", rec.Code)
	}

	patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if s.fameTotal != 6130 {
		t.Errorf("fame = %d; want 6130 (6000 + 130)", s.fameTotal)
	}
}

// TestFameLimits: totals and points above maxFameTotal are
// rejected with 400, and an automatic addition that would cross
// the cap changes neither the quest nor the total (no overflow
// into a clamped 0).
func TestFameLimits(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 130pt

	// Manual total above the cap is rejected, value unchanged.
	rec := doRequest(t, s, http.MethodPut, "/api/fame",
		`{"total":1000000001}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("PUT fame over cap: expected 400, got %d", rec.Code)
	}
	if s.fameTotal != domain.SeedFameTotal {
		t.Errorf("fame after rejected PUT = %d; want %d",
			s.fameTotal, domain.SeedFameTotal)
	}

	// Points above the cap are rejected on create and edit.
	if rec := postQuest(t, s, `{"name":"上限超過","points":1000000001}`); rec.Code != http.StatusBadRequest {
		t.Errorf("create over cap: expected 400, got %d", rec.Code)
	}
	if rec := putQuest(t, s, target.ID, `{"points":1000000001}`); rec.Code != http.StatusBadRequest {
		t.Errorf("edit over cap: expected 400, got %d", rec.Code)
	}

	// Completing near the cap would cross it: 400, quest stays
	// in progress, total unchanged.
	s.fameTotal = maxFameTotal - 100
	rec = patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("complete over cap: expected 400, got %d", rec.Code)
	}
	if s.fameTotal != maxFameTotal-100 {
		t.Errorf("fame after rejected complete = %d; want %d",
			s.fameTotal, maxFameTotal-100)
	}
	if s.quests[0].Status == domain.StatusCompleted {
		t.Error("quest completed despite rejected fame addition")
	}

	// Editing a completed quest's points across the cap is
	// likewise rejected without changing the quest.
	s.fameTotal = domain.SeedFameTotal
	patchQuest(t, s, target.ID, `{"status":"completed"}`) // 5000
	s.fameTotal = maxFameTotal - 10
	rec = putQuest(t, s, target.ID, `{"points":200}`)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("edit points over cap: expected 400, got %d", rec.Code)
	}
	if s.quests[0].Points != target.Points {
		t.Errorf("points after rejected edit = %d; want %d",
			s.quests[0].Points, target.Points)
	}
	if s.fameTotal != maxFameTotal-10 {
		t.Errorf("fame after rejected edit = %d; want %d",
			s.fameTotal, maxFameTotal-10)
	}
}

// TestFameSeqOrdering: every fame write advances X-Fame-Seq, so
// the UI can discard out-of-order snapshots. A mutation that
// does not move the total reports the current seq.
func TestFameSeqOrdering(t *testing.T) {
	s := New(domain.SeedQuests())
	target := domain.SeedQuests()[0] // 130pt

	rec := doRequest(t, s, http.MethodGet, "/api/fame", "")
	if seq := rec.Header().Get(fameSeqHeader); seq != "0" {
		t.Errorf("initial seq = %q; want 0", seq)
	}

	rec = patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if seq := rec.Header().Get(fameSeqHeader); seq != "1" {
		t.Errorf("seq after complete = %q; want 1", seq)
	}

	// Repeat completion moves nothing: same seq.
	rec = patchQuest(t, s, target.ID, `{"status":"completed"}`)
	if seq := rec.Header().Get(fameSeqHeader); seq != "1" {
		t.Errorf("seq after repeat complete = %q; want 1", seq)
	}

	// Manual PUT advances the seq even with an unchanged value.
	rec = doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`)
	if seq := rec.Header().Get(fameSeqHeader); seq != "2" {
		t.Errorf("seq after manual PUT = %q; want 2", seq)
	}

	rec = patchQuest(t, s, target.ID, `{"status":"in_progress"}`)
	if seq := rec.Header().Get(fameSeqHeader); seq != "3" {
		t.Errorf("seq after un-complete = %q; want 3", seq)
	}
}

// TestFameSeqSurvivesRestart: the snapshot order is persisted, so
// a server restart never resets X-Fame-Seq below what an
// already-open screen has seen (which would make the UI discard
// every later fame update as out of order).
func TestFameSeqSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "quests.json")
	s, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile: %v", err)
	}
	target := domain.SeedQuests()[0]
	patchQuest(t, s, target.ID, `{"status":"completed"}`)
	rec := doRequest(t, s, http.MethodPut, "/api/fame", `{"total":5000}`)
	before, err := strconv.ParseInt(rec.Header().Get(fameSeqHeader), 10, 64)
	if err != nil || before == 0 {
		t.Fatalf("seq before restart = %q (err %v); want a positive number",
			rec.Header().Get(fameSeqHeader), err)
	}

	// Restart: a fresh server over the same data file.
	s2, err := NewWithDataFile(path)
	if err != nil {
		t.Fatalf("NewWithDataFile (restart): %v", err)
	}
	rec = doRequest(t, s2, http.MethodGet, "/api/fame", "")
	if seq := rec.Header().Get(fameSeqHeader); seq != strconv.FormatInt(before, 10) {
		t.Errorf("seq after restart = %q; want %d (not reset)", seq, before)
	}
	rec = patchQuest(t, s2, target.ID, `{"status":"in_progress"}`)
	after, err := strconv.ParseInt(rec.Header().Get(fameSeqHeader), 10, 64)
	if err != nil || after <= before {
		t.Errorf("seq after post-restart write = %q (err %v); want > %d",
			rec.Header().Get(fameSeqHeader), err, before)
	}
}
