-- 002_fees.sql — gateway fee engine.
--
-- merchants.fee_bps: gateway fee in basis points (150 = 1.5%), charged
-- at settlement. transactions.fee_kobo: the fee actually taken on a
-- settled charge (0 while pending/failed). The settlement journal is
-- Dr provider_clearing (gross) / Cr merchant_payable (net) /
-- Cr fee_income (fee); the deferred balance trigger still applies.

BEGIN;

ALTER TABLE merchants
    ADD COLUMN fee_bps BIGINT NOT NULL DEFAULT 150
        CHECK (fee_bps BETWEEN 0 AND 10000);

ALTER TABLE transactions
    ADD COLUMN fee_kobo BIGINT NOT NULL DEFAULT 0
        CHECK (fee_kobo >= 0 AND fee_kobo <= amount_kobo);

COMMENT ON COLUMN merchants.fee_bps IS 'Gateway fee in basis points (100 = 1%), taken from each settled charge';
COMMENT ON COLUMN transactions.fee_kobo IS 'Fee taken at settlement in kobo; 0 until the charge succeeds';

COMMIT;
