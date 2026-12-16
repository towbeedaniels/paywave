package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
)

// AdminAuthenticate guards /v1/admin routes with a single shared operational
// credential:
//
//	Authorization: Bearer <ADMIN_API_KEY>
//
// The admin key is compared in constant time over fixed-length SHA-256
// digests, so neither length nor content leaks through timing. When no
// admin key is configured the admin API is disabled outright (503) rather
// than accepting requests — provisioning stays a seed-CLI-only operation
// until an operator configures ADMIN_API_KEY.
func AdminAuthenticate(adminKey string, logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	configured := strings.TrimSpace(adminKey)
	configuredHash := sha256.Sum256([]byte(configured))

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if configured == "" {
				reject(w, r, logger, http.StatusServiceUnavailable, "admin_not_configured", "admin API not configured")
				return
			}

			presented, reason := bearerKey(r)
			if reason != "" {
				reject(w, r, logger, http.StatusUnauthorized, reason, "missing or invalid admin key")
				return
			}

			presentedHash := sha256.Sum256([]byte(presented))
			if subtle.ConstantTimeCompare(presentedHash[:], configuredHash[:]) != 1 {
				reject(w, r, logger, http.StatusUnauthorized, "admin_key_mismatch", "missing or invalid admin key")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}
