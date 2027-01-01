package server

import (
	"log"
	"net/http"
	"strconv"
)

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
