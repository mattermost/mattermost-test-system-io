package db

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultMaxConns is the pool size when none is configured.
const DefaultMaxConns = 20

// MinMaxConns is the smallest pool the server runs with: report
// finalization holds up to 4 connections while each acquires another, and
// requests need headroom beside them.
const MinMaxConns = 8

// PoolOptions tunes the server's connection pool.
type PoolOptions struct {
	// MaxConns caps open connections (0: DefaultMaxConns; else at least MinMaxConns).
	MaxConns int32
	// StatementTimeout makes Postgres cancel a statement that runs longer
	// (0: no limit). Keeps one slow query from holding a connection after
	// the client has given up.
	StatementTimeout time.Duration
}

// NewPool constructs a pgx connection pool with sane defaults and no
// statement timeout (CLI tools, long maintenance statements).
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	return NewPoolWithOptions(ctx, databaseURL, PoolOptions{})
}

// NewPoolWithOptions constructs a pgx connection pool tuned by opts.
func NewPoolWithOptions(ctx context.Context, databaseURL string, opts PoolOptions) (*pgxpool.Pool, error) {
	if opts.MaxConns < 0 || (opts.MaxConns > 0 && opts.MaxConns < MinMaxConns) {
		return nil, fmt.Errorf("max conns %d: must be 0 (default) or at least %d", opts.MaxConns, MinMaxConns)
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = DefaultMaxConns
	if opts.MaxConns > 0 {
		cfg.MaxConns = opts.MaxConns
	}
	cfg.MinConns = 2
	cfg.MaxConnIdleTime = 10 * time.Minute
	cfg.MaxConnLifetime = 1 * time.Hour
	cfg.ConnConfig.RuntimeParams["application_name"] = "tsio"
	if opts.StatementTimeout > 0 {
		cfg.ConnConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(opts.StatementTimeout.Milliseconds(), 10)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pgx pool: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return pool, nil
}
