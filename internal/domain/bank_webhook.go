package domain

import "encoding/json"

// BankCreditStatus describes the outcome of processing one inbound bank
// credit. Every outcome is acknowledged with HTTP 200 by the handler so
// the bank stops retrying; the status distinguishes money movement from
// bookkeeping-only outcomes.
type BankCreditStatus string

const (
	BankCreditProcessed   BankCreditStatus = "processed"    // matched a pending charge; ledger posted, charge succeeded
	BankCreditDuplicate   BankCreditStatus = "duplicate"    // session_id seen before; nothing re-posted
	BankCreditUnmatched   BankCreditStatus = "unmatched"    // no transaction owns this virtual account
	BankCreditMismatch    BankCreditStatus = "mismatch"     // amount differs from the pending charge; funds held in suspense
	BankCreditAlreadyPaid BankCreditStatus = "already_paid" // charge already terminal; funds held in suspense
)

// BankCreditResult is the outcome of ProcessBankCredit.
type BankCreditResult struct {
	Status       BankCreditStatus
	Reference    string // gateway transaction reference, when one matched
	ExpectedKobo int64  // charge amount, when a transaction matched
	ReceivedKobo int64  // amount on the bank credit
	DeliveryID   string // outbound webhook delivery id, when one was created
}

// ProcessBankCreditParams carries one verified inbound bank credit plus
// its raw payload for the audit log.
type ProcessBankCreditParams struct {
	Provider             string
	SessionID            string
	VirtualAccountNumber string
	AmountKobo           int64
	Currency             string
	Narration            string
	Signature            string
	RawPayload           json.RawMessage
}
