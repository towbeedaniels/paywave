-- 003_card_channels.sql — card rail for charges.
--
-- transactions gets card-only fields. A card charge is a pending
-- transaction (no virtual account allocated, no provider call): it is
-- captured later by a card webhook or settlement flow (out of scope for
-- MVP). Only the last 4 digits are persisted — full PAN is validated at
-- request time then discarded (PCI-lite).

BEGIN;

ALTER TABLE transactions
    ADD COLUMN card_last4 varchar(4)
        CHECK (card_last4 IS NULL OR char_length(card_last4) = 4),
    ADD COLUMN card_expiry_month smallint
        CHECK (card_expiry_month IS NULL OR card_expiry_month BETWEEN 1 AND 12),
    ADD COLUMN card_expiry_year smallint
        CHECK (card_expiry_year IS NULL OR card_expiry_year > 1900);

COMMENT ON COLUMN transactions.card_last4 IS 'Last 4 digits of the card PAN only — full PAN never stored';
COMMENT ON COLUMN transactions.card_expiry_month IS 'Card expiry month (1-12)';
COMMENT ON COLUMN transactions.card_expiry_year IS 'Card expiry year';

COMMIT;
