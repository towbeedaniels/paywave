// Package middleware contains HTTP middleware for the Paywave API.
package middleware

import (
	"net/http"
	"strings"
)

// CORS adds cross-origin headers so a merchant dashboard on a different
// origin (e.g. http://localhost:3000) can call the Paywave API. Only origins
// explicitly listed in `allowedOrigins` are reflected back with credentials
// enabled; unlisted origins receive no CORS headers and are blocked by the
// browser. Preflight OPTIONS requests are answered with 204.
func CORS(allowedOrigins []string) func(http.Handler) http.Handler {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		allowed[strings.TrimSpace(o)] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if origin != "" && allowed[origin] {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
			// X-Bank-Signature is included so the local bank simulator in the
			// demo dashboard can POST signed credits to /internal/webhooks/bank
			// from the browser; the endpoint itself verifies the HMAC.
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-Bank-Signature, X-Gateway-Signature")
			w.Header().Set("Access-Control-Max-Age", "86400")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
