// Package server exposes the tracker as a JSON HTTP API.
package server

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// Body size caps. A status/count update is a tiny JSON document;
// an import carries the whole state, so it gets a larger budget.
// The import budget has headroom over 1MiB so that an export of a
// state imported at just under 1MiB still re-imports after the
// export adds fields the import lacked (version, generation,
// currentDate).
const (
	maxPatchBodyBytes  = 4096
	maxImportBodyBytes = 1<<20 + 64<<10
)

// headerStateGeneration carries the state generation (bumped on
// every import). Mutating requests may send it back; a mismatch
// means the client is looking at replaced data and gets a 409
// instead of writing into the new state.
const headerStateGeneration = "X-State-Generation"

// Server serves the API. State is kept in memory and, when storage
// is configured, persisted through it on every change.
type Server struct {
	mu           sync.RWMutex
	quests       []domain.Quest
	fameTotal    int
	currentDate  string // in-game date "month/day", empty when unset
	generation   int64
	store        storage // nil means in-memory only
	storeVersion int64   // version of the state as loaded from store
	apiToken     string
}

// New creates an in-memory Server serving the given quests.
func New(quests []domain.Quest) *Server {
	return &Server{
		quests:      quests,
		fameTotal:   domain.SeedFameTotal,
		currentDate: domain.SeedCurrentDate,
	}
}

// NewWithDataFile creates a Server whose state is loaded from the
// JSON file at path (seeded and created when missing) and saved
// back on every change.
func NewWithDataFile(path string) (*Server, error) {
	return newWithStorage(fileStorage{path: path})
}

// newWithStorage creates a Server backed by the given storage.
func newWithStorage(store storage) (*Server, error) {
	st, version, err := store.load()
	if err != nil {
		return nil, err
	}
	return &Server{
		quests:       st.Quests,
		fameTotal:    st.FameTotal,
		currentDate:  st.CurrentDate,
		generation:   st.Generation,
		store:        store,
		storeVersion: version,
	}, nil
}

// currentState snapshots the in-memory state. Callers must hold s.mu.
func (s *Server) currentState() state {
	return state{
		Version:     stateVersion,
		FameTotal:   s.fameTotal,
		CurrentDate: s.currentDate,
		Generation:  s.generation,
		Quests:      s.quests,
	}
}

// SetAPIToken enables token authentication for mutating requests.
// When a token is set, mutating requests must carry it in the
// X-API-Token header. An empty token disables authentication,
// which is the default for local development.
func (s *Server) SetAPIToken(token string) {
	s.apiToken = token
}

// Handler returns the HTTP routing table for the API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /api/quests", s.handleListQuests)
	mux.HandleFunc("PATCH /api/quests/{id}", s.handleUpdateQuest)
	mux.HandleFunc("GET /api/fame", s.handleGetFame)
	mux.HandleFunc("PUT /api/fame", s.handlePutFame)
	mux.HandleFunc("GET /api/date", s.handleGetDate)
	mux.HandleFunc("PUT /api/date", s.handlePutDate)
	mux.HandleFunc("GET /api/export", s.handleExport)
	mux.HandleFunc("POST /api/import", s.handleImport)
	return mux
}

// saveLocked persists the current state. Callers must hold s.mu.
// It is a no-op for in-memory servers.
//
// On failure the in-memory state is resynced from storage before
// returning the error: a version conflict means another instance
// wrote first, and an ambiguous failure (e.g. the commit landed
// but its response was lost) means storage may already hold the
// new state. Either way, storage is the truth and memory must
// match it; callers must not roll fields back themselves.
func (s *Server) saveLocked() error {
	return s.persistLocked(false)
}

// replaceLocked is saveLocked for imports: the replaced state is
// kept as a restore point in the same atomic step.
func (s *Server) replaceLocked() error {
	return s.persistLocked(true)
}

