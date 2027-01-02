package server

import (
	"net/http"
	"strconv"

	"github.com/thrai777/fame-quest-tracker/internal/api"
	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// fameTotalHeader and fameDeltaHeader report the fame total
// after a quest mutation and the change that mutation applied
// to it (see applyFameDeltaLocked). fameSeqHeader carries the
// snapshot order (see Server.fameSeq). Headers rather than a
// body field keep the quest response shape unchanged, so an
// older UI still serving during a rollout keeps working (it
// simply does not see the new total until it reloads).
const (
	fameTotalHeader = "X-Fame-Total"
	fameDeltaHeader = "X-Fame-Delta"
	fameSeqHeader   = "X-Fame-Seq"
)

// maxFameTotal bounds the fame total and a single quest's
// points. The game's fame cap is 10800, so this is far above
// any real value; the bound keeps automatic addition from
// overflowing int and keeps every total exactly representable
// as a JavaScript number in the web UI.
const (
	maxFameTotal   = 1_000_000_000
	maxQuestPoints = maxFameTotal
)

// fameContribution is what a quest currently contributes to the
// fame total: its points while completed, nothing otherwise.
// Every fame adjustment is the difference of contributions
// before and after a mutation, which makes the rules uniform:
// completing adds the points, un-completing (to any other
// status, failed included) subtracts them, editing a completed
// quest's points applies only the difference, and deleting a
// completed quest subtracts them. Repeating a mutation that
// already landed (retry, double submit) is a zero difference,
// so it can never add twice.
func fameContribution(q domain.Quest) int {
	if q.Status == domain.StatusCompleted {
		return q.Points
	}
	return 0
}

// questFameDelta is the pure fame transition for replacing a
// quest with its mutated form: the change in what the quest
// contributes to the total. Handlers compute it before mutating
// shared state, check it against the limit, then apply it with
// applyFameDeltaLocked in the same save as the quest change.
func questFameDelta(before, after domain.Quest) int {
	return fameContribution(after) - fameContribution(before)
}

// fameDeltaWithinLimitLocked reports whether applying delta
// stays within maxFameTotal. Callers check it before mutating
// the quest, so a rejected completion or points edit changes
// neither the quest nor the total. Callers must hold s.mu.
func (s *Server) fameDeltaWithinLimitLocked(delta int) bool {
	return delta <= 0 || s.fameTotal <= maxFameTotal-delta
}

// applyFameDeltaLocked moves the fame total by delta, clamped
// at 0 like a manual PUT /api/fame (the total can be below a
// completed quest's points after a manual overwrite, and a
// negative total is meaningless). It returns the change
// actually applied, which is what the response reports.
// Callers must have checked fameDeltaWithinLimitLocked, hold
// s.mu, and save afterwards: the quest change and the fame
// change persist in the same state write, so a failed save
// resyncs both together.
func (s *Server) applyFameDeltaLocked(delta int) int {
	before := s.fameTotal
	s.fameTotal += delta
	if s.fameTotal < 0 {
		s.fameTotal = 0
	}
	if s.fameTotal != before {
		s.fameSeq++
	}
	return s.fameTotal - before
}

// setFameHeaders reports the post-mutation fame total, the
// applied change, and the snapshot order. Callers must hold s.mu.
func (s *Server) setFameHeaders(w http.ResponseWriter, appliedDelta int) {
	w.Header().Set(fameTotalHeader, strconv.Itoa(s.fameTotal))
	w.Header().Set(fameDeltaHeader, strconv.Itoa(appliedDelta))
	w.Header().Set(fameSeqHeader, strconv.FormatInt(s.fameSeq, 10))
}

func (s *Server) handleGetFame(w http.ResponseWriter, r *http.Request) {
	unlock, ok := s.lockForRead(w)
	if !ok {
		return
	}
	total := s.fameTotal
	s.setGenerationHeader(w)
	s.setFameHeaders(w, 0)
	unlock()
	writeJSON(w, http.StatusOK, api.Fame{Total: total})
}

func (s *Server) handlePutFame(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	// hasRequiredFields so a missing or null total is rejected
	// instead of silently saving 0 through the generated plain int.
	var req api.Fame
	if err := decodeStrictJSON(body, &req); err != nil ||
		!hasRequiredFields(body, "total") {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	total := req.Total
	if total > maxFameTotal {
		writeError(w, http.StatusBadRequest, "total が上限を超えています")
		return
	}
	if total < 0 {
		total = 0
	}

	if !s.lockForMutation(w) {
		return
	}
	defer s.mu.Unlock()
	if !s.checkGenerationLocked(w, r) {
		return
	}
	s.fameTotal = total
	// A manual write is a new snapshot even when the value is
	// unchanged: it overwrites any automatic addition that
	// landed after the user typed, so its order must win.
	s.fameSeq++
	if err := s.saveLocked(); err != nil {
		s.setGenerationHeader(w)
		writeSaveError(w, err)
		return
	}
	s.setGenerationHeader(w)
	s.setFameHeaders(w, 0)
	writeJSON(w, http.StatusOK, api.Fame{Total: s.fameTotal})
}
