#!/bin/sh
# Paywave curl demo: initialize a charge, simulate the bank credit to
# its virtual account, and read the transaction back.
#
# Prerequisites: API (and worker) running, e.g.
#   make up && make seed            # note the printed sk_test_ key
#   BANK_WEBHOOK_SECRET=change-me-local-sandbox-secret make run-api
# Usage:
#   PAYWAVE_API_KEY=sk_test_... sh scripts/curl_demo.sh
set -eu

API_BASE="${API_BASE:-http://localhost:8080}"
KEY="${PAYWAVE_API_KEY:?set PAYWAVE_API_KEY (from make seed output)}"
SECRET="${BANK_WEBHOOK_SECRET:-change-me-local-sandbox-secret}"

echo "== initialize charge =="
INIT=$(curl -sS -X POST "$API_BASE/v1/charges/initialize" \
  -H "Authorization: Bearer $KEY" \
  -H "Idempotency-Key: curl-demo-1" \
  -H 'Content-Type: application/json' \
  -d '{"amount_kobo":250000,"currency":"NGN","customer_email":"ada@example.ng","merchant_reference":"curl-demo-order"}')
echo "$INIT"
VA=$(printf '%s' "$INIT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["virtual_account"]["account_number"])')
REF=$(printf '%s' "$INIT" | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["reference"])')
echo "virtual account: $VA   reference: $REF"

echo "== simulate bank credit (exact amount) =="
PAYLOAD="{\"session_id\":\"curl-demo-session-1\",\"virtual_account_number\":\"$VA\",\"amount_kobo\":250000,\"currency\":\"NGN\"}"
SIG=$(printf '%s' "$PAYLOAD" | openssl dgst -sha512 -hmac "$SECRET" -hex | awk '{print $NF}')
curl -sS -X POST "$API_BASE/internal/webhooks/bank" \
  -H 'Content-Type: application/json' -H "X-Bank-Signature: $SIG" \
  -d "$PAYLOAD"
echo

echo "== fetch transaction (expect status=success) =="
curl -sS "$API_BASE/v1/transactions/$REF" -H "Authorization: Bearer $KEY"
echo
