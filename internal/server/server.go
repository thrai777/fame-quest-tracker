// Package server exposes the tracker as a JSON HTTP API.
package server

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// Server serves the API. It currently keeps quests in memory;
// persistence will be added behind this boundary later.
type Server struct {
	mu     sync.RWMutex
	quests []domain.Quest
}

// New creates a Server serving the given quests.
func New(quests []domain.Quest) *Server {
	return &Server{quests: quests}
}

// Handler returns the HTTP routing table for the API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /api/quests", s.handleListQuests)
	mux.HandleFunc("PATCH /api/quests/{id}", s.handleUpdateQuest)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListQuests(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	quests := make([]domain.Quest, len(s.quests))
	copy(quests, s.quests)
	s.mu.RUnlock()
	writeJSON(w, http.StatusOK, quests)
}

// updateQuestRequest is the body of PATCH /api/quests/{id}.
// Only the status can be changed for now.
type updateQuestRequest struct {
	Status domain.Status `json:"status"`
}

func (s *Server) handleUpdateQuest(w http.ResponseWriter, r *http.Request) {
	var req updateQuestRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if !req.Status.Valid() {
		writeError(w, http.StatusBadRequest, "status が不正です")
		return
	}

	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.quests {
		if s.quests[i].ID == id {
			s.quests[i].Status = req.Status
			writeJSON(w, http.StatusOK, s.quests[i])
			return
		}
	}
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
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
