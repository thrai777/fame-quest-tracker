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
const stateVersion = 1

// state is the whole persisted document: the data file on disk and
// the export/import payload share this exact shape. Generation is
// bumped on every import so clients holding a pre-import view can
// be detected and rejected instead of writing into replaced data.
type state struct {
	Version    int            `json:"version"`
	FameTotal  int            `json:"fameTotal"`
	Generation int64          `json:"generation"`
	Quests     []domain.Quest `json:"quests"`
}

func seedState() state {
	return state{
		Version:   stateVersion,
		FameTotal: domain.SeedFameTotal,
		Quests:    domain.SeedQuests(),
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
}

// decodeState parses and validates a state document. fameTotal and
// quests must be present (an explicitly empty quest list is fine);
// unknown fields are rejected. When requireVersion is set (import),
// the format version must be present and current; the data file
// written before versioning existed is still accepted on load.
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
	if requireVersion && version != stateVersion {
		return state{}, fmt.Errorf("対応していないフォーマットバージョンです: %d", version)
	}
	if version != 0 && version != stateVersion {
		return state{}, fmt.Errorf("対応していないフォーマットバージョンです: %d", version)
	}
	st := state{
		Version:   stateVersion,
		FameTotal: *wire.FameTotal,
		Quests:    *wire.Quests,
	}
	if wire.Generation != nil {
		st.Generation = *wire.Generation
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
func (st *state) validate() error {
	if st.FameTotal < 0 {
		st.FameTotal = 0
	}
	if st.Quests == nil {
		st.Quests = []domain.Quest{}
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
		if q.Points < 0 {
			return fmt.Errorf("points が負数です: %s", q.ID)
		}
		if !q.Status.Valid() {
			return fmt.Errorf("status が不正です: %s (%q)", q.ID, q.Status)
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
