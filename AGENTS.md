# Paywave — agent instructions

Production-grade MVP payment gateway API in Go for the Nigerian market:
virtual accounts (pay-with-transfer), e-commerce charge initialization, and
HMAC-SHA512-signed merchant webhooks. Language-agnostic for merchants
(Node.js / Go / Python / PHP) via OpenAPI 3.1 + signed webhooks.

## Stack invariants (do not violate)

- **Go** (latest stable installed; pin in `go.mod`), `net/http` via `chi`, strict
  dependency injection wired only in `cmd/*/main.go`. No globals.
- **PostgreSQL + `pgx/v5`**, SQL migrations in `migrations/`.
- **All money is `BIGINT` kobo at rest and `int64` in Go. Never floats for money.**
- **Double-entry ledger:** every journal (`ledger_entries.journal_id`) must balance
  (sum debits = sum credits), enforced in the service transaction and by a deferred
  database trigger. Ledger rows are append-only.
- **Redis + `hibiken/asynq`** for webhook delivery (exponential backoff, idempotency).
- **Outbound webhooks** are signed `hex(HMAC-SHA512(rawPayload, merchant.webhook_secret))`
  in `X-Gateway-Signature`, 5s timeout, every attempt logged in `webhook_deliveries`.
- API keys (`sk_test_` / `sk_live_`) are stored only as SHA-256 hashes; plaintext
  is shown once by the seed CLI and never logged or committed.
- Build **module by module** and stop at each gate for confirmation. Do not
  scaffold later modules early.

## Layout

- `cmd/api`, `cmd/worker`, `cmd/seed` — entrypoints / composition roots
- `internal/domain` — core types, no infra imports
- `internal/handlers`, `internal/middleware`, `internal/httpx` — HTTP layer (`/v1`)
- `internal/service` — use cases (charge init, ledger posting, webhook dispatch)
- `internal/payment` — `PaymentProvider` interface; `sandbox/` mock, real BaaS later
- `internal/store/postgres`, `internal/store/redis` — persistence
- `internal/signing`, `internal/worker` — HMAC + asynq client/server
- `api/openapi.yaml` — OpenAPI 3.1 contract (later module)
- `migrations/` — numbered SQL migrations (`001_init_schema.sql`, …)

## Verification (before saying anything is done)

Run the project's verification commands and confirm they pass, in this order:

1. This file / `Makefile` targets: `make check` (once Go modules exist:
   `gofmt -l`, `go vet ./...`, `go test ./...`, `go build ./...`).
2. Until then, infrastructure proof: `make up` + `make migrate-up`, then
   `make psql` sanity queries succeed.
3. If a command cannot run (missing dependency, wrong directory, port busy),
   say why — never assume it passed. Fix failures before reporting done;
   fix one thing per pass.

## How to work

- Propose, then proceed; bring genuinely user-owned decisions with a recommendation.
- Report what was observed (command output), not what was assumed.
- Small obvious fixes in touched code: fix and mention in the same change.
- Browser testing (if ever needed): Brave Browser only, never Chrome/Chromium.
- Commit/push in this Ship Studio project: load the `opencode-team` skill first.