func (s *Server) persistLocked(replace bool) error {
	if s.store == nil {
		return nil
	}
	write := s.store.save
	if replace {
		write = s.store.replace
	}
	version, err := write(s.currentState(), s.storeVersion)
	if err == nil {
		s.storeVersion = version
		return nil
	}
	if st, version, lerr := s.store.load(); lerr == nil {
		s.quests, s.fameTotal = st.Quests, st.FameTotal
		s.currentDate, s.generation = st.CurrentDate, st.Generation
		s.storeVersion = version
	} else {
		log.Printf("保存失敗後の再同期にも失敗しました: %v", lerr)
	}
	return err
}

// writeSaveError answers a failed persistLocked: 409 when another
// instance wrote first (the client should reload), else 500.
func writeSaveError(w http.ResponseWriter, err error) {
	if errors.Is(err, errVersionConflict) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	log.Printf("データの保存に失敗しました: %v", err)
	writeError(w, http.StatusInternalServerError, "データの保存に失敗しました")
}

// setGenerationHeader reports the current generation. Callers must
// hold s.mu (read or write).
func (s *Server) setGenerationHeader(w http.ResponseWriter) {
	w.Header().Set(headerStateGeneration, strconv.FormatInt(s.generation, 10))
}

// generationMatches reports whether the request's generation header
// (when sent) matches the current generation. Callers must hold s.mu.
func (s *Server) generationMatches(r *http.Request) bool {
	got := r.Header.Get(headerStateGeneration)
	if got == "" {
		return true
	}
	n, err := strconv.ParseInt(got, 10, 64)
	return err == nil && n == s.generation
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListQuests(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	quests := cloneQuests(s.quests)
	s.setGenerationHeader(w)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, quests)
}

// updateQuestRequest is the body of PATCH /api/quests/{id}.
// All fields are optional, but at least one must be present:
// status changes the quest status, collected sets the delivered
// count of a delivery quest (clamped to [0, required]), and
// collectedDelta moves the delivered count relative to the current
// server-side value. collected and collectedDelta are exclusive.
type updateQuestRequest struct {
	Status         *domain.Status `json:"status"`
	Collected      *int           `json:"collected"`
	CollectedDelta *int           `json:"collectedDelta"`
}

func (s *Server) authorized(r *http.Request) bool {
	if s.apiToken == "" {
		return true
	}
	got := r.Header.Get("X-API-Token")
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.apiToken)) == 1
}

// readBodyLimited reads the whole body, rejecting anything over
// limit bytes. Reading first (one byte past the limit, so an
// over-limit body is detected) instead of decoding straight from
// the stream matters: Decode stops after the first JSON value, so
// trailing bytes past the limit would otherwise slip through.
// decodeStrictJSON decodes one JSON value from body into v,
// rejecting unknown fields and any trailing data after the value.
func decodeStrictJSON(body []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSONの後に余分なデータがあります")
	}
	return nil
}

func readBodyLimited(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, bool) {
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return nil, false
	}
	if int64(len(body)) > limit {
		writeError(w, http.StatusBadRequest, "リクエストボディが大きすぎます")
		return nil, false
	}
	return body, true
}

func (s *Server) handleUpdateQuest(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "認証が必要です")
		return
	}

	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req updateQuestRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if req.Status == nil && req.Collected == nil && req.CollectedDelta == nil {
		writeError(w, http.StatusBadRequest, "変更内容がありません")
		return
	}
	if req.Collected != nil && req.CollectedDelta != nil {
		writeError(w, http.StatusBadRequest, "collected と collectedDelta は同時に指定できません")
		return
	}
	if req.Status != nil && !req.Status.Valid() {
		writeError(w, http.StatusBadRequest, "status が不正です")
		return
	}

	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.generationMatches(r) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	for i := range s.quests {
		if s.quests[i].ID != id {
			continue
		}
		if (req.Collected != nil || req.CollectedDelta != nil) && s.quests[i].Delivery == nil {
			writeError(w, http.StatusBadRequest, "納品クエストではありません")
			return
		}
		if req.Collected != nil {
			s.quests[i].Delivery.SetCollected(*req.Collected)
		} else if req.CollectedDelta != nil {
			s.quests[i].Delivery.AddCollected(*req.CollectedDelta)
		}
		if req.Status != nil {
			s.quests[i].Status = *req.Status
		}
		if err := s.saveLocked(); err != nil {
			writeSaveError(w, err)
			return
		}
		s.setGenerationHeader(w)
		writeJSON(w, http.StatusOK, s.quests[i])
		return
	}
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}

