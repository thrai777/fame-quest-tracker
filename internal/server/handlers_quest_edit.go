package server

import (
	"net/http"
	"strings"

	"github.com/thrai777/fame-quest-tracker/internal/api"
	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// editQuestRequest is the body of PUT /api/quests/{id}, kept
// handwritten instead of using the generated api.QuestEdit: the
// three states absent / zero value / null (and the base check
// below) cannot be told apart through the generated type's nil
// pointers. It is the quest's content fields, all optional, at
// least one present. Only the fields present are rewritten;
// deadline "" clears the deadline and delivery null removes the
// delivery. Editing a delivery keeps the collected count,
// clamped to the new required. Status and the collected count
// are not editable here (PATCH / collected-delta own those).
//
// Base optionally carries the values the editor saw for the
// fields being changed. When present, the server checks them
// against the current quest and answers 409 on a mismatch, so
// two tabs editing the same field cannot silently overwrite
// each other (the web UI sends only changed fields, each with
// its base value).
//
// Editing lives on PUT, not PATCH, on purpose: an older version
// still serving during a rollout ignores unknown PATCH fields
// and would answer 200 while applying only part of the request,
// whereas it has no PUT route and fails closed with 405.
type editQuestRequest struct {
	Name     optional[string]       `json:"name"`
	Points   optional[int]          `json:"points"`
	Route    optional[string]       `json:"route"`
	Deadline optional[string]       `json:"deadline"`
	Note     optional[string]       `json:"note"`
	Delivery optional[deliveryEdit] `json:"delivery"`
	Base     *editBase              `json:"base"`
}

// editBase mirrors the edit fields for the conflict check.
// Delivery null means "there was no delivery when editing
// started".
type editBase struct {
	Name     optional[string]       `json:"name"`
	Points   optional[int]          `json:"points"`
	Route    optional[string]       `json:"route"`
	Deadline optional[string]       `json:"deadline"`
	Note     optional[string]       `json:"note"`
	Delivery optional[deliveryEdit] `json:"delivery"`
}

// UnmarshalJSON decodes strictly, like deliveryEdit.
func (b *editBase) UnmarshalJSON(data []byte) error {
	type plain editBase
	var p plain
	if err := decodeStrictJSON(data, &p); err != nil {
		return err
	}
	*b = editBase(p)
	return nil
}

func (req *editQuestRequest) anySet() bool {
	return req.Name.set || req.Points.set || req.Route.set ||
		req.Deadline.set || req.Note.set || req.Delivery.set
}

// baseMatches reports whether every base value present still
// equals the quest's current value. The delivery comparison
// covers item/required only; the collected count may move
// freely while editing.
func (b *editBase) matches(q domain.Quest) bool {
	if b == nil {
		return true
	}
	if b.Name.set && (b.Name.null || b.Name.value != q.Name) {
		return false
	}
	if b.Points.set && (b.Points.null || b.Points.value != q.Points) {
		return false
	}
	if b.Route.set && (b.Route.null || b.Route.value != q.Route) {
		return false
	}
	if b.Deadline.set && (b.Deadline.null || b.Deadline.value != q.Deadline) {
		return false
	}
	if b.Note.set && (b.Note.null || b.Note.value != q.Note) {
		return false
	}
	if b.Delivery.set {
		if b.Delivery.null {
			return q.Delivery == nil
		}
		d := b.Delivery.value
		if q.Delivery == nil || d.Item == nil || d.Required == nil ||
			*d.Item != q.Delivery.Item || *d.Required != q.Delivery.Required {
			return false
		}
	}
	return true
}

func (s *Server) handleEditQuest(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req editQuestRequest
	if err := decodeStrictJSON(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if !req.anySet() {
		writeError(w, http.StatusBadRequest, "変更内容がありません")
		return
	}
	// Explicit null is only meaningful for delivery (removal);
	// anywhere else it is a client bug, not "leave unchanged".
	if req.Name.null || req.Points.null || req.Route.null ||
		req.Deadline.null || req.Note.null {
		writeError(w, http.StatusBadRequest, "null は指定できません")
		return
	}
	if req.Name.set && req.Name.value == "" {
		writeError(w, http.StatusBadRequest, "name が必要です")
		return
	}
	if req.Points.set && (req.Points.value < 0 || req.Points.value > maxQuestPoints) {
		writeError(w, http.StatusBadRequest, "points が不正です")
		return
	}
	deadline := ""
	if req.Deadline.set && req.Deadline.value != "" {
		d, valid := domain.ParseGameDate(req.Deadline.value)
		if !valid {
			writeError(w, http.StatusBadRequest, "deadline が不正です（例: 9/1）")
			return
		}
		deadline = d.String()
	}
	if req.Delivery.set && !req.Delivery.null {
		d := req.Delivery.value
		if d.Item == nil || *d.Item == "" ||
			d.Required == nil || *d.Required < 1 {
			writeError(w, http.StatusBadRequest, "delivery が不正です")
			return
		}
	}
	// Postgres jsonb cannot store NUL characters; reject them
	// here (400) instead of failing the save (500).
	for _, field := range []optional[string]{req.Name, req.Route, req.Note} {
		if field.set && strings.ContainsRune(field.value, '\x00') {
			writeError(w, http.StatusBadRequest, "制御文字 (NUL) は使えません")
			return
		}
	}
	if req.Delivery.set && !req.Delivery.null &&
		strings.ContainsRune(*req.Delivery.value.Item, '\x00') {
		writeError(w, http.StatusBadRequest, "制御文字 (NUL) は使えません")
		return
	}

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
		if !req.Base.matches(s.quests[i]) {
			s.setGenerationHeader(w)
			writeError(w, http.StatusConflict,
				"クエストが別の画面で更新されています。再読み込みしてください")
			return
		}
		before := s.quests[i]
		quest := s.quests[i]
		if quest.Delivery != nil {
			d := *quest.Delivery
			quest.Delivery = &d
		}
		if req.Name.set {
			quest.Name = req.Name.value
		}
		if req.Points.set {
			quest.Points = req.Points.value
		}
		if req.Route.set {
			quest.Route = req.Route.value
		}
		if req.Deadline.set {
			quest.Deadline = deadline
		}
		if req.Note.set {
			quest.Note = req.Note.value
		}
		if req.Delivery.set {
			if req.Delivery.null {
				quest.Delivery = nil
			} else {
				// Editing a delivery keeps the collected count,
				// clamped to the new required; adding one to a
				// quest that had none starts at 0.
				collected := 0
				if quest.Delivery != nil {
					collected = quest.Delivery.Collected
				}
				quest.Delivery = &domain.Delivery{
					Item:     *req.Delivery.value.Item,
					Required: *req.Delivery.value.Required,
				}
				quest.Delivery.SetCollected(collected)
			}
		}
		// Editing a completed quest's points moves the fame
		// total by the difference only.
		delta := questFameDelta(before, quest)
		if !s.fameDeltaWithinLimitLocked(delta) {
			writeError(w, http.StatusBadRequest, "名声合計の上限を超えます")
			return
		}
		s.quests[i] = quest
		applied := s.applyFameDeltaLocked(delta)
		if err := s.saveLocked(); err != nil {
			s.setGenerationHeader(w)
			writeSaveError(w, err)
			return
		}
		s.setGenerationHeader(w)
		s.setFameHeaders(w, applied)
		writeJSON(w, http.StatusOK, questToAPI(cloneQuests(s.quests[i : i+1])[0]))
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}

// The body of PATCH /api/quests/{id} is the generated
// api.QuestPatch: status and collected count only, the contract
// older versions already implement, so a mixed-version rollout
// cannot apply half of a newer request. Content editing is PUT
// (above) and item-bound count moves are
// POST .../collected-delta (below). collected sets the count
// (clamped to [0, required]) and collectedDelta moves it
// relative to the current server-side value; the two are
// exclusive. Absent fields are nil pointers; an explicit null
// is rejected via hasNullField because the generated type
// cannot tell it from absent.

func (s *Server) handleUpdateQuest(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req api.QuestPatch
	if err := decodeStrictJSON(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if hasNullField(body, "status", "collected", "collectedDelta") {
		writeError(w, http.StatusBadRequest, "null は指定できません")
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
		before := s.quests[i]
		quest := s.quests[i]
		if quest.Delivery != nil {
			d := *quest.Delivery
			quest.Delivery = &d
		}
		if req.Collected != nil || req.CollectedDelta != nil {
			if quest.Delivery == nil {
				writeError(w, http.StatusBadRequest, "納品クエストではありません")
				return
			}
			if req.Collected != nil {
				quest.Delivery.SetCollected(*req.Collected)
			} else {
				quest.Delivery.AddCollected(*req.CollectedDelta)
			}
		}
		if req.Status != nil {
			quest.Status = domain.Status(*req.Status)
		}
		// Completing adds the quest's points to the fame total;
		// leaving the completed state subtracts them. The
		// transition is read from the server-side state under
		// the lock, so a retry or double submit of the same
		// completion sees completed -> completed and adds 0.
		delta := questFameDelta(before, quest)
		if !s.fameDeltaWithinLimitLocked(delta) {
			writeError(w, http.StatusBadRequest, "名声合計の上限を超えます")
			return
		}
		s.quests[i] = quest
		applied := s.applyFameDeltaLocked(delta)
		if err := s.saveLocked(); err != nil {
			s.setGenerationHeader(w)
			writeSaveError(w, err)
			return
		}
		s.setGenerationHeader(w)
		s.setFameHeaders(w, applied)
		writeJSON(w, http.StatusOK, questToAPI(cloneQuests(s.quests[i : i+1])[0]))
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}

// The body of POST /api/quests/{id}/collected-delta is the
// generated api.CollectedDelta. Item binds the move to the
// delivery the caller was looking at: if another tab edited the
// delivery item in the meantime, the move is a 409 instead of
// silently applying to the new item. Both fields are required;
// hasRequiredFields keeps a missing/null delta from reading as
// a present 0 through the generated plain int.

func (s *Server) handleCollectedDelta(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req api.CollectedDelta
	if err := decodeStrictJSON(body, &req); err != nil ||
		!hasRequiredFields(body, "delta", "item") || req.Item == "" {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}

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
		quest := s.quests[i]
		if quest.Delivery == nil {
			writeError(w, http.StatusBadRequest, "納品クエストではありません")
			return
		}
		if quest.Delivery.Item != req.Item {
			s.setGenerationHeader(w)
			writeError(w, http.StatusConflict,
				"納品物が別の画面で変更されています。再読み込みしてください")
			return
		}
		d := *quest.Delivery
		quest.Delivery = &d
		quest.Delivery.AddCollected(req.Delta)
		s.quests[i] = quest
		if err := s.saveLocked(); err != nil {
			s.setGenerationHeader(w)
			writeSaveError(w, err)
			return
		}
		s.setGenerationHeader(w)
		writeJSON(w, http.StatusOK, questToAPI(cloneQuests(s.quests[i : i+1])[0]))
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}
