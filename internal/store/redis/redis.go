// Package redis builds the go-redis client used for idempotency caching
// today and asynq queues in the webhook dispatcher module.
package redis

import (
	"context"
	"fmt"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

// NewClient creates a Redis client for addr (host:port). It does not dial —
// call Ping (or run a command) to verify connectivity at startup.
func NewClient(addr string) *goredis.Client {
	return goredis.NewClient(&goredis.Options{
		Addr:         addr,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
		PoolSize:     10,
	})
}

// Ping verifies Redis connectivity. Fail-fast at startup: the API cannot
// honour Idempotency-Key once the charge module lands, so Redis being down
// is a boot failure, not a degraded mode.
func Ping(ctx context.Context, client *goredis.Client) error {
	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis: ping: %w", err)
	}
	return nil
}

// Pinger adapts *goredis.Client to the Ping(context.Context) error shape
// health handlers depend on (its Ping returns a *StatusCmd, not an error).
type Pinger struct {
	client *goredis.Client
}

// NewPinger wraps client for dependency-injection into health checks.
func NewPinger(client *goredis.Client) Pinger {
	return Pinger{client: client}
}

// Ping implements the health Pinger interface.
func (p Pinger) Ping(ctx context.Context) error {
	return p.client.Ping(ctx).Err()
}
