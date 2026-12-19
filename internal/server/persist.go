package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/thrai777/fame-quest-tracker/internal/domain"
)

// state is the whole persisted document: the data file on disk and
// the export/import payload share this exact shape.
type state struct {
	FameTotal int            `json:"fameTotal"`
	Quests    []domain.Quest `json:"quests"`
}

func seedState() state {
	return state{FameTotal: domain.SeedFameTotal, Quests: domain.SeedQuests()}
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
	var st state
	if err := json.Unmarshal(data, &st); err != nil {
		return state{}, fmt.Errorf("データファイルが壊れています (%s): %w", path, err)
	}
	if err := st.validate(); err != nil {
		return state{}, fmt.Errorf("データファイルの内容が不正です (%s): %w", path, err)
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
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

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
		if q.ID == "" {
			return fmt.Errorf("id が空のクエストがあります")
		}
		if seen[q.ID] {
			return fmt.Errorf("クエスト id が重複しています: %s", q.ID)
		}
		seen[q.ID] = true
		if q.Name == "" {
			return fmt.Errorf("name が空のクエストがあります: %s", q.ID)
		}
		if !q.Status.Valid() {
			return fmt.Errorf("status が不正です: %s (%q)", q.ID, q.Status)
		}
		if q.Delivery != nil {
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
