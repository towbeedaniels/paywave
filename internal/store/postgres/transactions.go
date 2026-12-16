package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"paywave/internal/domain"
)

const transactionColumns = `id, merchant_id, reference, merchant_reference,
	amount_kobo, currency, status, channel, customer_email, customer_name,
	virtual_account_number, virtual_account_bank_name, virtual_account_name,
	provider, provider_reference, paid_at, failure_reason, metadata,
	card_last4, card_expiry_month, card_expiry_year,
	refunded_at,
	created_at, updated_at, fee_kobo`

// CreatePendingCharge inserts a pending transaction. Unique violations
// are mapped to domain sentinels: ErrDuplicateMerchantReference when the
// merchant reuses a merchant_reference, ErrDuplicateVirtualAccount /
// ErrDuplicateReference otherwise.
func (r *Repository) CreatePendingCharge(ctx context.Context, params domain.CreateChargeParams) (domain.Transaction, error) {
	metadata := params.Metadata
	if len(metadata) == 0 {
		metadata = json.RawMessage(`{}`)
	}

	txn, err := scanTransaction(r.pool.QueryRow(ctx,
		`INSERT INTO transactions (
			merchant_id, reference, merchant_reference, amount_kobo, currency,
			status, channel, customer_email, customer_name,
			virtual_account_number, virtual_account_bank_name, virtual_account_name,
			provider, provider_reference, metadata,
			card_last4, card_expiry_month, card_expiry_year, refunded_at)
		 VALUES ($1, $2, $3, $4, $5, 'pending', $6, $7, $8, $9, $10, $11, $12, $13, $14::jsonb, $15, $16, $17, NULL)
		 RETURNING `+transactionColumns,
		params.MerchantID,
		params.Reference,
		params.MerchantReference,
		params.AmountKobo,
		params.Currency,
		string(params.Channel),
		params.CustomerEmail,
		params.CustomerName,
		params.VirtualAccountNumber,
		params.VirtualAccountBankName,
		params.VirtualAccountName,
		params.Provider,
		params.ProviderReference,
		string(metadata),
		params.CardLast4,
		params.CardExpiryMonth,
		params.CardExpiryYear,
	))
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: insert transaction: %w", mapUniqueViolation(err))
	}
	return txn, nil
}

