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
	"strings"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// stateVersion is the current export/data-file format version.
// Version 2 added currentDate; version 1 documents (without it)
// are still accepted on load and import.
const stateVersion = 2

// state is the whole persisted document: the data file on disk and
// the export/import payload share this exact shape. Generation is
// bumped on every import so clients holding a pre-import view can
// be detected and rejected instead of writing into replaced data.
// CurrentDate is the in-game date ("month/day", empty when unset)
// that deadline alerts are measured against.
type state struct {
	Version     int            `json:"version"`
	FameTotal   int            `json:"fameTotal"`
	CurrentDate string         `json:"currentDate"`
	Generation  int64          `json:"generation"`
	Quests      []domain.Quest `json:"quests"`

	// currentDateSet records whether the decoded document actually
	// carried currentDate. An import without it (a version 1 file)
	// keeps the server's current date instead of clearing it.
	currentDateSet bool
}

func seedState() state {
	return state{
		Version:        stateVersion,
		FameTotal:      domain.SeedFameTotal,
		CurrentDate:    domain.SeedCurrentDate,
		Quests:         domain.SeedQuests(),
		currentDateSet: true,
	}
}

// stateWire mirrors state with pointer fields so that a missing or
// null field is distinguishable from a present zero value. Without
// this, importing `{}` or an unrelated JSON document would decode
// to an empty state and wipe all data.
type stateWire struct {
	Version    *int            `json:"version"`
	FameTotal  *int            `json:"fameTotal"`
	Generation *int64          `json:"generation"`
	Quests     *[]domain.Quest `json:"quests"`
	// RawMessage (not a pointer) so an explicit null stays visible
	// and is rejected instead of being treated like an absent field
	// (which keeps the current date).
	CurrentDate json.RawMessage `json:"currentDate"`
}

// decodeState parses and validates a state document. fameTotal and
// quests must be present (an explicitly empty quest list is fine);
// unknown fields are rejected. When requireVersion is set (import),
// the format version must be present and supported (1 or current);
// the data file written before versioning existed is still accepted
// on load. currentDate may be absent (version 1 documents); the
// returned state's currentDateSet says whether it was present.
func decodeState(data []byte, requireVersion bool) (state, error) {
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
	if requireVersion && version == 0 {
		return state{}, fmt.Errorf("対応していないフォーマットバージョンです: %d", version)
	}
	if version < 0 || version > stateVersion {
		return state{}, fmt.Errorf("対応していないフォーマットバージョンです: %d", version)
	}
	st := state{
		Version:   stateVersion,
		FameTotal: *wire.FameTotal,
		Quests:    *wire.Quests,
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
		st.currentDateSet = true
	}
	if wire.Generation != nil {
		st.Generation = *wire.Generation
	}
	// Date fields are strict only for import. A data file written
	// before deadline validation existed may hold free-form
	// deadlines ("未定" and the like); loading must keep them
	// (alerts simply skip unparseable deadlines) instead of
	// refusing to start.
	if err := st.validate(requireVersion); err != nil {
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
	st, err := decodeState(data, false)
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
// When strictDates is false (loading an existing data file),
// unparseable currentDate/deadline values are kept as-is instead
// of rejecting the whole state.
func (st *state) validate(strictDates bool) error {
	if st.FameTotal < 0 {
		st.FameTotal = 0
	}
	if st.CurrentDate != "" {
		if d, ok := domain.ParseGameDate(st.CurrentDate); ok {
			st.CurrentDate = d.String()
		} else if strictDates {
			return fmt.Errorf("currentDate が不正です: %q", st.CurrentDate)
		}
	}
	if st.Quests == nil {
		st.Quests = []domain.Quest{}
	}
	seen := make(map[string]bool, len(st.Quests))
	for i := range st.Quests {
		q := &st.Quests[i]
		// Postgres jsonb cannot store NUL characters; reject them
		// at import time (400) instead of failing the save (500).
		// Loading an existing file stays lenient, like dates.
		if strictDates {
			for _, field := range []string{q.Name, q.Route, q.Note, q.Deadline} {
				if strings.ContainsRune(field, '\x00') {
					return fmt.Errorf("制御文字 (NUL) を含むクエストがあります: %s", q.ID)
				}
			}
			if q.Delivery != nil && strings.ContainsRune(q.Delivery.Item, '\x00') {
				return fmt.Errorf("制御文字 (NUL) を含むクエストがあります: %s", q.ID)
			}
		}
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
		if q.Points < 0 {
			return fmt.Errorf("points が負数です: %s", q.ID)
		}
		if !q.Status.Valid() {
			return fmt.Errorf("status が不正です: %s (%q)", q.ID, q.Status)
		}
		if q.Deadline != "" {
			if d, ok := domain.ParseGameDate(q.Deadline); ok {
				q.Deadline = d.String()
			} else if strictDates {
				return fmt.Errorf("deadline が不正です: %s (%q)", q.ID, q.Deadline)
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
