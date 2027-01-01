package server

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"strings"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

func (s *Server) handleListQuests(w http.ResponseWriter, r *http.Request) {
	unlock, ok := s.lockForRead(w)
	if !ok {
		return
	}
	quests := cloneQuests(s.quests)
	s.setGenerationHeader(w)
	unlock()
	writeJSON(w, http.StatusOK, quests)
}

// createQuestRequest is the body of POST /api/quests. Pointer
// fields distinguish a missing or null value from a present zero
// value: name is required, the rest default to zero/empty. The id
// and status are assigned by the server (a fresh quest starts as
// not_accepted), and a delivery starts at collected 0, so none of
// them are accepted from the client. IdempotencyKey is optional:
// when present, the quest id is derived from it (see
// idempotentQuestID) so retrying a creation whose result was
// unknown returns the already-created quest instead of adding a
// duplicate under a fresh id.
type createQuestRequest struct {
	Name           *string `json:"name"`
	Points         *int    `json:"points"`
	Route          *string `json:"route"`
	Deadline       *string `json:"deadline"`
	Note           *string `json:"note"`
	IdempotencyKey *string `json:"idempotencyKey"`
	Delivery       *struct {
		Item     *string `json:"item"`
		Required *int    `json:"required"`
	} `json:"delivery"`
}

// maxIdempotencyKeyLength bounds the client-generated key (the
// web UI sends a UUID). The character set matches quest ids.
const maxIdempotencyKeyLength = 128

// idempotentQuestID derives the quest id for an idempotency key:
// "q-" plus the first 16 hex digits of the key's SHA-256. Deriving
// the id (instead of storing key -> id mappings in the state
// document) keeps the persisted format unchanged, so older
// versions sharing the storage during a rollout can still read
// it. A retry finds the quest by this id; a different key
// colliding on 64 bits is practically impossible, and the content
// comparison on the retry path turns even that into a 409 rather
// than a silent wrong result.
func idempotentQuestID(key string) string {
	sum := sha256.Sum256([]byte("fame-quest-tracker:create:" + key))
	return "q-" + hex.EncodeToString(sum[:8])
}

// sameCreateContent reports whether an existing quest matches a
// creation request's content. Status and the collected count are
// ignored: both may legitimately have moved on since the original
// creation whose response was lost.
func sameCreateContent(existing, requested domain.Quest) bool {
	if existing.Name != requested.Name || existing.Points != requested.Points ||
		existing.Route != requested.Route || existing.Deadline != requested.Deadline ||
		existing.Note != requested.Note {
		return false
	}
	if (existing.Delivery == nil) != (requested.Delivery == nil) {
		return false
	}
	if existing.Delivery != nil &&
		(existing.Delivery.Item != requested.Delivery.Item ||
			existing.Delivery.Required != requested.Delivery.Required) {
		return false
	}
	return true
}

// maxCreationRecords bounds the ledger. Retries are expected
// shortly after the original creation, so pruning the oldest
// entries past this many cannot resurrect anything in practice;
// without a bound the state document would grow forever.
const maxCreationRecords = 500

// appendCreationRecordLocked adds a ledger entry, pruning the
// oldest past maxCreationRecords. Callers must hold s.mu.
func (s *Server) appendCreationRecordLocked(record creationRecord) {
	s.creationRecords = append(s.creationRecords, record)
	if len(s.creationRecords) > maxCreationRecords {
		s.creationRecords = s.creationRecords[len(s.creationRecords)-maxCreationRecords:]
	}
}

// newQuestID returns a random quest id ("q-" plus 16 hex digits)
// that satisfies questIDPattern. Callers check it against the
// existing ids; 64 random bits make a collision practically
// impossible, but the check keeps the invariant exact.
func newQuestID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "q-" + hex.EncodeToString(b[:]), nil
}

