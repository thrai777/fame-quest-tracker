package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// stateVersion is the current export/data-file format version.
// Version 2 added currentDate; version 1 documents (without it)
// are still accepted on load.
const stateVersion = 2

// state is the whole persisted document: the data file on disk,
// the database row, and the export payload share this exact shape.
// CurrentDate is the in-game date ("month/day", empty when unset)
// that deadline alerts are measured against. Generation identifies
// one incarnation of the whole state: this version never changes
// it, but an older version's import (still possible while it
// serves during a rollout) or a manual restore replaces the state
// with a different generation, and mutations from screens loaded
// before the replacement are then rejected by generation check
// (see checkGenerationLocked) instead of being applied by quest
// id alone.
type state struct {
	Version     int            `json:"version"`
	FameTotal   int            `json:"fameTotal"`
	CurrentDate string         `json:"currentDate"`
	Generation  int64          `json:"generation"`
	Quests      []domain.Quest `json:"quests"`
	// CreationRecords is the idempotent-creation ledger: the
	// content each idempotency-key creation was made with, kept
	// separately from the (editable, deletable) quest itself so a
	// retry after an edit still matches, and a retry after a
	// delete does not resurrect the quest. Omitted when empty.
	// Note: versions before the ledger existed reject documents
	// that carry it (unknown field), so rolling back to such a
	// version after an idempotent creation has been recorded
	// requires restoring a pre-ledger state first.
	CreationRecords []creationRecord `json:"creationRecords,omitempty"`
	// FameSeq orders fame snapshots for the web UI (see
	// Server.fameSeq). This version only reads and preserves it:
	// it never writes the field into a document that did not
	// already carry it, so rolling back to a version from before
	// the field existed stays possible (such versions reject
	// unknown fields). A later version starts writing it once
	// this compat-read version is the rollback target. Until
	// then the storage version, which is already persisted and
	// monotonic, anchors the order (see newWithStorage).
	FameSeq int64 `json:"fameSeq,omitempty"`
}

// creationRecord is one ledger entry: the quest id derived from
// the idempotency key and the creation content to match retries
// against. Status and collected count are not part of the
// creation content (see sameCreateContent).
type creationRecord struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Points   int             `json:"points"`
	Route    string          `json:"route,omitempty"`
	Deadline string          `json:"deadline,omitempty"`
	Note     string          `json:"note,omitempty"`
	Delivery *recordDelivery `json:"delivery,omitempty"`
}

type recordDelivery struct {
	Item     string `json:"item"`
	Required int    `json:"required"`
}

// asQuest rebuilds the creation-content quest for comparison.
func (r creationRecord) asQuest() domain.Quest {
	q := domain.Quest{
		ID: r.ID, Name: r.Name, Points: r.Points, Route: r.Route,
		Deadline: r.Deadline, Note: r.Note,
	}
	if r.Delivery != nil {
		q.Delivery = &domain.Delivery{
			Item: r.Delivery.Item, Required: r.Delivery.Required,
		}
	}
	return q
}

// recordOf snapshots a quest's creation content for the ledger.
func recordOf(q domain.Quest) creationRecord {
	r := creationRecord{
		ID: q.ID, Name: q.Name, Points: q.Points, Route: q.Route,
		Deadline: q.Deadline, Note: q.Note,
	}
	if q.Delivery != nil {
		r.Delivery = &recordDelivery{
			Item: q.Delivery.Item, Required: q.Delivery.Required,
		}
	}
	return r
}

func seedState() state {
	return state{
		Version:     stateVersion,
		FameTotal:   domain.SeedFameTotal,
		CurrentDate: domain.SeedCurrentDate,
		Quests:      domain.SeedQuests(),
	}
}

// stateWire mirrors state with pointer fields so that a missing or
// null field is distinguishable from a present zero value. Without
// this, a `{}` or unrelated JSON document would decode to an empty
// state and wipe all data on the next save.
type stateWire struct {
	Version    *int            `json:"version"`
	FameTotal  *int            `json:"fameTotal"`
	Generation *int64          `json:"generation"`
	Quests     *[]domain.Quest `json:"quests"`
	// RawMessage (not a pointer) so an explicit null stays visible
	// and is rejected instead of being treated like an absent field
	// (a version 1 document, which simply has no current date).
	CurrentDate json.RawMessage `json:"currentDate"`
	// Optional: documents written before the ledger existed have
	// no creationRecords field.
	CreationRecords []creationRecord `json:"creationRecords"`
	// Optional: documents written before the fame snapshot order
	// was persisted have no fameSeq field.
	FameSeq *int64 `json:"fameSeq"`
}

