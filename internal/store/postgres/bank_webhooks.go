package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"paywave/internal/domain"
)

// ProcessBankCredit posts one verified bank credit in a single database
// transaction:
//
//  1. record the event (session_id unique — a replay is a no-op duplicate)
//  2. lock the transaction owning the virtual account (FOR UPDATE)
//  3. exact amount + still pending → balanced journal
//     Dr provider_clearing (gross) / Cr merchant_payable (net) /
//     Cr fee_income (fee when > 0), mark the charge success with its
//     fee_kobo, and insert the pending merchant webhook delivery
//  4. amount mismatch or already-terminal charge → journal
//     Dr provider_clearing / Cr suspense; the charge is untouched
//  5. unknown virtual account → event marked unmatched, no posting
//
// The deferred ledger trigger re-checks journal balance at COMMIT, so a
// buggy caller cannot persist an unbalanced journal.
func (r *Repository) ProcessBankCredit(ctx context.Context, params domain.ProcessBankCreditParams) (domain.BankCreditResult, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: begin: %w", err)
	}
	defer tx.Rollback(ctx) // no-op after a successful Commit

	// 1. Dedupe by (provider, session_id).
	var eventID string
	err = tx.QueryRow(ctx,
		`INSERT INTO bank_webhook_events
			(provider, session_id, virtual_account_number, amount_kobo, currency,
			 narration, raw_payload, signature)
		 VALUES ($1, $2, $3, $4, $5, $6, $7::jsonb, $8)
		 ON CONFLICT (provider, session_id) DO NOTHING
		 RETURNING id`,
		params.Provider, params.SessionID, params.VirtualAccountNumber,
		params.AmountKobo, params.Currency, nullableText(params.Narration),
		string(params.RawPayload), nullableText(params.Signature),
	).Scan(&eventID)
	if errors.Is(err, pgx.ErrNoRows) {
		// Already recorded: report the original outcome's reference.
		result, err := r.duplicateResult(ctx, tx, params)
		if err != nil {
			return domain.BankCreditResult{}, err
		}
		return result, nil
	}
	if err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: insert bank webhook event: %w", err)
	}

	// 2. Lock the owning transaction.
	txn, err := scanTransaction(tx.QueryRow(ctx,
		`SELECT `+transactionColumns+`
		 FROM transactions
		 WHERE virtual_account_number = $1
		 FOR UPDATE`,
		params.VirtualAccountNumber,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := tx.Exec(ctx,
			`UPDATE bank_webhook_events SET status = 'unmatched' WHERE id = $1`, eventID,
		); err != nil {
			return domain.BankCreditResult{}, fmt.Errorf("postgres: mark event unmatched: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.BankCreditResult{}, fmt.Errorf("postgres: commit unmatched credit: %w", err)
		}
		return domain.BankCreditResult{
			Status:       domain.BankCreditUnmatched,
			ReceivedKobo: params.AmountKobo,
		}, nil
	}
	if err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: lock transaction by virtual account: %w", err)
	}

	result := domain.BankCreditResult{
		Reference:    txn.Reference,
		ExpectedKobo: txn.AmountKobo,
		ReceivedKobo: params.AmountKobo,
	}

	isExactPending := txn.Status == domain.TransactionPending && params.AmountKobo == txn.AmountKobo

	// 3/4. Lock the accounts this posting touches (deterministic order
	// by code avoids lock-ordering deadlocks between credits). The
	// settlement path additionally needs the merchant's fee rate and
	// webhook URL before the journal can be built.
	var accountIDs map[string]string
	var legs []ledgerLeg
	var webhookURL *string
	if isExactPending {
		var feeBps int64
		if err := tx.QueryRow(ctx,
			`SELECT fee_bps, webhook_url FROM merchants WHERE id = $1`, txn.MerchantID,
		).Scan(&feeBps, &webhookURL); err != nil {
			return domain.BankCreditResult{}, fmt.Errorf("postgres: load merchant fee and webhook url: %w", err)
		}
		fee := computeFee(params.AmountKobo, feeBps)
		txn.FeeKobo = fee
		payableCode := MerchantPayableCode(txn.MerchantID)
		codes := []string{ProviderClearingCode, payableCode}
		if fee > 0 {
			codes = append(codes, FeeIncomeCode)
		}
		accountIDs, err = lockAccountsByCode(ctx, tx, codes)
		if err != nil {
			return domain.BankCreditResult{}, err
		}
		legs = []ledgerLeg{
			{AccountID: accountIDs[ProviderClearingCode], Debit: params.AmountKobo},
			{AccountID: accountIDs[payableCode], Credit: params.AmountKobo - fee},
		}
		if fee > 0 {
			legs = append(legs, ledgerLeg{AccountID: accountIDs[FeeIncomeCode], Credit: fee})
		}
	} else {
		accountIDs, err = lockAccountsByCode(ctx, tx, []string{ProviderClearingCode, SuspenseCode})
		if err != nil {
			return domain.BankCreditResult{}, err
		}
		legs = []ledgerLeg{
			{AccountID: accountIDs[ProviderClearingCode], Debit: params.AmountKobo},
			{AccountID: accountIDs[SuspenseCode], Credit: params.AmountKobo},
		}
	}

	journalID, err := newUUIDv4()
	if err != nil {
		return domain.BankCreditResult{}, err
	}
	metadata, _ := json.Marshal(map[string]string{
		"provider":   params.Provider,
		"session_id": params.SessionID,
	})
	description := "bank credit " + params.SessionID
	if isExactPending {
		description = "charge " + txn.Reference + " paid via virtual account"
	}
	externalRef := "bank_credit:" + params.SessionID
	if err := insertJournal(ctx, tx, journalID, &txn.ID, params.Currency, legs, externalRef, description, string(metadata)); err != nil {
		return domain.BankCreditResult{}, err
	}

	// 5. Branch bookkeeping.
	if !isExactPending {
		if _, err := tx.Exec(ctx,
			`UPDATE bank_webhook_events
			 SET status = 'mismatch', transaction_id = $2
			 WHERE id = $1`,
			eventID, txn.ID,
		); err != nil {
			return domain.BankCreditResult{}, fmt.Errorf("postgres: mark event mismatch: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return domain.BankCreditResult{}, fmt.Errorf("postgres: commit mismatched credit: %w", err)
		}
		if txn.Status == domain.TransactionPending {
			result.Status = domain.BankCreditMismatch
		} else {
			result.Status = domain.BankCreditAlreadyPaid
		}
		return result, nil
	}

	paidAt := time.Now().UTC()
	if _, err := tx.Exec(ctx,
		`UPDATE transactions SET status = 'success', paid_at = $2, fee_kobo = $3 WHERE id = $1`,
		txn.ID, paidAt, txn.FeeKobo,
	); err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: mark transaction success: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`UPDATE bank_webhook_events
		 SET status = 'processed', processed_at = $2, transaction_id = $3
		 WHERE id = $1`,
		eventID, paidAt, txn.ID,
	); err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: mark event processed: %w", err)
	}

	// Outbox row in the same transaction: the webhook payload bytes are
	// frozen here and signed verbatim by the dispatcher later. Merchants
	// without a webhook URL get no delivery (endpoint is NOT NULL).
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
			return domain.BankCreditResult{}, fmt.Errorf("postgres: insert webhook delivery: %w", err)
		}
		result.DeliveryID = deliveryID
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: commit processed credit: %w", err)
	}
	result.Status = domain.BankCreditProcessed
	return result, nil
}

