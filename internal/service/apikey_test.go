package service

import (
	"strings"
	"testing"

	"paywave/internal/domain"
)

func TestHashAPIKeyKnownVector(t *testing.T) {
	// SHA-256("test") — pins the exact encoding the DB CHECK expects (hex).
	got := HashAPIKey("test")
	want := "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	if got != want {
		t.Errorf("HashAPIKey(\"test\") = %q, want %q", got, want)
	}
}

func TestGenerateAPIKeyTest(t *testing.T) {
	key, err := GenerateAPIKey(domain.APIKeyTest)
	if err != nil {
		t.Fatalf("GenerateAPIKey() error = %v, want nil", err)
	}
	if !strings.HasPrefix(key.Plaintext, "sk_test_") {
		t.Errorf("Plaintext = %q, want sk_test_ prefix", key.Plaintext)
	}
	// 32 random bytes -> 43 base64url chars, plus the 8-char scheme.
	if len(key.Plaintext) != 8+43 {
		t.Errorf("len(Plaintext) = %d, want %d", len(key.Plaintext), 8+43)
	}
	if len(key.Prefix) != 16 || !strings.HasPrefix(key.Plaintext, key.Prefix) {
		t.Errorf("Prefix = %q, want first 16 chars of Plaintext %q", key.Prefix, key.Plaintext)
	}
	if key.Hash != HashAPIKey(key.Plaintext) || len(key.Hash) != 64 {
		t.Errorf("Hash = %q, want SHA-256 hex of Plaintext", key.Hash)
	}
	if key.Type != domain.APIKeyTest {
		t.Errorf("Type = %q, want test", key.Type)
	}

	other, err := GenerateAPIKey(domain.APIKeyTest)
	if err != nil {
		t.Fatalf("second GenerateAPIKey() error = %v", err)
	}
	if other.Plaintext == key.Plaintext {
		t.Error("two generated keys are identical; randomness is broken")
	}
}

func TestGenerateAPIKeyLiveAndInvalid(t *testing.T) {
	key, err := GenerateAPIKey(domain.APIKeyLive)
	if err != nil {
		t.Fatalf("GenerateAPIKey(live) error = %v, want nil", err)
	}
	if !strings.HasPrefix(key.Plaintext, "sk_live_") {
		t.Errorf("Plaintext = %q, want sk_live_ prefix", key.Plaintext)
	}
	if _, err := GenerateAPIKey("staging"); err == nil {
		t.Error("GenerateAPIKey(\"staging\") succeeded, want error")
	}
}

func TestAPIKeyPrefix(t *testing.T) {
	key, _ := GenerateAPIKey(domain.APIKeyTest)
	prefix, err := APIKeyPrefix(key.Plaintext)
	if err != nil {
		t.Fatalf("APIKeyPrefix(valid) error = %v, want nil", err)
	}
	if prefix != key.Prefix {
		t.Errorf("APIKeyPrefix = %q, want %q", prefix, key.Prefix)
	}
	for _, bad := range []string{"", "sk_test_x", "sk_live_", "pk_test_12345678", "Bearer abc"} {
		if _, err := APIKeyPrefix(bad); err == nil {
			t.Errorf("APIKeyPrefix(%q) succeeded, want error", bad)
		}
	}
}

func TestGenerateWebhookSecret(t *testing.T) {
	secret, err := GenerateWebhookSecret()
	if err != nil {
		t.Fatalf("GenerateWebhookSecret() error = %v, want nil", err)
	}
	if !strings.HasPrefix(secret, "whsec_test_") || len(secret) != len("whsec_test_")+43 {
		t.Errorf("secret = %q, want whsec_test_ + 43 chars", secret)
	}
}
