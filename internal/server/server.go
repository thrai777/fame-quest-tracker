// Package server exposes the tracker as a JSON HTTP API.
package server

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"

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
	fameSeq int64
	// persistedFameSeq is state.FameSeq as loaded from storage.
	// This version preserves it when writing but never starts
	// writing it into a document that did not carry it, keeping
	// rollback to a pre-field version possible (see persist.go).
	persistedFameSeq int64
	currentDate      string // in-game date "month/day", empty when unset
	generation       int64
	store            storage // nil means in-memory only
	storeVersion     int64   // version of the state as loaded from store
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
		quests:           st.Quests,
		creationRecords:  st.CreationRecords,
		fameTotal:        st.FameTotal,
		fameSeq:          max(st.FameSeq, version),
		persistedFameSeq: st.FameSeq,
		currentDate:      st.CurrentDate,
		generation:       st.Generation,
		store:            store,
		storeVersion:     version,
	}, nil
}

// currentState snapshots the in-memory state. Callers must hold s.mu.
func (s *Server) currentState() state {
	return state{
		Version:         stateVersion,
		FameTotal:       s.fameTotal,
		FameSeq:         s.persistedFameSeq,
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

// saveLocked persists the current state. Callers must hold s.mu.
// It is a no-op for in-memory servers.
//
// On failure the in-memory state is resynced from storage before
// returning the error: a version conflict means another instance
// wrote first, and an ambiguous failure (e.g. the commit landed
// but its response was lost) means storage may already hold the
// new state. Either way, storage is the truth and memory must
// match it; callers must not roll fields back themselves.
//
// If the resync load fails too, memory may diverge from storage
// in either direction, so needsResync is set and every later
// request first retries the reload (ensureSyncedLocked) instead
// of serving or building on the possibly-phantom state. Without
// this, a change reported as failed would silently persist with
// the next successful save after storage recovers.
func (s *Server) saveLocked() error {
	if s.store == nil {
		return nil
	}
	version, err := s.store.save(s.currentState(), s.storeVersion)
	if err == nil {
		s.storeVersion = version
		// Keep the snapshot order at or above the storage
		// version after every save, not just at load: another
		// instance may have loaded (and published) a seq based
		// on a version this instance reached through non-fame
		// saves, and a later fame write here must not publish
		// below it.
		s.fameSeq = max(s.fameSeq, version)
		if s.persistedFameSeq != 0 {
			// The document already carries the field, so
			// keeping it current adds no new incompatibility
			// and keeps the anchor at the last published seq.
			s.persistedFameSeq = s.fameSeq
		}
		return nil
	}
	if st, version, lerr := s.store.load(); lerr == nil {
		s.adoptLoadedLocked(st, version)
	} else {
		s.needsResync = true
		log.Printf("保存失敗後の再同期にも失敗しました: %v", lerr)
	}
	return err
}

// adoptLoadedLocked replaces the in-memory state with the state
// just loaded from storage. Callers must hold s.mu.
func (s *Server) adoptLoadedLocked(st state, version int64) {
	s.quests, s.fameTotal = st.Quests, st.FameTotal
	// Reset the snapshot order to the persisted anchor instead
	// of keeping the in-memory value: an increment from a save
	// that just failed was never published (the response was an
	// error), and keeping it would publish an unpersisted seq
	// via a later GET, which a restart would then undercut.
	// Seqs published earlier are covered by the anchor: each
	// was at most the storage version (or persisted fameSeq)
	// of the save that backed it, and both only move forward.
	s.fameSeq = max(st.FameSeq, version)
	s.persistedFameSeq = st.FameSeq
	s.creationRecords = st.CreationRecords
	s.currentDate, s.generation = st.CurrentDate, st.Generation
	s.storeVersion = version
	s.needsResync = false
}

// ensureSyncedLocked reloads from storage when a previous save
// left memory possibly diverged (needsResync). Callers must hold
// s.mu and must not serve or mutate state when it returns an
// error; the flag stays set so the next request retries.
func (s *Server) ensureSyncedLocked() error {
	if !s.needsResync || s.store == nil {
		return nil
	}
	st, version, err := s.store.load()
	if err != nil {
		return err
	}
	s.adoptLoadedLocked(st, version)
	return nil
}

// lockForMutation locks s.mu for a mutating handler, resyncing
// first when needed. It returns false (with a 500 already
// written) when storage is still unreachable: applying the change
// on top of possibly-phantom state could persist a change that
// was earlier reported as failed.
func (s *Server) lockForMutation(w http.ResponseWriter) bool {
	s.mu.Lock()
	if err := s.ensureSyncedLocked(); err != nil {
		s.mu.Unlock()
		log.Printf("ストレージとの再同期に失敗しました: %v", err)
		writeError(w, http.StatusInternalServerError,
			"ストレージと同期できませんでした。しばらくしてから再試行してください")
		return false
	}
	return true
}

// lockForRead locks s.mu for a read handler and returns the
// unlock function. Normally a read lock; when a resync is pending
// it takes the write lock and reloads first, so a change that was
// reported as failed is never served as if it had succeeded. It
// returns ok=false (with a 500 already written) when storage is
// still unreachable.
func (s *Server) lockForRead(w http.ResponseWriter) (unlock func(), ok bool) {
	s.mu.RLock()
	if !s.needsResync {
		return s.mu.RUnlock, true
	}
	s.mu.RUnlock()
	if !s.lockForMutation(w) {
		return nil, false
	}
	return s.mu.Unlock, true
}

// generationHeader carries the state generation (see state in
// persist.go): responses report the current value, and clients
// echo it back on mutations. The generation only changes when
// the whole state is replaced outside this version's API — an
// import by an older version still serving during a rollout, or
// a manual restore — so a mutation carrying an older generation
// comes from a screen loaded before the replacement and must not
// be applied to the replaced state by quest id alone.
const generationHeader = "X-State-Generation"

// setGenerationHeader reports the current generation. Callers
// must hold s.mu (read or write).
func (s *Server) setGenerationHeader(w http.ResponseWriter) {
	w.Header().Set(generationHeader, strconv.FormatInt(s.generation, 10))
}

// checkGenerationLocked rejects a mutation whose generation
// header does not match the current generation: 400 for a
// malformed header, 409 for a stale one (the client reloads).
// A missing header is accepted so plain curl calls keep working;
// the web UI (including the pre-import-removal version, which
// already sent this header) always sends it. Callers must hold
// s.mu for writing, after any pending resync, so the comparison
// is against the generation actually in memory.
func (s *Server) checkGenerationLocked(w http.ResponseWriter, r *http.Request) bool {
	header := r.Header.Get(generationHeader)
	if header == "" {
		return true
	}
	gen, err := strconv.ParseInt(header, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, generationHeader+" が不正です")
		return false
	}
	if gen != s.generation {
		s.setGenerationHeader(w)
		writeError(w, http.StatusConflict, "データが置き換えられています。再読み込みしてください")
		return false
	}
	return true
}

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

// writeSaveError answers a failed saveLocked: 409 when another
// instance wrote first (the client should reload), else 500.
func writeSaveError(w http.ResponseWriter, err error) {
	if errors.Is(err, errVersionConflict) {
		writeError(w, http.StatusConflict, "データが更新されています。再読み込みしてください")
		return
	}
	log.Printf("データの保存に失敗しました: %v", err)
	writeError(w, http.StatusInternalServerError, "データの保存に失敗しました")
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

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

// optional distinguishes a field that is absent from one that is
// present with a zero value or an explicit null. PATCH needs all
// three: absent means "leave unchanged", a present zero value
// (points 0, route "") is a real edit, and null is rejected for
// every field except delivery, where it removes the delivery.
type optional[T any] struct {
	set   bool
	null  bool
	value T
}

func (o *optional[T]) UnmarshalJSON(data []byte) error {
	// Reset first: a duplicated field in the body decodes into
	// the same optional twice, and the last occurrence must win
	// outright (e.g. {"delivery":null,"delivery":{...}} is an
	// edit, not a removal left over from the first occurrence).
	o.set = true
	o.null = false
	var zero T
	o.value = zero
	if string(data) == "null" {
		o.null = true
		return nil
	}
	return json.Unmarshal(data, &o.value)
}

// deliveryEdit is the delivery object of an edit (PUT) body. Pointer
// fields distinguish missing/null from a present value, as in
// createQuestRequest. collected is not accepted: the count is
// preserved (clamped to the new required) when a delivery is
// edited, and moved through the count endpoints instead.
type deliveryEdit struct {
	Item     *string `json:"item"`
	Required *int    `json:"required"`
}

// UnmarshalJSON decodes strictly so unknown fields (collected
// included) are rejected, matching the top-level strict decode.
func (d *deliveryEdit) UnmarshalJSON(data []byte) error {
	type plain deliveryEdit
	var p plain
	if err := decodeStrictJSON(data, &p); err != nil {
		return err
	}
	*d = deliveryEdit(p)
	return nil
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

// editQuestRequest is the body of PUT /api/quests/{id}: the
// quest's content fields, all optional, at least one present.
// Only the fields present are rewritten; deadline "" clears the
// deadline and delivery null removes the delivery. Editing a
// delivery keeps the collected count, clamped to the new
// required. Status and the collected count are not editable
// here (PATCH / collected-delta own those).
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
		delta := fameContribution(quest) - fameContribution(before)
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
		writeJSON(w, http.StatusOK, cloneQuests(s.quests[i : i+1])[0])
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}

// updateQuestRequest is the body of PATCH /api/quests/{id}:
// status and collected count only, the contract older versions
// already implement, so a mixed-version rollout cannot apply
// half of a newer request. Content editing is PUT (above) and
// item-bound count moves are POST .../collected-delta (below).
// collected sets the count (clamped to [0, required]) and
// collectedDelta moves it relative to the current server-side
// value; the two are exclusive.
type updateQuestRequest struct {
	Status         optional[domain.Status] `json:"status"`
	Collected      optional[int]           `json:"collected"`
	CollectedDelta optional[int]           `json:"collectedDelta"`
}

func (req *updateQuestRequest) anySet() bool {
	return req.Status.set || req.Collected.set || req.CollectedDelta.set
}

func (s *Server) handleUpdateQuest(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req updateQuestRequest
	if err := decodeStrictJSON(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストボディが不正です")
		return
	}
	if !req.anySet() {
		writeError(w, http.StatusBadRequest, "変更内容がありません")
		return
	}
	if req.Status.null || req.Collected.null || req.CollectedDelta.null {
		writeError(w, http.StatusBadRequest, "null は指定できません")
		return
	}
	if req.Collected.set && req.CollectedDelta.set {
		writeError(w, http.StatusBadRequest, "collected と collectedDelta は同時に指定できません")
		return
	}
	if req.Status.set && !req.Status.value.Valid() {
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
		if req.Collected.set || req.CollectedDelta.set {
			if quest.Delivery == nil {
				writeError(w, http.StatusBadRequest, "納品クエストではありません")
				return
			}
			if req.Collected.set {
				quest.Delivery.SetCollected(req.Collected.value)
			} else {
				quest.Delivery.AddCollected(req.CollectedDelta.value)
			}
		}
		if req.Status.set {
			quest.Status = req.Status.value
		}
		// Completing adds the quest's points to the fame total;
		// leaving the completed state subtracts them. The
		// transition is read from the server-side state under
		// the lock, so a retry or double submit of the same
		// completion sees completed -> completed and adds 0.
		delta := fameContribution(quest) - fameContribution(before)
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
		writeJSON(w, http.StatusOK, cloneQuests(s.quests[i : i+1])[0])
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
}

// collectedDeltaRequest is the body of
// POST /api/quests/{id}/collected-delta. Item binds the move to
// the delivery the caller was looking at: if another tab edited
// the delivery item in the meantime, the move is a 409 instead
// of silently applying to the new item.
type collectedDeltaRequest struct {
	Delta *int    `json:"delta"`
	Item  *string `json:"item"`
}

func (s *Server) handleCollectedDelta(w http.ResponseWriter, r *http.Request) {
	body, ok := readBodyLimited(w, r, maxPatchBodyBytes)
	if !ok {
		return
	}
	var req collectedDeltaRequest
	if err := decodeStrictJSON(body, &req); err != nil ||
		req.Delta == nil || req.Item == nil || *req.Item == "" {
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
		if quest.Delivery.Item != *req.Item {
			s.setGenerationHeader(w)
			writeError(w, http.StatusConflict,
				"納品物が別の画面で変更されています。再読み込みしてください")
			return
		}
		d := *quest.Delivery
		quest.Delivery = &d
		quest.Delivery.AddCollected(*req.Delta)
		s.quests[i] = quest
		if err := s.saveLocked(); err != nil {
			s.setGenerationHeader(w)
			writeSaveError(w, err)
			return
		}
		s.setGenerationHeader(w)
		writeJSON(w, http.StatusOK, cloneQuests(s.quests[i : i+1])[0])
		return
	}
	s.setGenerationHeader(w)
	writeError(w, http.StatusNotFound, "クエストが見つかりません")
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

type fameResponse struct {
	Total int `json:"total"`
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
	writeJSON(w, http.StatusOK, fameResponse{Total: total})
}

func (s *Server) handlePutFame(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, fameResponse{Total: s.fameTotal})
}

type dateResponse struct {
	Date string `json:"date"`
}

func (s *Server) handleGetDate(w http.ResponseWriter, r *http.Request) {
	unlock, ok := s.lockForRead(w)
	if !ok {
		return
	}
	date := s.currentDate
	s.setGenerationHeader(w)
	unlock()
	writeJSON(w, http.StatusOK, dateResponse{Date: date})
}

// handlePutDate sets the current in-game date that deadline alerts
// are measured against. An empty date clears it (alerts off).
func (s *Server) handlePutDate(w http.ResponseWriter, r *http.Request) {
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
	writeJSON(w, http.StatusOK, dateResponse{Date: s.currentDate})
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
