package config

import (
	"strings"
	"testing"
	"time"
)

func unsetAll(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"APP_ENV", "HTTP_ADDR", "DATABASE_URL", "REDIS_ADDR",
		"BANK_WEBHOOK_SECRET", "ADMIN_API_KEY", "SHUTDOWN_TIMEOUT", "READINESS_TIMEOUT",
	} {
		t.Setenv(k, "")
	}
}

func TestLoadDefaults(t *testing.T) {
	unsetAll(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.RedisAddr != "localhost:6379" {
		t.Errorf("RedisAddr = %q, want localhost:6379", cfg.RedisAddr)
	}
	if !strings.HasPrefix(cfg.DatabaseURL, "postgres://") {
		t.Errorf("DatabaseURL = %q, want postgres://…", cfg.DatabaseURL)
	}
	if cfg.ShutdownTimeout != defaultShutdownTimeout {
		t.Errorf("ShutdownTimeout = %s, want %s", cfg.ShutdownTimeout, defaultShutdownTimeout)
	}
	if cfg.ReadinessTimeout != defaultReadiness {
		t.Errorf("ReadinessTimeout = %s, want %s", cfg.ReadinessTimeout, defaultReadiness)
	}
}

func TestLoadOverrides(t *testing.T) {
	unsetAll(t)
	t.Setenv("HTTP_ADDR", ":9090")
	t.Setenv("READINESS_TIMEOUT", "500ms")
	t.Setenv("SHUTDOWN_TIMEOUT", "3s")
	t.Setenv("ADMIN_API_KEY", "admin-secret")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v, want nil", err)
	}
	if cfg.HTTPAddr != ":9090" {
		t.Errorf("HTTPAddr = %q, want :9090", cfg.HTTPAddr)
	}
	if cfg.ReadinessTimeout != 500*time.Millisecond {
		t.Errorf("ReadinessTimeout = %s, want 500ms", cfg.ReadinessTimeout)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %s, want 3s", cfg.ShutdownTimeout)
	}
	if cfg.AdminAPIKey != "admin-secret" {
		t.Errorf("AdminAPIKey = %q, want admin-secret", cfg.AdminAPIKey)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"bad http addr", map[string]string{"HTTP_ADDR": "nope"}},
		{"bad http port", map[string]string{"HTTP_ADDR": ":99999"}},
		{"bad redis addr", map[string]string{"REDIS_ADDR": "nope"}},
		{"bad database scheme", map[string]string{"DATABASE_URL": "mysql://localhost/db"}},
		{"bad shutdown duration", map[string]string{"SHUTDOWN_TIMEOUT": "soon"}},
		{"non-positive readiness", map[string]string{"READINESS_TIMEOUT": "-1s"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			unsetAll(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if _, err := Load(); err == nil {
				t.Fatalf("Load() succeeded with %v, want error", tc.env)
			}
		})
	}
}
