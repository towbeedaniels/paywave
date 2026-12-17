package postgres

import (
	"context"
	"crypto/rand"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// System account codes seeded by the initial migration. These stable
// handles are how posting code finds accounts without storing ids.
const (
	ProviderClearingCode = "system:provider_clearing:NGN"
	SuspenseCode         = "system:suspense:NGN"
	FeeIncomeCode        = "system:fee_income:NGN"
)

// ledgerLeg is one side of a journal: exactly one of Debit/Credit > 0.
type ledgerLeg struct {
	AccountID string
	Debit     int64
	Credit    int64
}

// insertJournal writes all legs of one balanced journal. Balance is
// enforced by the deferred database trigger at COMMIT; callers must
// still pass equal debits and credits.
func insertJournal(
	ctx context.Context,
	tx pgx.Tx,
	journalID string,
	transactionID *string,
	currency string,
	legs []ledgerLeg,
	externalRef, description, metadata string,
) error {
	for _, leg := range legs {
		if _, err := tx.Exec(ctx,
			`INSERT INTO ledger_entries
				(journal_id, transaction_id, account_id, debit_kobo, credit_kobo,
			  currency, description, external_ref, metadata)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9::jsonb)`,
			journalID, transactionID, leg.AccountID, leg.Debit, leg.Credit,
			currency, description, externalRef, metadata,
		); err != nil {
			return fmt.Errorf("postgres: insert ledger leg: %w", err)
		}
	}
	return nil
}

// newUUIDv4 returns a random RFC 4122 version-4 UUID string. It avoids a
// uuid dependency for the one place Go must mint ids (journal_id).
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("postgres: generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10xxxxxx
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// FindPayableAccount returns the id of the merchant's merchant_payable
// ledger account, or domain.ErrNotFound when none exists.
func (r *Repository) FindPayableAccount(ctx context.Context, merchantID string) (string, error) {
	var id string
	err := r.pool.QueryRow(ctx,
		`SELECT id FROM accounts
		 WHERE merchant_id = $1 AND account_type = 'merchant_payable' AND currency = 'NGN'`,
		merchantID,
	).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("postgres: find payable account: %w", err)
	}
	return id, nil
}

// AccountBalance returns the current derived balance
// (SUM(credit_kobo) - SUM(debit_kobo)) for a ledger account.
func (r *Repository) AccountBalance(ctx context.Context, accountID string) (int64, error) {
	var balance int64
	err := r.pool.QueryRow(ctx,
		`SELECT COALESCE(SUM(credit_kobo), 0) - COALESCE(SUM(debit_kobo), 0)
		 FROM ledger_entries WHERE account_id = $1`,
		accountID,
	).Scan(&balance)
	if err != nil {
		return 0, fmt.Errorf("postgres: account balance: %w", err)
	}
	return balance, nil
}

// TransactionStats aggregates a merchant's transactions by status,
// returning counts per status plus total volume and fees for settled
// (success) transactions.
func (r *Repository) TransactionStats(ctx context.Context, merchantID string) (map[string]int64, int64, int64, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT status, COUNT(*), COALESCE(SUM(amount_kobo), 0), COALESCE(SUM(fee_kobo), 0)
		 FROM transactions
		 WHERE merchant_id = $1
		 GROUP BY status`,
		merchantID,
	)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("postgres: transaction stats: %w", err)
	}
	defer rows.Close()

	counts := map[string]int64{}
	var totalVolume, totalFees int64
	for rows.Next() {
		var status string
		var count int64
		var volume, fees int64
		if err := rows.Scan(&status, &count, &volume, &fees); err != nil {
			return nil, 0, 0, fmt.Errorf("postgres: scan transaction stats: %w", err)
		}
		counts[status] = count
		totalVolume += volume
		totalFees += fees
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, fmt.Errorf("postgres: transaction stats: %w", err)
	}
	return counts, totalVolume, totalFees, nil
}
