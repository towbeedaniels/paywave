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
