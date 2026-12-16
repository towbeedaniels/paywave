package middleware

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	chimiddleware "github.com/go-chi/chi/v5/middleware"

	"paywave/internal/domain"
	"paywave/internal/httpx"
	"paywave/internal/service"
)

// APIKeyLookup resolves a key prefix to its stored record — the subset of
// the Postgres repository the auth middleware needs.
type APIKeyLookup interface {
	FindAPIKeyByPrefix(ctx context.Context, prefix string) (domain.APIKey, error)
}

// Authenticate guards /v1 routes with Bearer API-key auth:
//
//	Authorization: Bearer sk_test_…
//
// Flow: extract the public prefix from the presented key, look the record up
// by prefix, then constant-time compare SHA-256(presented) against the stored
// hash. Every credential failure returns the same generic 401 envelope (the
// precise reason is logged server-side only, never to the caller); a lookup
// infrastructure failure returns 503. On success the downstream handler gets
// a domain.Principal via domain.PrincipalFromContext.
func Authenticate(lookup APIKeyLookup, logger *slog.Logger) func(http.Handler) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			presented, reason := bearerKey(r)
			if reason != "" {
				reject(w, r, logger, http.StatusUnauthorized, reason, "missing or invalid API key")
				return
			}

			prefix, err := service.APIKeyPrefix(presented)
			if err != nil {
				reject(w, r, logger, http.StatusUnauthorized, "malformed_key", "missing or invalid API key")
				return
			}

			record, err := lookup.FindAPIKeyByPrefix(r.Context(), prefix)
			if errors.Is(err, domain.ErrNotFound) {
				reject(w, r, logger, http.StatusUnauthorized, "unknown_prefix", "missing or invalid API key")
				return
			}
			if err != nil {
				logger.ErrorContext(r.Context(), "api key lookup failed",
					"error", err,
					"request_id", chimiddleware.GetReqID(r.Context()),
				)
				httpx.Error(w, http.StatusServiceUnavailable, "authentication unavailable")
				return
			}

			// Constant-time hash comparison: the stored value is hex
			// SHA-256, computed identically from what was presented.
			computed := service.HashAPIKey(presented)
			if record.KeyPrefix != prefix ||
				subtle.ConstantTimeCompare([]byte(computed), []byte(record.KeyHash)) != 1 {
				reject(w, r, logger, http.StatusUnauthorized, "hash_mismatch", "missing or invalid API key")
				return
			}
			if record.RevokedAt != nil {
				reject(w, r, logger, http.StatusUnauthorized, "revoked_key", "missing or invalid API key")
				return
			}
			if record.ExpiresAt != nil && !time.Now().Before(*record.ExpiresAt) {
				reject(w, r, logger, http.StatusUnauthorized, "expired_key", "missing or invalid API key")
				return
			}
			if record.MerchantStatus != domain.MerchantActive {
				reject(w, r, logger, http.StatusUnauthorized, "merchant_not_active", "missing or invalid API key")
				return
			}

			principal := domain.Principal{
				MerchantID: record.MerchantID,
				APIKeyID:   record.ID,
				KeyType:    record.KeyType,
			}
			next.ServeHTTP(w, r.WithContext(domain.WithPrincipal(r.Context(), principal)))
		})
	}
}

// bearerKey extracts the credential from "Authorization: Bearer <key>".
// The returned reason is a log-only category; an empty credential is
// reported as missing_header, everything else malformed_header.
func bearerKey(r *http.Request) (presented, reason string) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return "", "missing_header"
	}
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", "malformed_header"
	}
	return parts[1], ""
}

func reject(w http.ResponseWriter, r *http.Request, logger *slog.Logger, status int, reason, message string) {
	logger.WarnContext(r.Context(), "authentication failed",
		"reason", reason,
		"path", r.URL.Path,
		"request_id", chimiddleware.GetReqID(r.Context()),
	)
	httpx.Error(w, status, message)
}
