# Paywave

Production-grade MVP payment gateway API in Go for the Nigerian market —
virtual accounts (pay-with-transfer), e-commerce charge initialization, and
HMAC-SHA512-signed merchant webhooks. See `AGENTS.md` for stack invariants
and the module-by-module build order.

## Status

- [x] Step 1 — folder structure, `docker-compose.yml` (PostgreSQL + Redis),
      `Makefile`, `.env.example`, `AGENTS.md`
- [x] Step 2 — `migrations/001_init_schema.sql` (double-entry ledger schema)
- [x] Foundation module — env `config`, `slog` JSON logging + request logger,
      pgxpool/Redis wiring (fail-fast ping at boot), chi router with
      `GET /healthz` + `GET /readyz`, graceful SIGINT/SIGTERM shutdown
- [x] Auth + seed module — `internal/service` key generation (SHA-256 at
      rest, plaintext shown once), Postgres repository (merchant + payable
      account + key in one transaction), Bearer `Authenticate` middleware
      for `/v1` (mounted by the charge module), `cmd/seed` CLI
      (`make seed`, re-runs mint an extra key; `-revoke-existing` rotates)
- [x] Provider adapter — `payment.Provider` interface
      (`CreateDynamicVirtualAccount`, `VerifyBankWebhookSignature`) and the
      `sandbox` mock (deterministic NUBANs with CBN check digit,
      HMAC-SHA512 bank-webhook signing); real BaaS adapters plug in later
- [x] Charge flow — `POST /v1/charges/initialize` (Bearer auth, Redis
      `Idempotency-Key` replay protection, sandbox virtual-account
      allocation, pending transaction persisted) and
      `GET /v1/transactions/{reference}` (merchant-scoped)
- [x] Bank webhook + ledger — `POST /internal/webhooks/bank` (provider
      HMAC verification, `session_id` dedupe, atomic balanced journal
      Dr provider clearing / Cr merchant payable, mismatches to suspense,
      `charge.success` outbox row in the same transaction)
- [x] Webhook dispatcher — `cmd/worker` asynq server delivers outbound
      webhooks signed `hex(HMAC-SHA512(payload, webhook_secret))` in
      `X-Gateway-Signature` (5s timeout, every attempt logged), DB-backed
      backoff retries (30s → 6h, max 5 attempts), and a reconciler that
      enqueues due pending deliveries from the outbox
- [x] OpenAPI 3.1 contract — `api/openapi.yaml` (charges, bank webhook,
      health, merchant `charge.success` webhook callback; SDK-ready for
      Node.js / Go / Python / PHP)
- [x] Fee engine — per-merchant `fee_bps` (default 150 = 1.5%, seed flag
      `-fee-bps`); settlement journal credits merchant payable net of the
      fee and `fee_income` gross fee, `transactions.fee_kobo` persisted
      and exposed in charge/webhook payloads
- [x] Integration tests — `make integration` runs a self-contained
      end-to-end suite (throwaway DB, API + worker + merchant receiver:
      auth, idempotent replay, settlement, signed webhook + retry,
      mismatch/suspense, balanced journals); `make curl-demo` is a
      manual curl walkthrough against a running stack
- [x] Admin onboarding API — `POST /v1/admin/merchants` and
      `POST /v1/admin/merchants/{id}/api-keys` (provision merchant,
      payable account, API key, webhook secret — shown once), plus
      `GET /v1/admin/merchants/{id}` profile inspection, all behind a
      shared `ADMIN_API_KEY` Bearer credential (503 when unset so
      provisioning stays seed-CLI-only until configured); reuses the
      same repository and key generation as the seed CLI
- [x] Merchant suspend/reactivate — `PATCH /v1/admin/merchants/{id}/status`
      (active/suspended; suspended keys rejected by auth at 401; transactions
      and ledger untouched)
- [x] Card channel — `POST /v1/charges/initialize` accepts `channel: card`
      with card_number/expiry/cvv; Luhn validation, full PAN never stored
      (last4 only), pending transaction with no virtual account, no provider call
- [x] Card capture — `POST /v1/charges/{reference}/capture` settles a pending
      card charge: balanced journal (Dr clearing / Cr payable / Cr fee_income),
      success status, and `charge.success` merchant webhook delivery
- [x] Merchant self-serve — `GET /v1/me` (profile, secret omitted),
      `POST /v1/me/api-keys` (rotate key, revokes old ones), `PATCH /v1/me/webhook-url`
      (set/clear webhook URL), all behind the merchant's own Bearer API key
- [x] Transaction list — `GET /v1/transactions?limit=&offset=` returns the
      merchant's transactions newest first with pagination
- [x] Refunds — `POST /v1/charges/{reference}/refund` reverses a settled
      charge: posts the balanced reversal journal, marks the transaction
      `refunded`, and inserts a refund row. A charge can only be refunded once
- [x] CORS + dashboard endpoints — browser origins allow-listed via
      `CORS_ALLOWED_ORIGINS`; `GET /v1/me/summary` (payable balance, volume,
      fees, status counts) and `GET /v1/me/webhook-deliveries` power the UI
