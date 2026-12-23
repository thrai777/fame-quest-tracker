package server

import "errors"

// errVersionConflict means the stored state changed since this
// server loaded it (another instance wrote first). The server
// resyncs from storage and answers 409 so the client reloads.
var errVersionConflict = errors.New("stored state was updated by another instance")

// storage persists the whole state document. Implementations:
// fileStorage (local JSON file, the default) and postgresStorage
// (Neon/Cloud Run deployment). The server keeps the state in
// memory and writes through on every change; a version number
// guards against overlapping instances overwriting each other.
type storage interface {
	// load returns the stored state and its version, seeding and
	// saving the initial state when nothing is stored yet.
	load() (state, int64, error)
	// save replaces the stored state, but only when the stored
	// version still equals expectedVersion. It returns the new
	// version, or errVersionConflict.
	save(st state, expectedVersion int64) (int64, error)
	// replace is save for imports: the state being replaced is
	// kept as a restore point in the same atomic step, so a
	// failed import cannot consume older restore points.
	replace(st state, expectedVersion int64) (int64, error)
}

// fileStorage stores the state in a JSON file, with the import
// backup in a sibling .bak file. A single local process owns the
// file, so the version is always 0 and never conflicts.
type fileStorage struct {
	path string
}

func (f fileStorage) load() (state, int64, error) {
	st, err := loadState(f.path)
	return st, 0, err
}

func (f fileStorage) save(st state, _ int64) (int64, error) {
	return 0, saveState(f.path, st)
}

func (f fileStorage) replace(st state, _ int64) (int64, error) {
	current, err := loadState(f.path)
	if err != nil {
		return 0, err
	}
	if err := saveState(f.path+".bak", current); err != nil {
		return 0, err
	}
	return 0, saveState(f.path, st)
}
