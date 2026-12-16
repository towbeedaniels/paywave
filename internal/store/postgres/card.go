package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"paywave/internal/domain"
)

// CaptureCardChargeResult is the outcome of settling a pending card
// charge. DeliveryID is empty when the merchant has no webhook URL.
type CaptureCardChargeResult = domain.CaptureCardChargeResult

// CaptureCardCharge settles a pending card charge in one atomic
// transaction:
//
//  1. Lock the transaction owning the reference (FOR UPDATE).
//  2. Must be pending and channel == card, and belong to merchantID.
//  3. Balanced journal: Dr provider_clearing (gross) / Cr
//     merchant_payable (net) / Cr fee_income (fee when > 0).
//  4. Mark the transaction success with paid_at and fee_kobo.
//  5. Insert a pending charge.success webhook delivery if the merchant
//     has a webhook URL.
//
// The deferred ledger trigger re-checks journal balance at COMMIT.
func (r *Repository) CaptureCardCharge(
	ctx context.Context, reference, merchantID string,
) (CaptureCardChargeResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: begin: %w", err)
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
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: capture card charge %q: %w", reference, domain.ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: capture card charge %q: %w", reference, domain.ErrNotFound)
	}
	if err != nil {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: lock transaction by reference: %w", err)
	}

	// 2. Validate ownership, state, and channel.
	if txn.MerchantID != merchantID {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: capture card charge %q: %w", reference, domain.ErrNotFound)
	}
	if txn.Status != domain.TransactionPending {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: capture card charge %q: %w", reference, domain.ErrAlreadyTerminal)
	}
	if txn.Channel != domain.ChannelCard {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: capture card charge %q: %w", reference, domain.ErrNotACardCharge)
	}

	// 3. Load merchant fee rate and webhook URL before building the journal.
	var feeBps int64
	var webhookURL *string
	if err := tx.QueryRow(ctx,
		`SELECT fee_bps, webhook_url FROM merchants WHERE id = $1`, txn.MerchantID,
	).Scan(&feeBps, &webhookURL); err != nil {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: load merchant fee and webhook url: %w", err)
	}
	fee := computeFee(txn.AmountKobo, feeBps)

	// 4. Lock settlement accounts in code order.
	codes := []string{ProviderClearingCode, MerchantPayableCode(txn.MerchantID)}
	if fee > 0 {
		codes = append(codes, FeeIncomeCode)
	}
	accountIDs, err := lockAccountsByCode(ctx, tx, codes)
	if err != nil {
		return CaptureCardChargeResult{}, err
	}
	payableCode := MerchantPayableCode(txn.MerchantID)

	// 5. Balanced journal: Dr clearing (gross) / Cr payable (net) [/ Cr fee_income].
	legs := []ledgerLeg{
		{AccountID: accountIDs[ProviderClearingCode], Debit: txn.AmountKobo},
		{AccountID: accountIDs[payableCode], Credit: txn.AmountKobo - fee},
	}
	if fee > 0 {
		legs = append(legs, ledgerLeg{AccountID: accountIDs[FeeIncomeCode], Credit: fee})
	}

	journalID, err := newUUIDv4()
	if err != nil {
		return CaptureCardChargeResult{}, err
	}
	metadata, _ := json.Marshal(map[string]string{
		"channel":  string(txn.Channel),
		"captured": "card",
	})
	if err := insertJournal(ctx, tx, journalID, &txn.ID, txn.Currency, legs,
		"card_capture:"+reference, "card charge "+reference+" captured", string(metadata)); err != nil {
		return CaptureCardChargeResult{}, err
	}

	// 6. Mark the transaction success.
	paidAt := time.Now().UTC()
	if _, err := tx.Exec(ctx,
		`UPDATE transactions SET status = 'success', paid_at = $2, fee_kobo = $3 WHERE id = $1`,
		txn.ID, paidAt, fee,
	); err != nil {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: mark card charge success: %w", err)
	}
	txn.Status = domain.TransactionSuccess
	txn.PaidAt = &paidAt
	txn.FeeKobo = fee

	result := CaptureCardChargeResult{Transaction: txn}

	// 7. Outbox row for the merchant webhook (frozen payload, signed later).
	if webhookURL != nil && *webhookURL != "" {
		payload := chargeSuccessPayload(txn, paidAt)
		var deliveryID string
		if err := tx.QueryRow(ctx,
			`INSERT INTO webhook_deliveries
				(merchant_id, transaction_id, event_type, endpoint, payload)
			 VALUES ($1, $2, 'charge.success', $3, $4)
			 RETURNING id`,
			txn.MerchantID, txn.ID, *webhookURL, payload,
		).Scan(&deliveryID); err != nil {
			return CaptureCardChargeResult{}, fmt.Errorf("postgres: insert webhook delivery: %w", err)
		}
		result.DeliveryID = deliveryID
	}

	if err := tx.Commit(ctx); err != nil {
		return CaptureCardChargeResult{}, fmt.Errorf("postgres: commit card capture: %w", err)
	}
	return result, nil
}