// duplicateResult resolves the reference for an already-recorded session
// so the duplicate acknowledgement can name the original charge.
func (r *Repository) duplicateResult(ctx context.Context, tx pgx.Tx, params domain.ProcessBankCreditParams) (domain.BankCreditResult, error) {
	var reference *string
	err := tx.QueryRow(ctx,
		`SELECT t.reference
		 FROM bank_webhook_events e
		 LEFT JOIN transactions t ON t.id = e.transaction_id
		 WHERE e.provider = $1 AND e.session_id = $2`,
		params.Provider, params.SessionID,
	).Scan(&reference)
	if err != nil {
		return domain.BankCreditResult{}, fmt.Errorf("postgres: lookup duplicate session: %w", err)
	}
	result := domain.BankCreditResult{
		Status:       domain.BankCreditDuplicate,
		ReceivedKobo: params.AmountKobo,
	}
	if reference != nil {
		result.Reference = *reference
	}
	// Best-effort rollback of the read transaction is fine (deferred).
	return result, nil
}

// lockAccountsByCode locks accounts in code order and returns id by code.
func lockAccountsByCode(ctx context.Context, tx pgx.Tx, codes []string) (map[string]string, error) {
	rows, err := tx.Query(ctx,
		`SELECT code, id FROM accounts WHERE code = ANY($1) ORDER BY code FOR UPDATE`,
		codes,
	)
	if err != nil {
		return nil, fmt.Errorf("postgres: lock accounts: %w", err)
	}
	defer rows.Close()

	ids := make(map[string]string, len(codes))
	for rows.Next() {
		var code, id string
		if err := rows.Scan(&code, &id); err != nil {
			return nil, fmt.Errorf("postgres: scan account lock: %w", err)
		}
		ids[code] = id
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("postgres: lock accounts: %w", err)
	}
	for _, code := range codes {
		if _, ok := ids[code]; !ok {
			return nil, fmt.Errorf("postgres: account %q not found", code)
		}
	}
	return ids, nil
}

// chargeSuccessPayload builds the exact bytes stored and later signed
// for a charge.success delivery.
func chargeSuccessPayload(txn domain.Transaction, paidAt time.Time) []byte {
	var merchantReference, customerEmail *string
	merchantReference = txn.MerchantReference
	customerEmail = txn.CustomerEmail
	payload := struct {
		Event string `json:"event"`
		Data  struct {
			Reference         string  `json:"reference"`
			MerchantReference *string `json:"merchant_reference"`
			AmountKobo        int64   `json:"amount_kobo"`
			FeeKobo           int64   `json:"fee_kobo"`
			Currency          string  `json:"currency"`
			Status            string  `json:"status"`
			Channel           string  `json:"channel"`
			CustomerEmail     *string `json:"customer_email"`
			PaidAt            string  `json:"paid_at"`
		} `json:"data"`
	}{Event: "charge.success"}
	payload.Data.Reference = txn.Reference
	payload.Data.MerchantReference = merchantReference
	payload.Data.AmountKobo = txn.AmountKobo
	payload.Data.FeeKobo = txn.FeeKobo
	payload.Data.Currency = txn.Currency
	payload.Data.Status = "success"
	payload.Data.Channel = string(txn.Channel)
	payload.Data.CustomerEmail = customerEmail
	payload.Data.PaidAt = paidAt.Format(time.RFC3339)
	raw, _ := json.Marshal(payload)
	return raw
}

// computeFee returns the gateway fee in kobo for a gross amount:
// floor(amount * bps / 10000), clamped to [0, amount]. The remainder
// (rounding residue) stays with the merchant. feeBps is bounded by
// the merchants.fee_bps CHECK (0..10000), so the product cannot
// overflow for realistic kobo amounts (well under 9e14).
func computeFee(amountKobo, feeBps int64) int64 {
	if amountKobo <= 0 || feeBps <= 0 {
		return 0
	}
	fee := amountKobo * feeBps / 10000
	if fee > amountKobo {
		return amountKobo
	}
	return fee
}
