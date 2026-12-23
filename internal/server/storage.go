package server

// storage persists the whole state document. Implementations:
// fileStorage (local JSON file, the default) and postgresStorage
// (Neon/Cloud Run deployment). The server keeps the state in
// memory and writes through on every change, so a deployment must
// run a single server instance.
type storage interface {
	// load returns the stored state, seeding and saving the
	// initial state when nothing is stored yet.
	load() (state, error)
	// save replaces the stored state.
	save(st state) error
	// saveBackup keeps a copy of the state being replaced by an
	// import, so a wrong-file import can be undone.
	saveBackup(st state) error
}

// fileStorage stores the state in a JSON file, with the import
// backup in a sibling .bak file.
type fileStorage struct {
	path string
}

func (f fileStorage) load() (state, error) {
	return loadState(f.path)
}

func (f fileStorage) save(st state) error {
	return saveState(f.path, st)
}

func (f fileStorage) saveBackup(st state) error {
	return saveState(f.path+".bak", st)
}