// decodeState parses and validates a stored state document.
// fameTotal and quests must be present (an explicitly empty quest
// list is fine); unknown fields are rejected. The format version
// must be supported when present; documents written before
// versioning existed (no version field) are still accepted, as is
// a missing currentDate (version 1 documents).
func decodeState(data []byte) (state, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var wire stateWire
	if err := dec.Decode(&wire); err != nil {
		return state{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return state{}, fmt.Errorf("JSONの後に余分なデータがあります")
	}
	if wire.FameTotal == nil {
		return state{}, fmt.Errorf("fameTotal がありません")
	}
	if wire.Quests == nil {
		return state{}, fmt.Errorf("quests がありません")
	}
	version := 0
	if wire.Version != nil {
		version = *wire.Version
	}
	if version < 0 || version > stateVersion {
		return state{}, fmt.Errorf("対応していないフォーマットバージョンです: %d", version)
	}
	st := state{
		Version:         stateVersion,
		FameTotal:       *wire.FameTotal,
		Quests:          *wire.Quests,
		CreationRecords: wire.CreationRecords,
	}
	if wire.CurrentDate != nil {
		// Unmarshaling null into a string is a silent no-op, so
		// reject it explicitly.
		if string(wire.CurrentDate) == "null" {
			return state{}, fmt.Errorf("currentDate が不正です")
		}
		if err := json.Unmarshal(wire.CurrentDate, &st.CurrentDate); err != nil {
			return state{}, fmt.Errorf("currentDate が不正です")
		}
	}
	if wire.Generation != nil {
		st.Generation = *wire.Generation
	}
	if wire.FameSeq != nil {
		st.FameSeq = *wire.FameSeq
	}
	if err := st.validate(); err != nil {
		return state{}, err
	}
	return st, nil
}

// loadState reads the state from path. A missing file is not an
// error: the seed state is written to path and returned. A corrupt
// or invalid file is an error, so existing data is never silently
// overwritten.
func loadState(path string) (state, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		st := seedState()
		if err := saveState(path, st); err != nil {
			return state{}, err
		}
		return st, nil
	}
	if err != nil {
		return state{}, fmt.Errorf("データファイルの読み込みに失敗しました: %w", err)
	}
	st, err := decodeState(data)
	if err != nil {
		return state{}, fmt.Errorf("データファイルが不正です (%s): %w", path, err)
	}
	return st, nil
}

// saveState writes the state to path atomically: a temp file in the
// same directory is renamed over the target, so a crash mid-write
// cannot leave a truncated data file behind.
func saveState(path string, st state) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".quests-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	// Flush to disk before the rename, so a power loss right after
	// a successful response cannot resurrect the previous state.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	// Best effort: make the rename itself durable. Some
	// filesystems do not support directory sync; the data file is
	// already correct, so only log failures.
	if d, err := os.Open(dir); err == nil {
		if err := d.Sync(); err != nil {
			log.Printf("ディレクトリの同期に失敗しました (%s): %v", dir, err)
		}
		_ = d.Close()
	}
	return nil
}

// questIDPattern restricts quest ids to URL-path-safe characters:
// ids are used as a single path segment in /api/quests/{id}.
var questIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// validate checks the invariants the rest of the server relies on
// and normalizes the state in place (nil quests become an empty
// list, collected counts are clamped, negative fame becomes 0).
// Unparseable currentDate/deadline values are kept as-is: a data
// file written before date validation existed may hold free-form
// deadlines ("未定" and the like), and loading must keep them
// (alerts simply skip unparseable deadlines) instead of refusing
// to start.
func (st *state) validate() error {
	if st.FameTotal < 0 {
		st.FameTotal = 0
	}
	if st.FameTotal > maxFameTotal {
		return fmt.Errorf("fameTotal が上限を超えています: %d", st.FameTotal)
	}
	if st.FameSeq < 0 {
		return fmt.Errorf("fameSeq が不正です: %d", st.FameSeq)
	}
	if st.CurrentDate != "" {
		if d, ok := domain.ParseGameDate(st.CurrentDate); ok {
			st.CurrentDate = d.String()
		}
	}
	if st.Quests == nil {
		st.Quests = []domain.Quest{}
	}
	seenRecords := make(map[string]bool, len(st.CreationRecords))
	for _, r := range st.CreationRecords {
		if !questIDPattern.MatchString(r.ID) {
			return fmt.Errorf("作成記録の id が不正です: %q", r.ID)
		}
		if seenRecords[r.ID] {
			return fmt.Errorf("作成記録の id が重複しています: %s", r.ID)
		}
		seenRecords[r.ID] = true
		if r.Name == "" || r.Points < 0 || r.Points > maxQuestPoints {
			return fmt.Errorf("作成記録が不正です: %s", r.ID)
		}
		if r.Delivery != nil && (r.Delivery.Item == "" || r.Delivery.Required <= 0) {
			return fmt.Errorf("作成記録の delivery が不正です: %s", r.ID)
		}
	}
	seen := make(map[string]bool, len(st.Quests))
	for i := range st.Quests {
		q := &st.Quests[i]
		if !questIDPattern.MatchString(q.ID) {
			return fmt.Errorf("クエスト id が不正です: %q", q.ID)
		}
		if seen[q.ID] {
			return fmt.Errorf("クエスト id が重複しています: %s", q.ID)
		}
		seen[q.ID] = true
		if q.Name == "" {
			return fmt.Errorf("name が空のクエストがあります: %s", q.ID)
		}
		if q.Points < 0 || q.Points > maxQuestPoints {
			return fmt.Errorf("points が範囲外です: %s", q.ID)
		}
		if !q.Status.Valid() {
			return fmt.Errorf("status が不正です: %s (%q)", q.ID, q.Status)
		}
		if q.Deadline != "" {
			if d, ok := domain.ParseGameDate(q.Deadline); ok {
				q.Deadline = d.String()
			}
		}
		if q.Delivery != nil {
			if q.Delivery.Item == "" {
				return fmt.Errorf("納品の item が空です: %s", q.ID)
			}
			if q.Delivery.Required <= 0 {
				return fmt.Errorf("納品の required が不正です: %s", q.ID)
			}
			q.Delivery.SetCollected(q.Delivery.Collected)
		}
	}
	return nil
}

// cloneQuests deep-copies quests (including Delivery) so callers can
// encode or mutate the copy without racing the server's state.
func cloneQuests(quests []domain.Quest) []domain.Quest {
	out := make([]domain.Quest, len(quests))
	for i, q := range quests {
		if q.Delivery != nil {
			d := *q.Delivery
			q.Delivery = &d
		}
		out[i] = q
	}
	return out
}
