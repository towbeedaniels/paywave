// Package config loads and validates Paywave runtime configuration from the
// environment. Defaults match the local docker-compose stack so the API runs
// with zero configuration in development; every value can be overridden by env.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime configuration for a Paywave process.
type Config struct {
	// Env is the deployment environment name ("local", "production", …).
	Env string
	// HTTPAddr is the listen address for the API server, e.g. ":8080".
	HTTPAddr string
	// DatabaseURL is the PostgreSQL connection string (pgx format).
	// It contains a password: never log it.
	DatabaseURL string
	// RedisAddr is the Redis host:port, e.g. "localhost:6379".
	RedisAddr string
	// BankWebhookSecret signs/verifies simulated bank webhooks in the sandbox
	// provider. Loaded now so the env contract is stable; the provider module
	// (which enforces its presence there) is built later.
	BankWebhookSecret string
	// AdminAPIKey authenticates the /v1/admin onboarding endpoints. Empty
	// disables the admin API entirely (503); it is a shared operational
	// secret, never a merchant credential.
	AdminAPIKey string
	// CORSAllowedOrigins is the list of origins allowed to make cross-origin
	// requests to the API (e.g. a merchant dashboard). Empty means no origins
	// are allowed (safe default); set explicitly for each deployment.
	CORSAllowedOrigins []string
	// ShutdownTimeout bounds graceful HTTP shutdown after SIGINT/SIGTERM.
	ShutdownTimeout time.Duration
	// ReadinessTimeout bounds each dependency check in /readyz.
	ReadinessTimeout time.Duration
}

const (
	defaultEnv             = "local"
	defaultHTTPAddr        = ":8080"
	defaultDatabaseURL     = "postgres://paywave:paywave@localhost:5432/paywave?sslmode=disable"
	defaultRedisAddr       = "localhost:6379"
	defaultCORSOrigins     = "http://localhost:3000"
	defaultShutdownTimeout = 10 * time.Second
	defaultReadiness       = 2 * time.Second
)

// Load reads configuration from the environment and fails fast on invalid
// values. Missing values fall back to the defaults above.
func Load() (Config, error) {
	cfg := Config{
		Env:                envOr("APP_ENV", defaultEnv),
		HTTPAddr:           envOr("HTTP_ADDR", defaultHTTPAddr),
		DatabaseURL:        envOr("DATABASE_URL", defaultDatabaseURL),
		RedisAddr:          envOr("REDIS_ADDR", defaultRedisAddr),
		BankWebhookSecret:  os.Getenv("BANK_WEBHOOK_SECRET"),
		AdminAPIKey:        strings.TrimSpace(os.Getenv("ADMIN_API_KEY")),
		CORSAllowedOrigins: parseCORSOrigins(envOr("CORS_ALLOWED_ORIGINS", defaultCORSOrigins)),
		ShutdownTimeout:    defaultShutdownTimeout,
		ReadinessTimeout:   defaultReadiness,
	}

	if v := os.Getenv("SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: SHUTDOWN_TIMEOUT: %w", err)
		}
		cfg.ShutdownTimeout = d
	}
	if v := os.Getenv("READINESS_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return Config{}, fmt.Errorf("config: READINESS_TIMEOUT: %w", err)
		}
		cfg.ReadinessTimeout = d
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate checks the configuration invariants that must hold before boot.
func (c Config) Validate() error {
	if err := validateHostPort("HTTP_ADDR", c.HTTPAddr); err != nil {
		return err
	}
	if err := validateHostPort("REDIS_ADDR", c.RedisAddr); err != nil {
		return err
	}
	if strings.TrimSpace(c.DatabaseURL) == "" {
		return fmt.Errorf("config: DATABASE_URL must not be empty")
	}
	u, err := url.Parse(c.DatabaseURL)
	if err != nil {
		return fmt.Errorf("config: DATABASE_URL: %w", err)
	}
	if u.Scheme != "postgres" && u.Scheme != "postgresql" {
		return fmt.Errorf("config: DATABASE_URL scheme must be postgres or postgresql, got %q", u.Scheme)
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("config: SHUTDOWN_TIMEOUT must be > 0, got %s", c.ShutdownTimeout)
	}
	if c.ReadinessTimeout <= 0 {
		return fmt.Errorf("config: READINESS_TIMEOUT must be > 0, got %s", c.ReadinessTimeout)
	}
	return nil
}

func validateHostPort(name, addr string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("config: %s %q: %w", name, addr, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("config: %s %q: port must be between 1 and 65535", name, addr)
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

// parseCORSOrigins splits a comma-separated list of origins, trims spaces,
// and drops empty entries.
func parseCORSOrigins(v string) []string {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	origins := make([]string, 0, len(parts))
	for _, p := range parts {
		if o := strings.TrimSpace(p); o != "" {
			origins = append(origins, o)
		}
	}
	return origins
}
