package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"paywave/internal/httpx"
)

// Pinger is the minimal dependency health checks need. *pgxpool.Pool and
// redisstore.Pinger both satisfy it.
type Pinger interface {
	Ping(ctx context.Context) error
}

// HealthHandler serves liveness and readiness probes.
type HealthHandler struct {
	db      Pinger
	cache   Pinger
	timeout time.Duration
}

// NewHealthHandler wires the Postgres and Redis pingers. A non-positive
// timeout falls back to 2s per dependency check.
func NewHealthHandler(db, cache Pinger, timeout time.Duration) *HealthHandler {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return &HealthHandler{db: db, cache: cache, timeout: timeout}
}

// Liveness: the process is up. Deliberately checks nothing — a downstream
// outage must not cause orchestrators to restart-loop healthy processes.
func (h *HealthHandler) Liveness(w http.ResponseWriter, r *http.Request) {
	httpx.Success(w, http.StatusOK, "ok", map[string]string{"status": "ok"})
}

// Readiness: every hard dependency can be reached. Maps checks in parallel
// under one timeout; any failure is a 503 with the per-dependency state in
// the envelope. Internal errors are logged, never returned to the caller.
func (h *HealthHandler) Readiness(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), h.timeout)
	defer cancel()

	checks := map[string]string{
		"postgres": "down",
		"redis":    "down",
	}
	var dbErr, cacheErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := h.db.Ping(ctx); err != nil {
			dbErr = err
		} else {
			checks["postgres"] = "up"
		}
	}()
	go func() {
		defer wg.Done()
		if err := h.cache.Ping(ctx); err != nil {
			cacheErr = err
		} else {
			checks["redis"] = "up"
		}
	}()
	wg.Wait()

	if dbErr != nil || cacheErr != nil {
		slog.WarnContext(r.Context(), "readiness check failed",
			"postgres_error", errString(dbErr),
			"redis_error", errString(cacheErr),
		)
		httpx.Write(w, http.StatusServiceUnavailable, false, "not ready", checks)
		return
	}
	httpx.Success(w, http.StatusOK, "ready", checks)
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
