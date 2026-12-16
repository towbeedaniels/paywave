// Package postgres builds the pgx connection pool used by all repositories.
package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool sizing for the MVP: small and explicit. pgxpool defaults (MaxConns
// = max(4, NumCPU)) are tuned for single-process servers; a payment API's
// real connection budget is set by Postgres max_connections across all
// API/worker replicas, so it stays a deliberate constant here.
const (
	maxConns = 10
	minConns = 1
)

// NewPool parses databaseURL, creates a pool and verifies connectivity with
// Ping before returning. This matters: pgxpool.NewWithConfig does NOT surface
// connection errors (background connection setup ignores ctx cancellation),
// so without the Ping a misconfigured DATABASE_URL would only fail later,
// mid-request.
func NewPool(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("postgres: parse config: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = minConns
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("postgres: create pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("postgres: ping: %w", err)
	}
	return pool, nil
}
