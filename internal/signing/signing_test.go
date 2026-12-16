package signing

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"strings"
	"testing"
)

func TestSignKnownVector(t *testing.T) {
	payload := []byte(`{"event":"charge.success","data":{"reference":"paywave_txn_x"}}`)
	secret := "whsec_test_example"

	got := Sign(payload, secret)

	m := hmac.New(sha512.New, []byte(secret))
	m.Write(payload)
	want := hex.EncodeToString(m.Sum(nil))
	if got != want {
		t.Fatalf("Sign = %q, want %q", got, want)
	}
	if len(got) != 128 {
		t.Errorf("signature length = %d, want 128 hex chars", len(got))
	}
}

func TestVerify(t *testing.T) {
	payload := []byte(`payload`)
	sig := Sign(payload, "s3cr3t")

	if !Verify(payload, "s3cr3t", sig) {
		t.Error("valid signature rejected")
	}
	if !Verify(payload, "s3cr3t", strings.ToUpper(sig)) {
		t.Error("uppercase hex rejected")
	}
	if Verify([]byte("tampered"), "s3cr3t", sig) {
		t.Error("tampered payload accepted")
	}
	if Verify(payload, "other-secret", sig) {
		t.Error("wrong secret accepted")
	}
	for _, bad := range []string{"", "zz", strings.Repeat("ab", 32)} {
		if Verify(payload, "s3cr3t", bad) {
			t.Errorf("signature %q accepted", bad)
		}
	}
}
