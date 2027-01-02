package server

import (
	"net/http"

	"github.com/thrai777/fame-quest-tracker/internal/api"
	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

func (s *Server) handleGetDate(w http.ResponseWriter, r *http.Request) {
	unlock, ok := s.lockForRead(w)
	if !ok {
		return
	}
	date := s.currentDate
	s.setGenerationHeader(w)
	unlock()
	writeJSON(w, http.StatusOK, api.GameDate{Date: date})
}

// handlePutDate sets the current in-game date that deadline alerts
// are measured against. An empty date clears it (alerts off).
func (s *Server) handlePutDate(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	// hasRequiredFields so a missing or null date is rejected
	// instead of silently clearing the current date through the
	// generated plain string.
	var req api.GameDate
	if err := decodeStrictJSON(body, &req); err != nil ||
		!hasRequiredFields(body, "date") {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	date := ""
	if req.Date != "" {
		d, valid := domain.ParseGameDate(req.Date)
		if !valid {
			writeError(w, http.StatusBadRequest, "日付が不正です（例: 7/29）")
			return
		}
		date = d.String()
	}

	if !s.lockForMutation(w) {
		return
	}
	defer s.mu.Unlock()
	if !s.checkGenerationLocked(w, r) {
		return
	}
	s.currentDate = date
	if err := s.saveLocked(); err != nil {
		s.setGenerationHeader(w)
		writeSaveError(w, err)
		return
	}
	s.setGenerationHeader(w)
	writeJSON(w, http.StatusOK, api.GameDate{Date: s.currentDate})
}
