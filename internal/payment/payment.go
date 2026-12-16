// Package payment defines the boundary to external bank/BaaS providers
// that issue virtual accounts and originate bank (NIP) credits. Concrete
// providers live in subpackages (sandbox now; Monnify/Korapay/Providus
// adapters later) and are selected at the composition root.
package payment

import (
	"context"
	"time"
)

// VirtualAccountRequest describes a dynamic virtual account to allocate
// for one pending transaction. Reference is the gateway transaction
// reference and is the idempotency anchor on the provider side.
type VirtualAccountRequest struct {
	Reference         string
	MerchantReference string
	AmountKobo        int64
	Currency          string
	CustomerEmail     string
	CustomerName      string
}

// VirtualAccount is a provider-allocated NUBAN together with the bank it
// was allocated at. ExpiresAt is nil when the provider imposes no expiry.
type VirtualAccount struct {
	AccountNumber     string
	BankCode          string
	BankName          string
	AccountName       string
	ProviderReference string
	ExpiresAt         *time.Time
}

// Provider abstracts a bank/BaaS integration. Implementations must be
// safe for concurrent use.
type Provider interface {
	// Name identifies the provider (e.g. "sandbox"); stored on
	// transactions.provider for audit.
	Name() string

	// CreateDynamicVirtualAccount allocates a one-to-one virtual
	// account for a single transaction.
	CreateDynamicVirtualAccount(ctx context.Context, req VirtualAccountRequest) (VirtualAccount, error)

	// VerifyBankWebhookSignature reports whether signature is a valid
	// signature over the raw webhook payload bytes.
	VerifyBankWebhookSignature(payload []byte, signature string) bool
}
