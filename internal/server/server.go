// Package server exposes the tracker as a JSON HTTP API.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// maxPatchBodyBytes caps PATCH request bodies; a status/count update
// is a tiny JSON document, so anything larger is a client error.
const maxPatchBodyBytes = 4096

// Server serves the API. It currently keeps quests in memory;
// persistence will be added behind this boundary later.
type Server struct {
	mu       sync.RWMutex
	quests   []domain.Quest
	apiToken string
}

// New creates a Server serving the given quests.
func New(quests []domain.Quest) *Server {
	return &Server{quests: quests}
}

// SetAPIToken enables token authentication for mutating requests.
// When a token is set, PATCH requests must carry it in the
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
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleListQuests(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	quests := make([]domain.Quest, len(s.quests))
	for i, q := range s.quests {
		if q.Delivery != nil {
			// Deep-copy the delivery so encoding the response can
			// never race with a concurrent PATCH mutating it.
			d := *q.Delivery
			q.Delivery = &d
		}
		quests[i] = q
	}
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

func (s *Server) handleUpdateQuest(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		writeError(w, http.StatusUnauthorized, "認証が必要です")
		return
	}

	// Read the whole body first (one byte past the limit, so an
	// over-limit body is detected) instead of decoding straight
	// from the stream: Decode stops after the first JSON value,
	// so trailing bytes past the limit would otherwise slip
	// through and still apply the update.
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPatchBodyBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if len(body) > maxPatchBodyBytes {
		writeError(w, http.StatusBadRequest, "リクエストボディが大きすぎます")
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
		if req.Collected != nil || req.CollectedDelta != nil {
			if s.quests[i].Delivery == nil {
				writeError(w, http.StatusBadRequest, "納品クエストではありません")
				return
			}
			if req.Collected != nil {
				s.quests[i].Delivery.SetCollected(*req.Collected)
			} else {
				s.quests[i].Delivery.AddCollected(*req.CollectedDelta)
			}
		}
		if req.Status != nil {
			s.quests[i].Status = *req.Status
		}
		writeJSON(w, http.StatusOK, s.quests[i])
		return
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
