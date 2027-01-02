// Package server exposes the tracker as a JSON HTTP API.
package server

import (
	"encoding/json"
	"net/http"
	"sync"

	"github.com/thrai777/fame-quest-tracker/internal/api"
	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// maxPatchBodyBytes caps mutation request bodies. A quest
// creation or a status/count update is a tiny JSON document.
const maxPatchBodyBytes = 4096

// Server serves the API. State is kept in memory and, when storage
// is configured, persisted through it on every change.
type Server struct {
	mu     sync.RWMutex
	quests []domain.Quest
	// creationRecords is the idempotent-creation ledger (see
	// state.CreationRecords): creation content by derived quest
	// id, surviving edits and deletion of the quest itself.
	creationRecords []creationRecord
	fameTotal       int
	// fameSeq orders fame snapshots for the web UI: it advances
	// on every fame write (automatic delta or manual PUT), so a
	// response that arrives out of order cannot move the display
	// back to an older total. It is anchored to persisted,
	// monotonic values — the storage version and, when present,
	// state.FameSeq — so a restart or another instance never
	// publishes a seq below what an already-open screen has
	// seen. A seq is only published after the save that backs
	// it succeeded; an increment from a failed save is discarded
	// on resync (see adoptLoadedLocked). It is distinct from
	// generation, which only identifies a whole state
	// replacement (restore / old-version import).
	fameSeq      int64
	currentDate  string // in-game date "month/day", empty when unset
	generation   int64
	store        storage // nil means in-memory only
	storeVersion int64   // version of the state as loaded from store
	// needsResync is set when a save failed and reloading from
	// storage failed too: memory may hold a change that was
	// reported as failed (or miss one whose commit actually
	// landed), so nothing is served or mutated until a reload
	// succeeds. See ensureSyncedLocked.
	needsResync bool
	auth        *GoogleAuth // nil means no authentication (local dev)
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
		quests:          st.Quests,
		creationRecords: st.CreationRecords,
		fameTotal:       st.FameTotal,
		fameSeq:         max(st.FameSeq, version),
		currentDate:     st.CurrentDate,
		generation:      st.Generation,
		store:           store,
		storeVersion:    version,
	}, nil
}

// currentState snapshots the in-memory state. Callers must hold s.mu.
func (s *Server) currentState() state {
	return state{
		Version:         stateVersion,
		FameTotal:       s.fameTotal,
		FameSeq:         s.fameSeq,
		CurrentDate:     s.currentDate,
		Generation:      s.generation,
		Quests:          s.quests,
		CreationRecords: s.creationRecords,
	}
}

// SetGoogleAuth enables Google login for the whole app (pages
// and API; /health stays open). Without it the app is open,
// which is the default for local development.
func (s *Server) SetGoogleAuth(auth *GoogleAuth) {
	s.auth = auth
}

// Handler returns the HTTP routing table for the API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("GET /api/quests", s.handleListQuests)
	mux.HandleFunc("POST /api/quests", s.handleCreateQuest)
	mux.HandleFunc("PUT /api/quests/{id}", s.handleEditQuest)
	mux.HandleFunc("PATCH /api/quests/{id}", s.handleUpdateQuest)
	mux.HandleFunc("POST /api/quests/{id}/collected-delta", s.handleCollectedDelta)
	mux.HandleFunc("DELETE /api/quests/{id}", s.handleDeleteQuest)
	mux.HandleFunc("GET /api/fame", s.handleGetFame)
	mux.HandleFunc("PUT /api/fame", s.handlePutFame)
	mux.HandleFunc("GET /api/date", s.handleGetDate)
	mux.HandleFunc("PUT /api/date", s.handlePutDate)
	mux.HandleFunc("GET /api/export", s.handleExport)
	if s.auth != nil {
		mux.HandleFunc("GET /auth/login", s.auth.handleLogin)
		mux.HandleFunc("GET /auth/callback", s.auth.handleCallback)
		mux.HandleFunc("POST /auth/logout", s.auth.handleLogout)
		// Without this, GET falls through to the SPA fallback.
		mux.HandleFunc("GET /auth/logout", func(w http.ResponseWriter, _ *http.Request) {
			writeError(w, http.StatusMethodNotAllowed, "POSTでログアウトしてください")
		})
	}
	mux.Handle("GET /", staticHandler())
	if s.auth != nil {
		return s.auth.middleware(mux)
	}
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	// The health schema is inline in api/openapi.yaml, so models
	// generation yields only the status enum type, no body struct.
	writeJSON(w, http.StatusOK, struct {
		Status api.GetHealth200JSONResponseBodyStatus `json:"status"`
	}{Status: api.Ok})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	unlock, ok := s.lockForRead(w)
	if !ok {
		return
	}
	st := s.currentState()
	st.Quests = cloneQuests(s.quests)
	s.setGenerationHeader(w)
	unlock()

	// Compact JSON keeps the backup file small.
	data, err := json.Marshal(st)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "エクスポートに失敗しました")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="fame-quest-tracker.json"`)
	_, _ = w.Write(append(data, '\n'))
}