func (s *Server) handleCreateQuest(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req createQuestRequest
	if err := decodeStrictJSON(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if req.Name == nil || *req.Name == "" {
		writeError(w, http.StatusBadRequest, "name が必要です")
		return
	}
	quest := domain.Quest{
		Name:   *req.Name,
		Status: domain.StatusNotAccepted,
	}
	if req.Points != nil {
		if *req.Points < 0 || *req.Points > maxQuestPoints {
			writeError(w, http.StatusBadRequest, "points が不正です")
			return
		}
		quest.Points = *req.Points
	}
	if req.Route != nil {
		quest.Route = *req.Route
	}
	if req.Note != nil {
		quest.Note = *req.Note
	}
	if req.Deadline != nil && *req.Deadline != "" {
		d, valid := domain.ParseGameDate(*req.Deadline)
		if !valid {
			writeError(w, http.StatusBadRequest, "deadline が不正です（例: 9/1）")
			return
		}
		quest.Deadline = d.String()
	}
	if req.Delivery != nil {
		if req.Delivery.Item == nil || *req.Delivery.Item == "" ||
			req.Delivery.Required == nil || *req.Delivery.Required < 1 {
			writeError(w, http.StatusBadRequest, "delivery が不正です")
			return
		}
		quest.Delivery = &domain.Delivery{
			Item:     *req.Delivery.Item,
			Required: *req.Delivery.Required,
		}
	}
	// Postgres jsonb cannot store NUL characters; reject them
	// here (400) instead of failing the save (500).
	for _, field := range []string{quest.Name, quest.Route, quest.Note} {
		if strings.ContainsRune(field, '\x00') {
			writeError(w, http.StatusBadRequest, "制御文字 (NUL) は使えません")
			return
		}
	}
	if quest.Delivery != nil && strings.ContainsRune(quest.Delivery.Item, '\x00') {
		writeError(w, http.StatusBadRequest, "制御文字 (NUL) は使えません")
		return
	}
	if req.IdempotencyKey != nil &&
		(len(*req.IdempotencyKey) > maxIdempotencyKeyLength ||
			!questIDPattern.MatchString(*req.IdempotencyKey)) {
		writeError(w, http.StatusBadRequest, "idempotencyKey が不正です")
		return
	}

	if !s.lockForMutation(w) {
		return
	}
	defer s.mu.Unlock()
	if !s.checkGenerationLocked(w, r) {
		return
	}
	if req.IdempotencyKey != nil {
		quest.ID = idempotentQuestID(*req.IdempotencyKey)
		// Match the retry against the creation ledger, not the
		// current quest: the quest may since have been edited
		// (its current content no longer equals the creation
		// content) or deleted (recreating it would resurrect a
		// quest someone deliberately removed).
		for _, record := range s.creationRecords {
			if record.ID != quest.ID {
				continue
			}
			s.setGenerationHeader(w)
			if !sameCreateContent(record.asQuest(), quest) {
				writeError(w, http.StatusConflict,
					"同じ idempotencyKey で異なる内容が登録されています")
				return
			}
			for _, existing := range s.quests {
				if existing.ID == quest.ID {
					writeJSON(w, http.StatusOK, existing)
					return
				}
			}
			// Created before, deleted since: do not resurrect.
			writeError(w, http.StatusConflict,
				"このクエストは作成後に削除されています。再読み込みしてください")
			return
		}
		for _, existing := range s.quests {
			if existing.ID != quest.ID {
				continue
			}
			// No ledger entry: created by a version before the
			// ledger existed (or a practically impossible id
			// collision). Match against the current quest as
			// before, and backfill the ledger on a match so
			// later edits/deletion are covered.
			s.setGenerationHeader(w)
			if !sameCreateContent(existing, quest) {
				writeError(w, http.StatusConflict,
					"同じ idempotencyKey で異なる内容が登録されています")
				return
			}
			s.appendCreationRecordLocked(recordOf(quest))
			if err := s.saveLocked(); err != nil {
				writeSaveError(w, err)
				return
			}
			writeJSON(w, http.StatusOK, existing)
			return
		}
	} else {
		for {
			id, err := newQuestID()
			if err != nil {
				log.Printf("クエストidの生成に失敗しました: %v", err)
				writeError(w, http.StatusInternalServerError, "クエストの作成に失敗しました")
				return
			}
			taken := false
			for _, q := range s.quests {
				if q.ID == id {
					taken = true
					break
				}
			}
			if !taken {
				quest.ID = id
				break
			}
		}
	}
	s.quests = append(s.quests, quest)
	if req.IdempotencyKey != nil {
		s.appendCreationRecordLocked(recordOf(quest))
	}
	if err := s.saveLocked(); err != nil {
		s.setGenerationHeader(w)
		writeSaveError(w, err)
		return
	}
	s.setGenerationHeader(w)
	writeJSON(w, http.StatusCreated, quest)
}

// handleDeleteQuest removes a quest. Deleting an id that is
// already gone is a 404, not a silent success, so a stale screen
// (or a double delete) surfaces instead of looking applied. The
// generation check runs first, so a delete from a screen loaded
// before a whole-state replacement is a 409 even when the id
// happens to exist in the replaced state. Deleting a completed
// quest subtracts its points from the fame total, consistent
// with un-completing it: the contribution disappears either way.
func (s *Server) handleDeleteQuest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !s.lockForMutation(w) {
		return
	}
	defer s.mu.Unlock()
	if !s.checkGenerationLocked(w, r) {
		return
	}
	for i := range s.quests {
		if s.quests[i].ID != id {
			continue
		}
		deleted := cloneQuests(s.quests[i : i+1])[0]
		s.quests = append(s.quests[:i], s.quests[i+1:]...)
		applied := s.applyFameDeltaLocked(-fameContribution(deleted))
		if err := s.saveLocked(); err != nil {
			s.setGenerationHeader(w)
			writeSaveError(w, err)
			return
		}
		s.setGenerationHeader(w)
		s.setFameHeaders(w, applied)
		writeJSON(w, http.StatusOK, deleted)
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}
