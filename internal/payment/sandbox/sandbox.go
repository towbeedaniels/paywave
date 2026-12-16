// Package sandbox is a mock PaymentProvider that simulates a licensed
// BaaS partner on the NIBSS NIP rail: it allocates deterministic NUBANs
// and signs bank webhooks with HMAC-SHA512 under a shared sandbox secret.
// It exists so the charge, ledger and webhook flows can be exercised
// end-to-end (and against the OpenAPI contract) before any real BaaS
// credentials are provisioned. Real adapters (Monnify, Korapay, Providus)
// implement payment.Provider separately and replace this at the
// composition root.
package sandbox

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"paywave/internal/payment"
)

// ProviderName is stored on transactions.provider for sandbox flows.
const ProviderName = "sandbox"

// Sandbox bank coordinates. The 999 code is fictional and used only so
// generated account numbers exercise the real NUBAN check-digit scheme.
const (
	BankCode = "999"
	BankName = "Paywave Sandbox Bank"
)

var (
	ErrMissingSecret       = errors.New("sandbox: bank webhook secret is required")
	ErrEmptyReference      = errors.New("sandbox: transaction reference is required")
	ErrInvalidAmount       = errors.New("sandbox: amount must be greater than zero kobo")
	ErrUnsupportedCurrency = errors.New("sandbox: only NGN is supported")
)

// Provider is the sandbox PaymentProvider. It is immutable after
// construction and safe for concurrent use.
type Provider struct {
	secret []byte
}

var _ payment.Provider = (*Provider)(nil)

// New returns a sandbox provider signing/verifying bank webhooks with
// the given shared secret (config BANK_WEBHOOK_SECRET). An empty secret
// is rejected so a misconfigured deployment fails at boot, not silently
// accepting unsigned webhooks.
func New(secret string) (*Provider, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, ErrMissingSecret
	}
	return &Provider{secret: []byte(secret)}, nil
}

// Name implements payment.Provider.
func (p *Provider) Name() string { return ProviderName }

// CreateDynamicVirtualAccount implements payment.Provider. Allocation is
// deterministic per transaction reference: the same request always
// yields the same account, mirroring the idempotency a real BaaS offers
// when a reference is re-submitted.
func (p *Provider) CreateDynamicVirtualAccount(_ context.Context, req payment.VirtualAccountRequest) (payment.VirtualAccount, error) {
	if strings.TrimSpace(req.Reference) == "" {
		return payment.VirtualAccount{}, ErrEmptyReference
	}
	if req.AmountKobo <= 0 {
		return payment.VirtualAccount{}, ErrInvalidAmount
	}
	if req.Currency != "" && !strings.EqualFold(req.Currency, "NGN") {
		return payment.VirtualAccount{}, fmt.Errorf("%w: %q", ErrUnsupportedCurrency, req.Currency)
	}

	accountName := strings.TrimSpace(req.CustomerName)
	if accountName == "" {
		accountName = "Paywave Virtual Account"
	}

	digest := sha256.Sum256([]byte("sandbox-va:" + req.Reference))
	serial := make([]byte, 9)
	for i := range serial {
		serial[i] = byte('0' + digest[i]%10)
	}
	accountNumber := string(serial) + string(nubanCheckDigit(BankCode, serial))

	return payment.VirtualAccount{
		AccountNumber:     accountNumber,
		BankCode:          BankCode,
		BankName:          BankName,
		AccountName:       accountName,
		ProviderReference: "sandbox_" + hex.EncodeToString(digest[:])[:24],
	}, nil
}

// SignPayload returns hex(HMAC-SHA512(payload, secret)) — the signature
// the sandbox bank attaches to its webhooks. Tests (and the bank-webhook
// demo flow) use it to simulate NIBSS-originated notifications.
func (p *Provider) SignPayload(payload []byte) string {
	return hex.EncodeToString(p.mac(payload))
}

// VerifyBankWebhookSignature implements payment.Provider. The provided
// hex signature is decoded and compared in constant time; malformed or
// wrong-length signatures are simply invalid.
func (p *Provider) VerifyBankWebhookSignature(payload []byte, signature string) bool {
	provided, err := hex.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(provided) != sha512Size {
		return false
	}
	return subtle.ConstantTimeCompare(provided, p.mac(payload)) == 1
}

const sha512Size = 64 // HMAC-SHA512 output length in bytes

func (p *Provider) mac(payload []byte) []byte {
	m := hmac.New(sha512.New, p.secret)
	m.Write(payload)
	return m.Sum(nil)
}

// nubanCheckDigit computes the CBN NUBAN check digit for a 9-digit
// serial under a 3-digit bank code: weights 3,7,3 repeating over
// bankCode+serial, check = (10 - sum mod 10) mod 10.
func nubanCheckDigit(bankCode string, serial []byte) byte {
	digits := make([]byte, 0, len(bankCode)+len(serial))
	for i := 0; i < len(bankCode); i++ {
		digits = append(digits, bankCode[i]-'0')
	}
	for _, d := range serial {
		digits = append(digits, d-'0')
	}
	weights := [3]int{3, 7, 3}
	sum := 0
	for i, d := range digits {
		sum += int(d) * weights[i%3]
	}
	return byte('0' + (10-(sum%10))%10)
}
