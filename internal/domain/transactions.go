package domain

import (
	"encoding/json"
	"errors"
	"time"
)

// Duplicate insert sentinels, mapped from Postgres unique violations in
// the store layer so services can branch without importing pgconn codes.
var (
	ErrDuplicateReference         = errors.New("domain: transaction reference already exists")
	ErrDuplicateMerchantReference = errors.New("domain: merchant reference already exists for this merchant")
	ErrDuplicateVirtualAccount    = errors.New("domain: virtual account number already exists")
	// ErrAlreadyTerminal is returned when an operation targets a charge
	// that is no longer pending (already success/failed/abandoned/expired/refunded).
	ErrAlreadyTerminal = errors.New("domain: transaction is not pending")
	// ErrNotACardCharge is returned when an operation targets a non-card
	// charge with card-specific logic.
	ErrNotACardCharge = errors.New("domain: transaction is not a card charge")
	// ErrAlreadyRefunded is returned when a refund targets an already-refunded charge.
	ErrAlreadyRefunded = errors.New("domain: transaction already refunded")
)

// TransactionStatus is the lifecycle state of a charge.
type TransactionStatus string

const (
	TransactionPending   TransactionStatus = "pending"
	TransactionSuccess   TransactionStatus = "success"
	TransactionFailed    TransactionStatus = "failed"
	TransactionAbandoned TransactionStatus = "abandoned"
	TransactionExpired   TransactionStatus = "expired"
	TransactionRefunded  TransactionStatus = "refunded"
)

// Channel is the payment rail a transaction was initialized on.
type Channel string

const (
	ChannelVirtualAccount Channel = "virtual_account"
	ChannelCard           Channel = "card"
	ChannelBankTransfer   Channel = "bank_transfer"
)

// Transaction mirrors a row of the transactions table. AmountKobo is
// always integer kobo — never a float.
type Transaction struct {
	ID                string
	MerchantID        string
	Reference         string
	MerchantReference *string
	AmountKobo        int64
	Currency          string
	Status            TransactionStatus
	Channel           Channel
	CustomerEmail     *string
	CustomerName      *string

	VirtualAccountNumber   *string
	VirtualAccountBankName *string
	VirtualAccountName     *string
	Provider               *string
	ProviderReference      *string

	CardLast4       *string
	CardExpiryMonth *int
	CardExpiryYear  *int

	PaidAt *time.Time
	// FeeKobo is the gateway fee taken at settlement; 0 until success.
	FeeKobo       int64
	FailureReason *string
	RefundedAt    *time.Time
	Metadata      json.RawMessage
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// CreateChargeParams carries everything needed to persist a pending
// charge together with its allocated virtual account (virtual_account
// channel) or card details (card channel). It lives in the domain so the
// service and store layers share one definition.
type CreateChargeParams struct {
	MerchantID        string
	Reference         string
	MerchantReference *string
	AmountKobo        int64
	Currency          string
	Channel           Channel
	CustomerEmail     *string
	CustomerName      *string

	VirtualAccountNumber   *string
	VirtualAccountBankName *string
	VirtualAccountName     *string
	Provider               *string
	ProviderReference      *string

	CardLast4       *string
	CardExpiryMonth *int
	CardExpiryYear  *int

	Metadata json.RawMessage
}

// HasVirtualAccount reports whether a dynamic NUBAN was allocated.
func (t Transaction) HasVirtualAccount() bool {
	return t.VirtualAccountNumber != nil && *t.VirtualAccountNumber != ""
}

// HasCard reports whether the charge was initialized on the card rail.
func (t Transaction) HasCard() bool {
	return t.CardLast4 != nil && *t.CardLast4 != ""
}

// CaptureCardChargeResult is the outcome of settling a card charge.
type CaptureCardChargeResult struct {
	Transaction Transaction
	DeliveryID  string // empty when no outbound delivery is configured
}
