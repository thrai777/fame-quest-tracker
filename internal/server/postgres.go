package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/thrai777/fame-quest-tracker/internal/server/db"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// historyLimit caps the state_history table. The state document is
// a few KB, so keeping the newest 200 versions is plenty for undo
// purposes without growing without bound.
const historyLimit = 200

// dbTimeout bounds each storage operation. Neon suspends idle
// compute and wakes it on the next query, which can take a few
// hundred milliseconds; 10s leaves ample room.
const dbTimeout = 10 * time.Second

// startupTimeout bounds connecting and migrating at startup, so an
// unresponsive database fails fast instead of hanging before the
// HTTP listener starts. It is longer than dbTimeout because a
// cold Neon compute plus migrations can take a while.
const startupTimeout = 30 * time.Second

// postgresStorage stores the state document as one jsonb row in
// Postgres (Neon in production). Every save archives the replaced
// state into state_history in the same transaction (imports use
// reason "import"), and a version column provides optimistic
// locking against overlapping instances.
type postgresStorage struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

// NewWithDatabaseURL creates a Server whose state is stored in the
// Postgres database at url (a Neon pooled connection string in
// production). Migrations run on startup; an empty database is
// seeded. The server keeps state in memory and writes through
// with optimistic locking, so overlapping instances during a
// deploy cannot silently overwrite each other; running a single
// instance (Cloud Run: max-instances=1) still avoids conflicts.
func NewWithDatabaseURL(ctx context.Context, url string) (*Server, error) {
	store, err := newPostgresStorage(ctx, url)
	if err != nil {
		return nil, err
	}
	return newWithStorage(store)
}

func newPostgresStorage(ctx context.Context, url string) (*postgresStorage, error) {
	ctx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("データベースURLが不正です: %w", err)
	}
	// One server instance with in-process locking needs very few
	// connections; keep the pool small for Neon's free tier.
	config.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("データベース接続に失敗しました: %w", err)
	}
	if err := runMigrations(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &postgresStorage{pool: pool, queries: db.New(pool)}, nil
}

func runMigrations(ctx context.Context, pool *pgxpool.Pool) error {
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()
	goose.SetBaseFS(migrationsFS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	if err := goose.UpContext(ctx, sqlDB, "migrations"); err != nil {
		return fmt.Errorf("マイグレーションに失敗しました: %w", err)
	}
	return nil
}

func (p *postgresStorage) load() (state, int64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	row, err := p.queries.GetState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		st := seedState()
		data, err := json.Marshal(st)
		if err != nil {
			return state{}, 0, err
		}
		if err := p.queries.InsertState(ctx, data); err != nil {
			return state{}, 0, err
		}
		return st, 0, nil
	}
	if err != nil {
		return state{}, 0, fmt.Errorf("状態の読み込みに失敗しました: %w", err)
	}
	// Same lenient validation as loading a data file: free-form
	// deadlines from before validation existed must not block
	// startup.
	st, err := decodeState(row.State, false)
	if err != nil {
		return state{}, 0, fmt.Errorf("保存された状態が不正です: %w", err)
	}
	return st, row.Version, nil
}

func (p *postgresStorage) save(st state, expectedVersion int64) (int64, error) {
	return p.write(st, expectedVersion, "save")
}

func (p *postgresStorage) replace(st state, expectedVersion int64) (int64, error) {
	return p.write(st, expectedVersion, "import")
}

// write archives the current stored state, then replaces it, in
// one transaction guarded by the expected version. A failed or
// conflicting write therefore leaves both the state and the
// history untouched.
func (p *postgresStorage) write(st state, expectedVersion int64, reason string) (int64, error) {
	data, err := json.Marshal(st)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := p.queries.WithTx(tx)
	current, err := q.GetStateForUpdate(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		// load() seeds the row at startup; reaching here means it
		// was deleted underneath us. Treat it as a conflict so the
		// server resyncs (and reseeds) instead of guessing.
		return 0, errVersionConflict
	}
	if err != nil {
		return 0, err
	}
	if current.Version != expectedVersion {
		return 0, errVersionConflict
	}
	if err := q.InsertHistory(ctx, db.InsertHistoryParams{
		State:  current.State,
		Reason: reason,
	}); err != nil {
		return 0, err
	}
	newVersion, err := q.UpdateState(ctx, db.UpdateStateParams{
		State:   data,
		Version: expectedVersion,
	})
	if err != nil {
		return 0, err
	}
	if err := q.PruneHistory(ctx, historyLimit); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return newVersion, nil
}
