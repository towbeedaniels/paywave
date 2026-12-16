// Package service holds Paywave use-case logic that sits above the store
// layer: credential generation today, charge/ledger orchestration later.
package service

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"paywave/internal/domain"
)

// API key format: sk_test_ + 43-char base64url secret (32 random bytes).
// The stored lookup prefix is the first 16 characters (scheme + first 8
// secret chars), matching the api_keys.key_prefix CHECK in the schema.
// 32 bytes of entropy makes a fast SHA-256 hash correct for storage — this
// is not a password, so bcrypt-style stretching would only slow down auth.
const (
	secretBytes  = 32
	prefixLength = 16 // len("sk_test_") + 8
)

// GeneratedAPIKey is a freshly minted credential. Plaintext must be shown to
// the merchant exactly once (seed output) and never stored or logged.
type GeneratedAPIKey struct {
	Plaintext string
	Prefix    string
	Hash      string
	Type      domain.APIKeyType
}

// GenerateAPIKey mints a new secret key of the given type.
func GenerateAPIKey(keyType domain.APIKeyType) (GeneratedAPIKey, error) {
	scheme := keyType.KeyPrefix()
	if scheme == "" {
		return GeneratedAPIKey{}, fmt.Errorf("service: unknown API key type %q", keyType)
	}
	secret, err := randomToken()
	if err != nil {
		return GeneratedAPIKey{}, fmt.Errorf("service: generate API key: %w", err)
	}
	plaintext := scheme + secret
	return GeneratedAPIKey{
		Plaintext: plaintext,
		Prefix:    plaintext[:prefixLength],
		Hash:      HashAPIKey(plaintext),
		Type:      keyType,
	}, nil
}

// HashAPIKey returns the stored representation of a presented key:
// hex(SHA-256(plaintext)).
func HashAPIKey(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// APIKeyPrefix extracts the lookup prefix from a presented key, validating
// its scheme and minimum length. Errors here mean "malformed credential",
// which callers should treat as a plain authentication failure.
func APIKeyPrefix(plaintext string) (string, error) {
	for _, scheme := range []string{domain.APIKeyTest.KeyPrefix(), domain.APIKeyLive.KeyPrefix()} {
		if strings.HasPrefix(plaintext, scheme) {
			if len(plaintext) < prefixLength {
				return "", fmt.Errorf("service: API key too short")
			}
			return plaintext[:prefixLength], nil
		}
	}
	return "", fmt.Errorf("service: API key has unknown scheme")
}

// GenerateWebhookSecret mints a per-merchant outbound-webhook signing secret.
// Sandbox/seed merchants get the test flavour; dashboard-issued secrets for
// live merchants arrive with merchant onboarding (post-MVP).
func GenerateWebhookSecret() (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", fmt.Errorf("service: generate webhook secret: %w", err)
	}
	return "whsec_test_" + token, nil
}

func randomToken() (string, error) {
	buf := make([]byte, secretBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
