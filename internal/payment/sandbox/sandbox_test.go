package sandbox

import (
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"paywave/internal/payment"
)

func mustProvider(t *testing.T, secret string) *Provider {
	t.Helper()
	p, err := New(secret)
	if err != nil {
		t.Fatalf("New(%q): %v", secret, err)
	}
	return p
}

func validNUBAN(t *testing.T, accountNumber string) {
	t.Helper()
	if len(accountNumber) != 10 {
		t.Fatalf("account number %q: want 10 digits", accountNumber)
	}
	for _, r := range accountNumber {
		if r < '0' || r > '9' {
			t.Fatalf("account number %q: non-digit %q", accountNumber, r)
		}
	}
	serial := []byte(accountNumber[:9])
	want := nubanCheckDigit(BankCode, serial)
	if accountNumber[9] != want {
		t.Fatalf("account number %q: check digit %c, recomputed %c", accountNumber, accountNumber[9], want)
	}
}

func TestNewRequiresSecret(t *testing.T) {
	for _, secret := range []string{"", "   "} {
		if _, err := New(secret); err != ErrMissingSecret {
			t.Errorf("New(%q) err = %v, want ErrMissingSecret", secret, err)
		}
	}
}

func TestCreateDynamicVirtualAccount(t *testing.T) {
	p := mustProvider(t, "test-bank-secret")
	if p.Name() != ProviderName {
		t.Fatalf("Name() = %q, want %q", p.Name(), ProviderName)
	}

	req := payment.VirtualAccountRequest{
		Reference:         "paywave_txn_abc123",
		MerchantReference: "order-42",
		AmountKobo:        250000,
		Currency:          "NGN",
		CustomerEmail:     "ada@example.ng",
		CustomerName:      "Adaeze Obi",
	}
	va, err := p.CreateDynamicVirtualAccount(context.Background(), req)
	if err != nil {
		t.Fatalf("CreateDynamicVirtualAccount: %v", err)
	}
	validNUBAN(t, va.AccountNumber)
	if va.BankCode != BankCode || va.BankName != BankName {
		t.Errorf("bank = %q/%q, want %q/%q", va.BankCode, va.BankName, BankCode, BankName)
	}
	if va.AccountName != "Adaeze Obi" {
		t.Errorf("AccountName = %q, want customer name", va.AccountName)
	}
	if !strings.HasPrefix(va.ProviderReference, "sandbox_") || len(va.ProviderReference) != len("sandbox_")+24 {
		t.Errorf("ProviderReference = %q, want sandbox_ + 24 hex", va.ProviderReference)
	}
	if va.ExpiresAt != nil {
		t.Errorf("ExpiresAt = %v, want nil (no expiry in sandbox)", va.ExpiresAt)
	}

	// Deterministic: same reference -> same account (provider idempotency).
	again, err := p.CreateDynamicVirtualAccount(context.Background(), req)
	if err != nil {
		t.Fatalf("second CreateDynamicVirtualAccount: %v", err)
	}
	if again != va {
		t.Errorf("same reference yielded different account: %+v vs %+v", again, va)
	}

	// Different reference -> different account.
	other := req
	other.Reference = "paywave_txn_xyz789"
	vaOther, err := p.CreateDynamicVirtualAccount(context.Background(), other)
	if err != nil {
		t.Fatalf("other reference: %v", err)
	}
	if vaOther.AccountNumber == va.AccountNumber {
		t.Errorf("different references yielded same account %q", va.AccountNumber)
	}
	validNUBAN(t, vaOther.AccountNumber)

	// Blank currency defaults to NGN; blank customer name falls back.
	bare := req
	bare.Reference = "paywave_txn_bare"
	bare.Currency = ""
	bare.CustomerName = " "
	vaBare, err := p.CreateDynamicVirtualAccount(context.Background(), bare)
	if err != nil {
		t.Fatalf("bare request: %v", err)
	}
	if vaBare.AccountName == "" || vaBare.AccountName == " " {
		t.Errorf("AccountName fallback missing: %q", vaBare.AccountName)
	}
}

func TestCreateDynamicVirtualAccountValidation(t *testing.T) {
	p := mustProvider(t, "test-bank-secret")
	base := payment.VirtualAccountRequest{Reference: "ref-1", AmountKobo: 100, Currency: "NGN"}

	cases := []struct {
		name   string
		mutate func(r *payment.VirtualAccountRequest)
		want   error
	}{
		{"empty reference", func(r *payment.VirtualAccountRequest) { r.Reference = "" }, ErrEmptyReference},
		{"blank reference", func(r *payment.VirtualAccountRequest) { r.Reference = "  " }, ErrEmptyReference},
		{"zero amount", func(r *payment.VirtualAccountRequest) { r.AmountKobo = 0 }, ErrInvalidAmount},
		{"negative amount", func(r *payment.VirtualAccountRequest) { r.AmountKobo = -1 }, ErrInvalidAmount},
		{"unsupported currency", func(r *payment.VirtualAccountRequest) { r.Currency = "USD" }, ErrUnsupportedCurrency},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			tc.mutate(&req)
			if _, err := p.CreateDynamicVirtualAccount(context.Background(), req); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestSignAndVerifyPayload(t *testing.T) {
	p := mustProvider(t, "test-bank-secret")
	payload := []byte(`{"sessionId":"sess-1","amount":2500.00}`)

	sig := p.SignPayload(payload)

	// Independently recompute hex(HMAC-SHA512(payload, secret)).
	m := hmac.New(sha512.New, []byte("test-bank-secret"))
	m.Write(payload)
	want := hex.EncodeToString(m.Sum(nil))
	if sig != want {
		t.Fatalf("SignPayload = %q, want %q", sig, want)
	}

	if !p.VerifyBankWebhookSignature(payload, sig) {
		t.Error("valid signature rejected")
	}
	if !p.VerifyBankWebhookSignature(payload, strings.ToUpper(sig)) {
		t.Error("uppercase hex signature rejected")
	}
	// Tampered payload / wrong secret / malformed signatures all fail.
	if p.VerifyBankWebhookSignature([]byte(`{"sessionId":"sess-2"}`), sig) {
		t.Error("signature accepted for tampered payload")
	}
	other := mustProvider(t, "another-secret")
	if other.VerifyBankWebhookSignature(payload, sig) {
		t.Error("signature accepted under wrong secret")
	}
	for _, bad := range []string{"", "not-hex", strings.Repeat("ab", 32), sig[:len(sig)-2]} {
		if p.VerifyBankWebhookSignature(payload, bad) {
			t.Errorf("signature %q accepted, want rejection", bad)
		}
	}
}