type fameResponse struct {
	Total int `json:"total"`
}

func (s *Server) handleGetFame(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	total := s.fameTotal
	s.setGenerationHeader(w)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, fameResponse{Total: total})
}

func (s *Server) handlePutFame(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "認証が必要です")
		return
	}
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	// Pointer field so a missing or null total is rejected instead
	// of silently saving 0.
	var req struct {
		Total *int `json:"total"`
	}
	if err := decodeStrictJSON(body, &req); err != nil || req.Total == nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	total := *req.Total
	if total < 0 {
		total = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.generationMatches(r) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	s.fameTotal = total
	if err := s.saveLocked(); err != nil {
		writeSaveError(w, err)
		return
	}
	s.setGenerationHeader(w)
	writeJSON(w, http.StatusOK, fameResponse{Total: s.fameTotal})
}

type dateResponse struct {
	Date string `json:"date"`
}

func (s *Server) handleGetDate(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	date := s.currentDate
	s.setGenerationHeader(w)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, dateResponse{Date: date})
}

// handlePutDate sets the current in-game date that deadline alerts
// are measured against. An empty date clears it (alerts off).
func (s *Server) handlePutDate(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "認証が必要です")
		return
	}
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	// Pointer field so a missing or null date is rejected instead
	// of silently clearing the current date.
	var req struct {
		Date *string `json:"date"`
	}
	if err := decodeStrictJSON(body, &req); err != nil || req.Date == nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	date := ""
	if *req.Date != "" {
		d, valid := domain.ParseGameDate(*req.Date)
		if !valid {
			writeError(w, http.StatusBadRequest, "日付が不正です（例: 7/29）")
			return
		}
		date = d.String()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.generationMatches(r) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	s.currentDate = date
	if err := s.saveLocked(); err != nil {
		writeSaveError(w, err)
		return
	}
	s.setGenerationHeader(w)
	writeJSON(w, http.StatusOK, dateResponse{Date: s.currentDate})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	st := state{
		Version:     stateVersion,
		FameTotal:   s.fameTotal,
		CurrentDate: s.currentDate,
		Generation:  s.generation,
		Quests:      cloneQuests(s.quests),
	}
	s.setGenerationHeader(w)
	s.mu.RUnlock()

	// Compact JSON, so an exported file always fits the import
	// size limit that the same state was accepted under.
	data, err := json.Marshal(st)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "エクスポートに失敗しました")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="fame-quest-tracker.json"`)
	_, _ = w.Write(append(data, '\n'))
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "認証が必要です")
		return
	}
	body, ok := readBodyLimited(w, r, maxImportBodyBytes)
	if !ok {
		return
	}
	st, err := decodeState(body, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "インポートデータが不正です: "+err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.generationMatches(r) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	s.quests, s.fameTotal = st.Quests, st.FameTotal
	// A version 1 import carries no currentDate; keep the current
	// one rather than clearing the alert baseline.
	if st.currentDateSet {
		s.currentDate = st.CurrentDate
	}
	s.generation++
	// replaceLocked keeps the replaced state as a restore point
	// in the same atomic step (the .bak file, or the history
	// table), so a failed import consumes nothing.
	if err := s.replaceLocked(); err != nil {
		writeSaveError(w, err)
		return
	}
	s.setGenerationHeader(w)
	writeJSON(w, http.StatusOK, state{
		Version:     stateVersion,
		FameTotal:   s.fameTotal,
		CurrentDate: s.currentDate,
		Generation:  s.generation,
		Quests:      cloneQuests(s.quests),
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
