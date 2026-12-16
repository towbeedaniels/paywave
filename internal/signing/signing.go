// Package signing computes the signatures merchants use to verify
// outbound Paywave webhooks: hex(HMAC-SHA512(rawPayload, secret)) in the
// X-Gateway-Signature header. Merchants in any language can reproduce
// this with their standard crypto library over the exact payload bytes.
package signing

import (
	"crypto/hmac"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"strings"
)

// Sign returns the lowercase hex HMAC-SHA512 of payload under secret.
func Sign(payload []byte, secret string) string {
	m := hmac.New(sha512.New, []byte(secret))
	m.Write(payload)
	return hex.EncodeToString(m.Sum(nil))
}

// Verify reports whether signature is a valid hex HMAC-SHA512 of payload
// under secret, compared in constant time. Malformed or wrong-length
// signatures are invalid. Provided for tests and future tooling; the
// delivery path only needs Sign.
func Verify(payload []byte, secret, signature string) bool {
	provided, err := hex.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(provided) != sha512.Size {
		return false
	}
	m := hmac.New(sha512.New, []byte(secret))
	m.Write(payload)
	return subtle.ConstantTimeCompare(provided, m.Sum(nil)) == 1
}
