package domain

import "context"

// Principal is the authenticated caller attached to a request context by the
// auth middleware. It deliberately carries no credential material (no key
// hash) — only identifiers handlers are allowed to act on.
type Principal struct {
	MerchantID string
	APIKeyID   string
	KeyType    APIKeyType
}

type principalContextKey struct{}

// WithPrincipal returns a context carrying the authenticated principal.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalContextKey{}, p)
}

// PrincipalFromContext extracts the principal set by the auth middleware.
// The second return value is false when the context was never authenticated
// (e.g. /healthz, or a handler mounted without the middleware) — handlers
// must treat that as a programming error, not an empty principal.
func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalContextKey{}).(Principal)
	return p, ok
}