// GetTransactionByReferenceForMerchant returns a transaction only if it
// belongs to the merchant — cross-merchant lookups read as not found.
func (r *Repository) GetTransactionByReferenceForMerchant(ctx context.Context, merchantID, reference string) (domain.Transaction, error) {
	txn, err := scanTransaction(r.pool.QueryRow(ctx,
		`SELECT `+transactionColumns+`
		 FROM transactions
		 WHERE merchant_id = $1 AND reference = $2`,
		merchantID, reference,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Transaction{}, fmt.Errorf("postgres: transaction %q: %w", reference, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: transaction by reference: %w", err)
	}
	return txn, nil
}

// GetTransactionByReference returns a transaction regardless of merchant;
// used by replay resolution after an idempotency record names the
// reference, and later by the bank-webhook flow.
func (r *Repository) GetTransactionByReference(ctx context.Context, reference string) (domain.Transaction, error) {
	txn, err := scanTransaction(r.pool.QueryRow(ctx,
		`SELECT `+transactionColumns+`
		 FROM transactions
		 WHERE reference = $1`,
		reference,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Transaction{}, fmt.Errorf("postgres: transaction %q: %w", reference, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: transaction by reference: %w", err)
	}
	return txn, nil
}

// ListTransactionsByMerchant returns a merchant's transactions, newest
// first, with optional limit/offset pagination.
func (r *Repository) ListTransactionsByMerchant(ctx context.Context, merchantID string, limit, offset int) ([]domain.Transaction, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT `+transactionColumns+`
		 FROM transactions
		 WHERE merchant_id = $1
		 ORDER BY created_at DESC
		 LIMIT $2 OFFSET $3`,
		merchantID, limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("postgres: list transactions: %w", err)
	}
	defer rows.Close()

	var txns []domain.Transaction
	for rows.Next() {
		txn, err := scanTransaction(rows)
		if err != nil {
			return nil, fmt.Errorf("postgres: scan transaction: %w", err)
		}
		txns = append(txns, txn)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: list transactions: %w", err)
	}
	return txns, nil
}

// mapUniqueViolation translates a Postgres 23505 into a domain sentinel
// by constraint/index name; other errors pass through untouched.
func mapUniqueViolation(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return err
	}
	switch {
	case strings.Contains(pgErr.ConstraintName, "merchant_ref"):
		return domain.ErrDuplicateMerchantReference
	case strings.Contains(pgErr.ConstraintName, "virtual_account"):
		return domain.ErrDuplicateVirtualAccount
	default:
		return domain.ErrDuplicateReference
	}
}

type transactionScanner interface {
	Scan(dest ...any) error
}

func scanTransaction(row transactionScanner) (domain.Transaction, error) {
	var t domain.Transaction
	err := row.Scan(
		&t.ID, &t.MerchantID, &t.Reference, &t.MerchantReference,
		&t.AmountKobo, &t.Currency, &t.Status, &t.Channel,
		&t.CustomerEmail, &t.CustomerName,
		&t.VirtualAccountNumber, &t.VirtualAccountBankName, &t.VirtualAccountName,
		&t.Provider, &t.ProviderReference, &t.PaidAt, &t.FailureReason, &t.Metadata,
		&t.CardLast4, &t.CardExpiryMonth, &t.CardExpiryYear,
		&t.RefundedAt,
		&t.CreatedAt, &t.UpdatedAt, &t.FeeKobo,
	)
	if err != nil {
		return domain.Transaction{}, err
	}
	return t, nil
}

// Refund posts a reversal journal and marks a settled transaction as
// refunded, in one atomic transaction:
//
//  1. Lock the transaction (FOR UPDATE) — must be success, belong to
//     merchantID, and not already refunded.
//  2. Reversal journal: Dr merchant_payable (refund amount) /
//     Cr provider_clearing, and Dr fee_income (reversed fee) /
//     Cr provider_clearing if the original charge had a fee.
//  3. Mark the transaction refunded with refunded_at.
//  4. Insert the refund row.
//
// The deferred ledger trigger enforces journal balance at COMMIT.
func (r *Repository) Refund(
	ctx context.Context, reference, merchantID string, amountKobo int64, reason *string,
) (domain.Transaction, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: begin: %w", err)
	}
	defer tx.Rollback(ctx) // no-op after a successful Commit

	// 1. Lock the transaction.
	txn, err := scanTransaction(tx.QueryRow(ctx,
		`SELECT `+transactionColumns+`
		 FROM transactions
		 WHERE reference = $1
		 FOR UPDATE`,
		reference,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Transaction{}, fmt.Errorf("postgres: refund %q: %w", reference, domain.ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
		return domain.Transaction{}, fmt.Errorf("postgres: refund %q: %w", reference, domain.ErrNotFound)
	}
	if err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: lock transaction by reference: %w", err)
	}

	// 2. Validate: must be success, belong to merchant, not already refunded.
	if txn.MerchantID != merchantID {
		return domain.Transaction{}, fmt.Errorf("postgres: refund %q: %w", reference, domain.ErrNotFound)
	}
	if txn.Status != domain.TransactionSuccess {
		return domain.Transaction{}, fmt.Errorf("postgres: refund %q: %w", reference, domain.ErrAlreadyTerminal)
	}
	if txn.RefundedAt != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: refund %q: %w", reference, domain.ErrAlreadyRefunded)
	}
	if amountKobo <= 0 || amountKobo > txn.AmountKobo {
		return domain.Transaction{}, fmt.Errorf("%w: amount_kobo must be between 1 and %d", domain.ErrValidation, txn.AmountKobo)
	}

	// 3. Lock settlement accounts in code order.
	codes := []string{MerchantPayableCode(txn.MerchantID), ProviderClearingCode}
	if txn.FeeKobo > 0 {
		codes = append(codes, FeeIncomeCode)
	}
	accountIDs, err := lockAccountsByCode(ctx, tx, codes)
	if err != nil {
		return domain.Transaction{}, err
	}
	payableCode := MerchantPayableCode(txn.MerchantID)

	// 4. Reversal journal:
	//    Dr merchant_payable (refund amount) / Cr provider_clearing
	//    [Dr fee_income (reversed fee)]
	//    The provider_clearing credit combines the refund amount and the
	//    reversed fee into one leg to avoid a duplicate
	//    (external_ref, account_id) unique violation.
	feeToReverse := txn.FeeKobo
	if feeToReverse > amountKobo {
		feeToReverse = amountKobo
	}
	clearingCredit := amountKobo + feeToReverse
	legs := []ledgerLeg{
		{AccountID: accountIDs[payableCode], Debit: amountKobo},
		{AccountID: accountIDs[ProviderClearingCode], Credit: clearingCredit},
	}
	if feeToReverse > 0 {
		legs = append(legs, ledgerLeg{AccountID: accountIDs[FeeIncomeCode], Debit: feeToReverse})
	}

	journalID, err := newUUIDv4()
	if err != nil {
		return domain.Transaction{}, err
	}
	metadata, _ := json.Marshal(map[string]string{
		"channel": string(txn.Channel),
		"refund":  "true",
	})
	if err := insertJournal(ctx, tx, journalID, &txn.ID, txn.Currency, legs,
		"refund:"+reference, "refund for "+reference, string(metadata)); err != nil {
		return domain.Transaction{}, err
	}

	// 5. Mark the transaction refunded.
	refundedAt := time.Now().UTC()
	if _, err := tx.Exec(ctx,
		`UPDATE transactions SET status = 'refunded', refunded_at = $2 WHERE id = $1`,
		txn.ID, refundedAt,
	); err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: mark transaction refunded: %w", err)
	}
	txn.Status = domain.TransactionRefunded
	txn.RefundedAt = &refundedAt

	// 6. Insert the refund row.
	var reasonText string
	if reason != nil {
		reasonText = *reason
	}
	if _, err := tx.Exec(ctx,
		`INSERT INTO refunds (transaction_id, merchant_id, amount_kobo, reason)
		 VALUES ($1, $2, $3, $4)`,
		txn.ID, txn.MerchantID, amountKobo, reasonText,
	); err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: insert refund: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Transaction{}, fmt.Errorf("postgres: commit refund: %w", err)
	}
	return txn, nil
}
