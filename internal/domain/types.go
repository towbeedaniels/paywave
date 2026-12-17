// Package domain holds Paywave's core types. It imports no infrastructure:
// persistence types (pgx rows, redis values) never leak into this package.
package domain

import (
	"errors"
	"time"
)

// ErrNotFound is returned by repositories when a lookup matches no row.
// Callers compare with errors.Is.
var ErrNotFound = errors.New("domain: not found")

// ErrValidation marks a malformed request (HTTP 400).
var ErrValidation = errors.New("domain: invalid request")

// ErrMerchantEmailExists is returned when provisioning a merchant whose
// email is already registered (case-insensitive).
var ErrMerchantEmailExists = errors.New("domain: merchant email already exists")

// MerchantStatus is the lifecycle state of a merchant account.
type MerchantStatus string

const (
	MerchantActive    MerchantStatus = "active"
	MerchantSuspended MerchantStatus = "suspended"
)

// DefaultFeeBps is the gateway fee (basis points; 150 = 1.5%) applied
// to merchants provisioned without an explicit fee.
const DefaultFeeBps int64 = 150

// Merchant is a Paywave customer integrating to accept payments.
type Merchant struct {
	ID           string
	BusinessName string
	Email        string
	// FeeBps is the gateway fee in basis points taken at settlement.
	FeeBps     int64
	WebhookURL *string
	// WebhookSecret signs outbound webhooks. It is a credential: never log a
	// Merchant value wholesale.
	WebhookSecret *string
	Status        MerchantStatus
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// APIKeyType distinguishes sandbox from live credentials.
type APIKeyType string

const (
	APIKeyTest APIKeyType = "test"
	APIKeyLive APIKeyType = "live"
)

// KeyPrefix returns the public key prefix for the type ("sk_test_" /
// "sk_live_"), or "" for an unknown type.
func (t APIKeyType) KeyPrefix() string {
	switch t {
	case APIKeyTest:
		return "sk_test_"
	case APIKeyLive:
		return "sk_live_"
	default:
		return ""
	}
}

// APIKey is a stored merchant credential. Only the SHA-256 hash of the full
// secret key is ever persisted (KeyHash); the plaintext exists exactly once,
// in the seed CLI output that creates it.
//
// MerchantStatus is populated only by prefix lookups (which join merchants);
// it is empty on freshly created keys.
type APIKey struct {
	ID             string
	MerchantID     string
	KeyPrefix      string
	KeyHash        string
	KeyType        APIKeyType
	ExpiresAt      *time.Time
	RevokedAt      *time.Time
	LastUsedAt     *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
	MerchantStatus MerchantStatus
}

// MerchantSummary aggregates a merchant's settlement position from the
// ledger and transaction tables. All amounts are integer kobo — never floats.
type MerchantSummary struct {
	PayableBalanceKobo int64            `json:"payable_balance_kobo"`
	TotalVolumeKobo    int64            `json:"total_volume_kobo"`
	TotalFeesKobo      int64            `json:"total_fees_kobo"`
	StatusCounts       map[string]int64 `json:"status_counts"`
}
