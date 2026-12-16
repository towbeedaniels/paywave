-- 004_refunds.md — refunds table.
--
-- A refund reverses a settled charge. The refunds table is an append-only
-- audit log; the original transaction gets a refunded_at timestamp and its
-- fee_kobo is preserved. The reversal journal (Dr merchant_payable / Cr
-- provider_clearing, reversing fee_income) is posted in the same transaction
-- as the refund row, guarded by the deferred ledger balance trigger.

BEGIN;

CREATE TABLE refunds (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    transaction_id  uuid NOT NULL REFERENCES transactions (id) ON DELETE RESTRICT,
    merchant_id     uuid NOT NULL REFERENCES merchants (id) ON DELETE RESTRICT,
    amount_kobo     bigint NOT NULL CHECK (amount_kobo > 0),
    reason          text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    -- A transaction can only be refunded once.
    CONSTRAINT refunds_one_per_transaction UNIQUE (transaction_id)
);

CREATE INDEX refunds_transaction_idx ON refunds (transaction_id);
CREATE INDEX refunds_merchant_created_idx ON refunds (merchant_id, created_at DESC);

-- A refunded transaction must have a refunded_at timestamp.
ALTER TABLE transactions
    ADD COLUMN refunded_at timestamptz;

COMMENT ON COLUMN transactions.refunded_at IS 'Set when the transaction is refunded; null otherwise';

COMMIT;
