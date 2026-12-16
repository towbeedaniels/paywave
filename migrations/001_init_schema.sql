-- 001_init_schema.sql
-- Paywave MVP schema: merchants, API keys, transactions (virtual accounts),
-- double-entry ledger, merchant webhook deliveries, inbound bank webhooks.
--
-- Conventions:
--   * All monetary values are BIGINT kobo. Never floats.
--   * Enum-like columns are TEXT + CHECK (not PG ENUM) so later migrations stay cheap.
--   * ledger_entries is the source of truth for balances — accounts have no balance column.
--   * Every journal (ledger_entries.journal_id) must balance; a deferred constraint
--     trigger enforces SUM(debits) = SUM(credits) at COMMIT time.

BEGIN;

CREATE EXTENSION IF NOT EXISTS pgcrypto;

-- ---------------------------------------------------------------------------
-- Helpers
-- ---------------------------------------------------------------------------

CREATE OR REPLACE FUNCTION paywave_set_updated_at()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$;

-- ---------------------------------------------------------------------------
-- Merchants
-- ---------------------------------------------------------------------------

CREATE TABLE merchants (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    business_name  text NOT NULL CHECK (char_length(btrim(business_name)) > 0),
    email          text NOT NULL CHECK (position('@' IN email) > 1),
    webhook_url    text CHECK (webhook_url IS NULL OR char_length(btrim(webhook_url)) > 0),
    -- Signing secret for outbound webhooks, hex(HMAC-SHA512(payload, webhook_secret)).
    -- Deliberately separate from api_keys (which are stored hashed and cannot sign).
    webhook_secret text,
    status         text NOT NULL DEFAULT 'active'
                   CHECK (status IN ('active', 'suspended')),
    metadata       jsonb NOT NULL DEFAULT '{}'::jsonb
                   CHECK (jsonb_typeof(metadata) = 'object'),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX merchants_email_lower_uidx ON merchants (lower(email));

CREATE TRIGGER merchants_set_updated_at
    BEFORE UPDATE ON merchants
    FOR EACH ROW EXECUTE FUNCTION paywave_set_updated_at();

-- ---------------------------------------------------------------------------
-- API keys (sk_test_… / sk_live_…)
-- Only the SHA-256 hash of the full key is stored (keys are 32 random bytes,
-- i.e. high-entropy, so a fast hash is correct — unlike user passwords).
-- key_prefix is the public lookup identifier: sk_test_ + first 8 chars of the secret.
-- ---------------------------------------------------------------------------

CREATE TABLE api_keys (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id  uuid NOT NULL REFERENCES merchants (id) ON DELETE RESTRICT,
    key_prefix   text NOT NULL
                 CHECK (char_length(key_prefix) >= 16),
    key_hash     text NOT NULL UNIQUE
                 CHECK (key_hash ~ '^[0-9a-f]{64}$'),
    key_type     text NOT NULL CHECK (key_type IN ('test', 'live')),
    last_used_at timestamptz,
    expires_at   timestamptz,
    revoked_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT api_keys_type_prefix_chk CHECK (
        (key_type = 'test' AND key_prefix LIKE 'sk\_test\_%' ESCAPE '\')
        OR (key_type = 'live' AND key_prefix LIKE 'sk\_live\_%' ESCAPE '\')
    ),
    CONSTRAINT api_keys_expiry_chk CHECK (
        expires_at IS NULL OR revoked_at IS NULL
    )
);

CREATE UNIQUE INDEX api_keys_merchant_prefix_uidx
    ON api_keys (merchant_id, key_prefix);
CREATE INDEX api_keys_merchant_idx ON api_keys (merchant_id);

CREATE TRIGGER api_keys_set_updated_at
    BEFORE UPDATE ON api_keys
    FOR EACH ROW EXECUTE FUNCTION paywave_set_updated_at();

-- ---------------------------------------------------------------------------
-- Ledger accounts
-- System accounts have merchant_id = NULL; merchant_payable is per-merchant.
-- `code` is the stable unique handle used by posting code.
-- ---------------------------------------------------------------------------

CREATE TABLE accounts (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id  uuid REFERENCES merchants (id) ON DELETE RESTRICT,
    account_type text NOT NULL
                 CHECK (account_type IN (
                     'merchant_payable',
                     'provider_clearing',
                     'gateway_clearing',
                     'fee_income',
                     'suspense'
                 )),
    currency     char(3) NOT NULL DEFAULT 'NGN' CHECK (char_length(btrim(currency)) = 3),
    code         text NOT NULL UNIQUE CHECK (char_length(btrim(code)) > 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT accounts_merchant_type_chk CHECK (
        (account_type = 'merchant_payable' AND merchant_id IS NOT NULL)
        OR (account_type <> 'merchant_payable' AND merchant_id IS NULL)
    )
);

CREATE INDEX accounts_merchant_idx ON accounts (merchant_id);

CREATE TRIGGER accounts_set_updated_at
    BEFORE UPDATE ON accounts
    FOR EACH ROW EXECUTE FUNCTION paywave_set_updated_at();

-- System accounts (seeded here so ledger posting never races to create them).
INSERT INTO accounts (code, merchant_id, account_type, currency) VALUES
    ('system:provider_clearing:NGN', NULL, 'provider_clearing', 'NGN'),
    ('system:gateway_clearing:NGN',  NULL, 'gateway_clearing',  'NGN'),
    ('system:fee_income:NGN',        NULL, 'fee_income',        'NGN'),
    ('system:suspense:NGN',          NULL, 'suspense',          'NGN')
ON CONFLICT (code) DO NOTHING;

-- ---------------------------------------------------------------------------
-- Transactions (charge initializations; channel = dynamic virtual account)
-- ---------------------------------------------------------------------------

CREATE TABLE transactions (
    id                        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id               uuid NOT NULL REFERENCES merchants (id) ON DELETE RESTRICT,
    -- Gateway reference returned to the merchant and used as the public lookup key.
    reference                 text NOT NULL UNIQUE
                              CHECK (char_length(btrim(reference)) > 0),
    -- Merchant-supplied reference (optional); unique per merchant when present.
    merchant_reference        text CHECK (
                                  merchant_reference IS NULL
                                  OR char_length(btrim(merchant_reference)) > 0
                              ),
    amount_kobo               bigint NOT NULL CHECK (amount_kobo > 0),
    currency                  char(3) NOT NULL DEFAULT 'NGN'
                              CHECK (char_length(btrim(currency)) = 3),
    status                    text NOT NULL DEFAULT 'pending'
                              CHECK (status IN ('pending', 'success', 'failed', 'abandoned', 'expired', 'refunded')),
    channel                   text NOT NULL DEFAULT 'virtual_account'
                              CHECK (channel IN ('virtual_account', 'card', 'bank_transfer')),
    customer_email            text CHECK (
                                  customer_email IS NULL
                                  OR position('@' IN customer_email) > 1
                              ),
    customer_name             text,
    -- Dynamic NUBAN issued by the BaaS provider for this transaction (1:1).
    virtual_account_number    text CHECK (
                                  virtual_account_number IS NULL
                                  OR char_length(btrim(virtual_account_number)) > 0
                              ),
    virtual_account_bank_name text,
    virtual_account_name      text,
    provider                  text,
    provider_reference        text,
    paid_at                   timestamptz,
    failure_reason            text,
    metadata                  jsonb NOT NULL DEFAULT '{}'::jsonb
                              CHECK (jsonb_typeof(metadata) = 'object'),
    created_at                timestamptz NOT NULL DEFAULT now(),
    updated_at                timestamptz NOT NULL DEFAULT now(),
    -- A paid transaction must carry its paid_at timestamp.
    CONSTRAINT transactions_paid_at_chk CHECK (
        (status = 'success' AND paid_at IS NOT NULL)
        OR (status <> 'success')
    )
);

CREATE UNIQUE INDEX transactions_merchant_ref_uidx
    ON transactions (merchant_id, merchant_reference)
    WHERE merchant_reference IS NOT NULL;
CREATE UNIQUE INDEX transactions_virtual_account_uidx
    ON transactions (virtual_account_number)
    WHERE virtual_account_number IS NOT NULL;
CREATE UNIQUE INDEX transactions_provider_ref_uidx
    ON transactions (provider, provider_reference)
    WHERE provider_reference IS NOT NULL;
CREATE INDEX transactions_merchant_created_idx
    ON transactions (merchant_id, created_at DESC);
CREATE INDEX transactions_status_created_idx
    ON transactions (status, created_at DESC);

CREATE TRIGGER transactions_set_updated_at
    BEFORE UPDATE ON transactions
    FOR EACH ROW EXECUTE FUNCTION paywave_set_updated_at();

COMMENT ON TABLE transactions IS
    'Charge initializations. Status transitions (pending -> success, …) are enforced '
    'in the service layer inside SELECT … FOR UPDATE transactions, one transition per charge.';

-- ---------------------------------------------------------------------------
-- Double-entry ledger (append-only)
-- Each journal_id groups the legs posted atomically in one DB transaction.
-- Exactly one of debit_kobo / credit_kobo is positive per row.
-- ---------------------------------------------------------------------------

CREATE TABLE ledger_entries (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    journal_id     uuid NOT NULL,
    transaction_id uuid REFERENCES transactions (id) ON DELETE RESTRICT,
    account_id     uuid NOT NULL REFERENCES accounts (id) ON DELETE RESTRICT,
    debit_kobo     bigint NOT NULL DEFAULT 0 CHECK (debit_kobo >= 0),
    credit_kobo    bigint NOT NULL DEFAULT 0 CHECK (credit_kobo >= 0),
    currency       char(3) NOT NULL DEFAULT 'NGN' CHECK (char_length(btrim(currency)) = 3),
    description    text,
    -- Bank/NIP session id of the credit that caused this posting. Unique per
    -- account, so re-posting the same bank credit to the same account is
    -- impossible even if the inbound-webhook dedupe is bypassed.
    external_ref   text,
    metadata       jsonb NOT NULL DEFAULT '{}'::jsonb
                   CHECK (jsonb_typeof(metadata) = 'object'),
    created_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ledger_entries_one_side_chk CHECK (
        (debit_kobo > 0 AND credit_kobo = 0)
        OR (credit_kobo > 0 AND debit_kobo = 0)
    )
);

CREATE INDEX ledger_entries_journal_idx
    ON ledger_entries (journal_id);
CREATE INDEX ledger_entries_account_created_idx
    ON ledger_entries (account_id, created_at);
CREATE INDEX ledger_entries_transaction_idx
    ON ledger_entries (transaction_id)
    WHERE transaction_id IS NOT NULL;
CREATE UNIQUE INDEX ledger_entries_external_ref_account_uidx
    ON ledger_entries (external_ref, account_id)
    WHERE external_ref IS NOT NULL;

COMMENT ON TABLE ledger_entries IS
    'Append-only double-entry journal. Balance is derived: SUM(credit_kobo) - SUM(debit_kobo) '
    'for the account. Journals must balance — see ledger_entries_journal_balanced_trg.';

-- Balance enforcement: deferred to COMMIT so legs inserted inside one service
-- transaction are checked as a whole, not row by row.
CREATE OR REPLACE FUNCTION paywave_check_journal_balanced()
RETURNS trigger
LANGUAGE plpgsql
AS $$
DECLARE
    v_debits     bigint;
    v_credits    bigint;
    v_count      bigint;
    v_currencies bigint;
BEGIN
    SELECT COALESCE(SUM(debit_kobo), 0),
           COALESCE(SUM(credit_kobo), 0),
           COUNT(*),
           COUNT(DISTINCT currency)
      INTO v_debits, v_credits, v_count, v_currencies
      FROM ledger_entries
     WHERE journal_id = NEW.journal_id;

    IF v_count < 2 THEN
        RAISE EXCEPTION 'ledger journal % must have at least two entries, has %',
            NEW.journal_id, v_count USING ERRCODE = '23514';
    END IF;
    IF v_currencies <> 1 THEN
        RAISE EXCEPTION 'ledger journal % mixes currencies', NEW.journal_id
            USING ERRCODE = '23514';
    END IF;
    IF v_debits <> v_credits OR v_debits <= 0 THEN
        RAISE EXCEPTION 'ledger journal % is unbalanced: debits % kobo != credits % kobo',
            NEW.journal_id, v_debits, v_credits USING ERRCODE = '23514';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER ledger_entries_journal_balanced_trg
    AFTER INSERT ON ledger_entries
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION paywave_check_journal_balanced();

CREATE OR REPLACE FUNCTION paywave_prevent_ledger_mutation()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'ledger_entries are append-only: % is not allowed', TG_OP
        USING ERRCODE = '42501';
END;
$$;

CREATE TRIGGER ledger_entries_immutable_trg
    BEFORE UPDATE OR DELETE ON ledger_entries
    FOR EACH ROW EXECUTE FUNCTION paywave_prevent_ledger_mutation();

-- ---------------------------------------------------------------------------
-- Outbound merchant webhook deliveries (audit log; asynq is the transport)
-- `payload` stores the exact bytes that were (and will be) sent and signed,
-- so re-marshalling can never change the bytes a merchant verifies against.
-- ---------------------------------------------------------------------------

CREATE TABLE webhook_deliveries (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id       uuid NOT NULL REFERENCES merchants (id) ON DELETE RESTRICT,
    transaction_id    uuid REFERENCES transactions (id) ON DELETE RESTRICT,
    event_type        text NOT NULL CHECK (event_type IN ('charge.success', 'charge.failed')),
    endpoint          text NOT NULL CHECK (char_length(btrim(endpoint)) > 0),
    payload           bytea NOT NULL CHECK (octet_length(payload) > 0),
    status            text NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'success', 'failed')),
    attempts          integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    last_error        text,
    last_response_code integer CHECK (
                           last_response_code IS NULL
                           OR last_response_code BETWEEN 100 AND 599
                       ),
    last_attempt_at   timestamptz,
    next_attempt_at   timestamptz,
    delivered_at      timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT webhook_deliveries_delivered_at_chk CHECK (
        (status = 'success' AND delivered_at IS NOT NULL)
        OR (status <> 'success')
    )
);

CREATE INDEX webhook_deliveries_pending_idx
    ON webhook_deliveries (next_attempt_at, created_at)
    WHERE status = 'pending';
CREATE INDEX webhook_deliveries_merchant_created_idx
    ON webhook_deliveries (merchant_id, created_at DESC);
CREATE INDEX webhook_deliveries_transaction_idx
    ON webhook_deliveries (transaction_id)
    WHERE transaction_id IS NOT NULL;

CREATE TRIGGER webhook_deliveries_set_updated_at
    BEFORE UPDATE ON webhook_deliveries
    FOR EACH ROW EXECUTE FUNCTION paywave_set_updated_at();

-- ---------------------------------------------------------------------------
-- Inbound bank (NIP) webhook events — raw, deduped audit log.
-- session_id is the provider/NIBSS unique transfer id: the first line of
-- defence against crediting the same transfer twice.
-- ---------------------------------------------------------------------------

CREATE TABLE bank_webhook_events (
    id                     uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    provider               text NOT NULL DEFAULT 'sandbox'
                           CHECK (char_length(btrim(provider)) > 0),
    session_id             text NOT NULL CHECK (char_length(btrim(session_id)) > 0),
    transaction_id         uuid REFERENCES transactions (id) ON DELETE RESTRICT,
    virtual_account_number text,
    amount_kobo            bigint CHECK (amount_kobo IS NULL OR amount_kobo > 0),
    currency               char(3) NOT NULL DEFAULT 'NGN'
                           CHECK (char_length(btrim(currency)) = 3),
    narration              text,
    raw_payload            jsonb NOT NULL CHECK (jsonb_typeof(raw_payload) = 'object'),
    signature              text,
    status                 text NOT NULL DEFAULT 'received'
                           CHECK (status IN ('received', 'processed', 'unmatched', 'mismatch')),
    processed_at           timestamptz,
    created_at             timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT bank_webhook_events_processed_at_chk CHECK (
        (status = 'processed' AND processed_at IS NOT NULL)
        OR (status <> 'processed')
    )
);

CREATE UNIQUE INDEX bank_webhook_events_provider_session_uidx
    ON bank_webhook_events (provider, session_id);
CREATE INDEX bank_webhook_events_transaction_idx
    ON bank_webhook_events (transaction_id)
    WHERE transaction_id IS NOT NULL;
CREATE INDEX bank_webhook_events_va_idx
    ON bank_webhook_events (virtual_account_number)
    WHERE virtual_account_number IS NOT NULL;
CREATE INDEX bank_webhook_events_status_created_idx
    ON bank_webhook_events (status, created_at DESC);

COMMIT;
