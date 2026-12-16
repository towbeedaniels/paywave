package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"paywave/internal/domain"
	"paywave/internal/service"
)

type fakeLookup struct {
	record domain.APIKey
	err    error
}

func (f fakeLookup) FindAPIKeyByPrefix(context.Context, string) (domain.APIKey, error) {
	return f.record, f.err
}

// validRecord builds the stored record for plaintext, with the hash computed
// exactly as the seed path stores it.
func validRecord(t *testing.T, plaintext string) domain.APIKey {
	t.Helper()
	prefix, err := service.APIKeyPrefix(plaintext)
	if err != nil {
		t.Fatalf("APIKeyPrefix(%q): %v", plaintext, err)
	}
	return domain.APIKey{
		ID:             "key-1",
		MerchantID:     "merchant-1",
		KeyPrefix:      prefix,
		KeyHash:        service.HashAPIKey(plaintext),
		KeyType:        domain.APIKeyTest,
		MerchantStatus: domain.MerchantActive,
	}
}

func runAuth(t *testing.T, lookup APIKeyLookup, header string) (*httptest.ResponseRecorder, *domain.Principal) {
	t.Helper()
	var principal *domain.Principal
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := domain.PrincipalFromContext(r.Context()); ok {
			principal = &p
		}
		w.WriteHeader(http.StatusOK)
	})
	handler := Authenticate(lookup, nil)(next)

	req := httptest.NewRequest(http.MethodGet, "/v1/charges/initialize", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec, principal
}

func TestAuthenticateSuccessSetsPrincipal(t *testing.T) {
	generated, err := service.GenerateAPIKey(domain.APIKeyTest)
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	record := validRecord(t, generated.Plaintext)

	rec, principal := runAuth(t, fakeLookup{record: record}, "Bearer "+generated.Plaintext)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body=%s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if principal == nil {
		t.Fatal("downstream handler saw no principal in context")
	}
	if principal.MerchantID != "merchant-1" || principal.APIKeyID != "key-1" || principal.KeyType != domain.APIKeyTest {
		t.Errorf("principal = %+v, want merchant-1/key-1/test", principal)
	}
}

func TestAuthenticateFailures(t *testing.T) {
	generated, err := service.GenerateAPIKey(domain.APIKeyTest)
	if err != nil {
		t.Fatalf("GenerateAPIKey: %v", err)
	}
	good := validRecord(t, generated.Plaintext)
	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)

	cases := []struct {
		name       string
		lookup     APIKeyLookup
		header     string
		wantStatus int
	}{
		{"missing header", fakeLookup{record: good}, "", http.StatusUnauthorized},
		{"wrong scheme", fakeLookup{record: good}, "Basic " + generated.Plaintext, http.StatusUnauthorized},
		{"malformed key", fakeLookup{record: good}, "Bearer not-a-real-key", http.StatusUnauthorized},
		{"unknown prefix", fakeLookup{err: domain.ErrNotFound}, "Bearer " + generated.Plaintext, http.StatusUnauthorized},
		{"hash mismatch", fakeLookup{record: good}, "Bearer sk_test_00000000fffffffffffffffffffffffffffffffffff", http.StatusUnauthorized},
		{
			"revoked key",
			fakeLookup{record: func() domain.APIKey { r := good; r.RevokedAt = &past; return r }()},
			"Bearer " + generated.Plaintext, http.StatusUnauthorized,
		},
		{
			"expired key",
			fakeLookup{record: func() domain.APIKey { r := good; r.ExpiresAt = &past; return r }()},
			"Bearer " + generated.Plaintext, http.StatusUnauthorized,
		},
		{
			"suspended merchant",
			fakeLookup{record: func() domain.APIKey { r := good; r.MerchantStatus = domain.MerchantSuspended; return r }()},
			"Bearer " + generated.Plaintext, http.StatusUnauthorized,
		},
		{
			"future expiry still valid",
			fakeLookup{record: func() domain.APIKey { r := good; r.ExpiresAt = &future; return r }()},
			"Bearer " + generated.Plaintext, http.StatusOK,
		},
		{
			"lookup infrastructure error",
			fakeLookup{err: errors.New("connection refused")},
			"Bearer " + generated.Plaintext, http.StatusServiceUnavailable,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, principal := runAuth(t, tc.lookup, tc.header)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantStatus != http.StatusOK && principal != nil {
				t.Errorf("principal = %+v on rejected request, want nil", principal)
			}
		})
	}
}