- [x] Merchant dashboard frontend — Next.js app in `frontend/` (connect with
      an `sk_test_` key, overview, transactions + detail with capture/refund,
      create charge, webhook deliveries, settings/key rotation), plus dev-only
      demo tools: a signature-verifying local webhook receiver and a bank
      credit simulator

## Run it (infrastructure)

```sh
cp .env.example .env   # optional; defaults work out of the box
make up                # postgres:5432, redis:6379 (override POSTGRES_PORT / REDIS_PORT if busy)
make migrate-up        # apply migrations/001_init_schema.sql
make ps                # container status
make migrate-status    # list tables
make down              # stop (data kept in volumes)
```

If host ports 5432/6379 are already taken (e.g. a local Postgres/Redis):

```sh
make up POSTGRES_PORT=5433 REDIS_PORT=6380
```

> This machine: host 5432 is a Homebrew `postgresql@18` and 6379 an
> SSH-tunneled Redis, so the stack runs remapped and the API must be pointed
> at the same ports:
>
> ```sh
> make up POSTGRES_PORT=5433 REDIS_PORT=6380
> DATABASE_URL=postgres://paywave:paywave@localhost:5433/paywave?sslmode=disable \
> REDIS_ADDR=localhost:6380 BANK_WEBHOOK_SECRET=change-me-local-sandbox-secret \
> ADMIN_API_KEY=change-me-local-admin-key \
> make run-api
> DATABASE_URL=postgres://paywave:paywave@localhost:5433/paywave?sslmode=disable make seed
> curl localhost:8080/healthz localhost:8080/readyz
> ```

Provision a merchant through the admin API (replace secrets):

```sh
API_KEY="sk_test_..."   # from make seed
ADMIN_KEY="change-me-local-admin-key"

curl -s -X POST localhost:8080/v1/admin/merchants \
  -H "Authorization: Bearer $ADMIN_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"business_name":"Ada Ventures Ltd","email":"ops@adaventures.example.ng","webhook_url":"https://adaventures.example.ng/webhooks/paywave","fee_bps":150,"key_type":"test"}'

# Response shows api_key and webhook_secret ONCE — save them now.
# GET profile (never returns the secret):
curl -s -H "Authorization: Bearer $ADMIN_KEY" localhost:8080/v1/admin/merchants/<merchant_id>

# Issue an additional key (revoke_existing rotates all others):
curl -s -X POST localhost:8080/v1/admin/merchants/<merchant_id>/api-keys \
  -H "Authorization: Bearer $ADMIN_KEY" \
  -d '{"key_type":"test","revoke_existing":false}'

# Suspend a merchant (its keys stop authenticating; transactions/ledger untouched):
curl -s -X PATCH localhost:8080/v1/admin/merchants/<merchant_id>/status \
  -H "Authorization: Bearer $ADMIN_KEY" -d '{"status":"suspended"}'

# Reactivate:
curl -s -X PATCH localhost:8080/v1/admin/merchants/<merchant_id>/status \
  -H "Authorization: Bearer $ADMIN_KEY" -d '{"status":"active"}'
```

## Merchant dashboard (frontend/)

A Next.js + TypeScript + Tailwind app lives in `frontend/`. It is a demo
merchant dashboard, not a login system: you paste a test API key
(`sk_test_...`) on the connect screen and it is kept in browser
`sessionStorage` only. Live keys are blocked in this demo UI, and the
`ADMIN_API_KEY` must never be entered in a browser.

```sh
cd frontend
cp .env.local.example .env.local   # set DEMO_WEBHOOK_SECRET (see below)
npm install                        # first time only
make web-dev                       # or: npm run dev  (http://localhost:3000)
make web-check                     # lint + typecheck + production build
```

Full local loop (this machine's remapped infra ports):

```sh
# 1. API + worker (from repo root, env per the machine note above), then seed
#    a merchant whose webhook URL is the dashboard's local receiver:
DATABASE_URL=postgres://paywave:paywave@localhost:5433/paywave?sslmode=disable \
REDIS_ADDR=localhost:6380 \
  make seed SEED_ARGS="-email demo@example.ng -webhook-url http://127.0.0.1:3000/api/webhooks/paywave"
#    -> note the printed sk_test_ key and whsec_ webhook secret (shown once)

# 2. Frontend with the merchant webhook secret as the receiver's verify key
#    (server-side only; never NEXT_PUBLIC_):
cd frontend
DEMO_WEBHOOK_SECRET=whsec_test_... NEXT_PUBLIC_DEMO_TOOLS=1 npm run dev
```

Then open http://localhost:3000, connect with the `sk_test_` key, create a
virtual-account charge, use **Bank Simulator** (paste the API's
`BANK_WEBHOOK_SECRET`) to send the exact-amount credit, and watch the charge
settle, the **Receiver Demo** show the signature-valid `charge.success`, and
the **Webhooks** page record the delivery. Demo receiver events are kept in
memory only; the simulator and receiver viewer are dev-only
(`NEXT_PUBLIC_DEMO_TOOLS=1`).

All monetary values are stored as `BIGINT` **kobo** — never floats.
