// Package server exposes the tracker as a JSON HTTP API.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sync"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// Body size caps. A status/count update is a tiny JSON document;
// an import carries the whole state, so it gets a larger budget.
const (
	maxPatchBodyBytes  = 4096
	maxImportBodyBytes = 1 << 20
)

// Server serves the API. State is kept in memory and, when a data
// file is configured, persisted to it as JSON on every change.
type Server struct {
	mu        sync.RWMutex
	quests    []domain.Quest
	fameTotal int
	dataFile  string // empty means in-memory only
	apiToken  string
}

// New creates an in-memory Server serving the given quests.
func New(quests []domain.Quest) *Server {
	return &Server{quests: quests, fameTotal: domain.SeedFameTotal}
}

// NewWithDataFile creates a Server whose state is loaded from the
// JSON file at path (seeded and created when missing) and saved
// back on every change.
func NewWithDataFile(path string) (*Server, error) {
	st, err := loadState(path)
	if err != nil {
		return nil, err
	}
	return &Server{quests: st.Quests, fameTotal: st.FameTotal, dataFile: path}, nil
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
	mux.HandleFunc("GET /api/export", s.handleExport)
	mux.HandleFunc("POST /api/import", s.handleImport)
	return mux
}

// saveLocked persists the current state. Callers must hold s.mu.
// It is a no-op for in-memory servers.
func (s *Server) saveLocked() error {
	if s.dataFile == "" {
		return nil
	}
	return saveState(s.dataFile, state{FameTotal: s.fameTotal, Quests: s.quests})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListQuests(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	quests := cloneQuests(s.quests)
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
	for i := range s.quests {
		if s.quests[i].ID != id {
			continue
		}
		if (req.Collected != nil || req.CollectedDelta != nil) && s.quests[i].Delivery == nil {
			writeError(w, http.StatusBadRequest, "納品クエストではありません")
			return
		}
		before := cloneQuests(s.quests[i : i+1])[0]
		if req.Collected != nil {
			s.quests[i].Delivery.SetCollected(*req.Collected)
		} else if req.CollectedDelta != nil {
			s.quests[i].Delivery.AddCollected(*req.CollectedDelta)
		}
		if req.Status != nil {
			s.quests[i].Status = *req.Status
		}
		if err := s.saveLocked(); err != nil {
			s.quests[i] = before
			log.Printf("データの保存に失敗しました: %v", err)
			writeError(w, http.StatusInternalServerError, "データの保存に失敗しました")
			return
		}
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
	var req fameResponse
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if req.Total < 0 {
		req.Total = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.fameTotal
	s.fameTotal = req.Total
	if err := s.saveLocked(); err != nil {
		s.fameTotal = before
		log.Printf("データの保存に失敗しました: %v", err)
		writeError(w, http.StatusInternalServerError, "データの保存に失敗しました")
		return
	}
	writeJSON(w, http.StatusOK, fameResponse{Total: s.fameTotal})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	st := state{FameTotal: s.fameTotal, Quests: cloneQuests(s.quests)}
	s.mu.RUnlock()

	data, err := json.MarshalIndent(st, "", "  ")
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
	var st state
	if err := json.Unmarshal(body, &st); err != nil {
		writeError(w, http.StatusBadRequest, "インポートデータが不正です")
		return
	}
	if err := st.validate(); err != nil {
		writeError(w, http.StatusBadRequest, "インポートデータが不正です: "+err.Error())
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	beforeQuests, beforeFame := s.quests, s.fameTotal
	s.quests, s.fameTotal = st.Quests, st.FameTotal
	if err := s.saveLocked(); err != nil {
		s.quests, s.fameTotal = beforeQuests, beforeFame
		log.Printf("データの保存に失敗しました: %v", err)
		writeError(w, http.StatusInternalServerError, "データの保存に失敗しました")
		return
	}
	writeJSON(w, http.StatusOK, state{FameTotal: s.fameTotal, Quests: cloneQuests(s.quests)})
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
