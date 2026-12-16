package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"paywave/internal/domain"
)

const transactionColumns = `id, merchant_id, reference, merchant_reference,
	amount_kobo, currency, status, channel, customer_email, customer_name,
	virtual_account_number, virtual_account_bank_name, virtual_account_name,
	provider, provider_reference, paid_at, failure_reason, metadata,
	card_last4, card_expiry_month, card_expiry_year,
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
			card_last4, card_expiry_month, card_expiry_year)
		 VALUES ($1, $2, $3, $4, $5, 'pending', $6, $7, $8, $9, $10, $11, $12, $13, $14::jsonb, $15, $16, $17)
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
		&t.CreatedAt, &t.UpdatedAt, &t.FeeKobo,
	)
	if err != nil {
		return domain.Transaction{}, err
	}
	return t, nil
}
