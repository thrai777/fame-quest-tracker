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

// postgresStorage stores the state document as one jsonb row in
// Postgres (Neon in production). Every save archives the replaced
// state into state_history in the same transaction, and imports
// archive the pre-import state with reason "import".
type postgresStorage struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

// NewWithDatabaseURL creates a Server whose state is stored in the
// Postgres database at url (a Neon pooled connection string in
// production). Migrations run on startup; an empty database is
// seeded. The server keeps state in memory and writes through, so
// run a single instance (Cloud Run: max-instances=1).
func NewWithDatabaseURL(ctx context.Context, url string) (*Server, error) {
	store, err := newPostgresStorage(ctx, url)
	if err != nil {
		return nil, err
	}
	return newWithStorage(store)
}

func newPostgresStorage(ctx context.Context, url string) (*postgresStorage, error) {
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

func (p *postgresStorage) load() (state, error) {
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	data, err := p.queries.GetState(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		st := seedState()
		if err := p.save(st); err != nil {
			return state{}, err
		}
		return st, nil
	}
	if err != nil {
		return state{}, fmt.Errorf("状態の読み込みに失敗しました: %w", err)
	}
	// Same lenient validation as loading a data file: free-form
	// deadlines from before validation existed must not block
	// startup.
	st, err := decodeState(data, false)
	if err != nil {
		return state{}, fmt.Errorf("保存された状態が不正です: %w", err)
	}
	return st, nil
}

func (p *postgresStorage) save(st state) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := p.queries.WithTx(tx)
	// Archive the state being replaced, so every save is undoable
	// from state_history.
	if prev, err := q.GetState(ctx); err == nil {
		if err := q.InsertHistory(ctx, db.InsertHistoryParams{
			State:  prev,
			Reason: "save",
		}); err != nil {
			return err
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if err := q.UpsertState(ctx, data); err != nil {
		return err
	}
	if err := q.PruneHistory(ctx, historyLimit); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *postgresStorage) saveBackup(st state) error {
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbTimeout)
	defer cancel()
	if err := p.queries.InsertHistory(ctx, db.InsertHistoryParams{
		State:  data,
		Reason: "import",
	}); err != nil {
		return err
	}
	return p.queries.PruneHistory(ctx, historyLimit)
}
