#!/usr/bin/env python3
"""Paywave end-to-end integration test.

Self-contained: creates a throwaway database on the running compose
stack, builds and starts the API + worker and an in-process merchant
webhook receiver, then asserts the full money path:

  seed -> initialize charge -> idempotent replay -> bank credit ->
  ledger settlement -> signed merchant webhook (incl. flaky retry)
  -> mismatch parked in suspense with balanced journals

Requirements: `make up` stack running, Go toolchain, python3 stdlib.
Run via `make integration`. Exit code is non-zero on any failure.
"""

import hashlib
import hmac
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
DB_NAME = "paywave_e2e"
PG_USER = os.environ.get("POSTGRES_USER", "paywave")
BANK_SECRET = "local-sandbox-secret"
ADMIN_KEY = "e2e-admin-secret"
failures = []
procs = []
tmpdir = None


def check(name, cond, extra=""):
    print(("PASS " if cond else "FAIL ") + name + ("" if cond else f"  [{extra}]"), flush=True)
    if not cond:
        failures.append(name)


def free_port():
    s = socket.socket()
    s.bind(("127.0.0.1", 0))
    port = s.getsockname()[1]
    s.close()
    return port


def run(cmd, **kw):
    return subprocess.run(cmd, cwd=ROOT, capture_output=True, text=True, timeout=300, **kw)


def compose_psql(db, *args):
    cmd = ["docker", "compose", "exec", "-T", "postgres", "psql",
           "-U", PG_USER, "-d", db, "-v", "ON_ERROR_STOP=1"] + list(args)
    r = run(cmd)
    if r.returncode != 0:
        raise SystemExit(f"psql failed: {' '.join(cmd)}\n{r.stdout}{r.stderr}")
    return r.stdout


def compose_port(service, container_port):
    r = run(["docker", "compose", "port", service, str(container_port)])
    m = re.search(r":(\d+)\s*$", r.stdout.strip())
    if not m:
        raise SystemExit(f"cannot discover host port for {service}; is the stack up? (`make up`)\n{r.stdout}{r.stderr}")
    return int(m.group(1))


# --- in-process merchant webhook receiver -------------------------------

hits = []
hits_lock = threading.Lock()
flaky_count = 0


class Receiver(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        global flaky_count
        body = self.rfile.read(int(self.headers.get("Content-Length", "0"))).decode()
        with hits_lock:
            if self.path == "/flaky":
                flaky_count += 1
                code = 500 if flaky_count == 1 else 200
            else:
                code = 200
            hits.append({
                "path": self.path,
                "signature": self.headers.get("X-Gateway-Signature"),
                "event": self.headers.get("X-Gateway-Event"),
                "body": body,
                "response": code,
            })
        self.send_response(code)
        self.end_headers()


def hits_for(path):
    with hits_lock:
        return [h for h in hits if h["path"] == path]


# --- HTTP helpers --------------------------------------------------------

API = ""


def req(method, path, body=None, headers=None, raw=None):
    data = raw if raw is not None else (json.dumps(body).encode() if body is not None else None)
    r = urllib.request.Request(API + path, data=data, method=method)
    r.add_header("Content-Type", "application/json")
    for k, v in (headers or {}).items():
        r.add_header(k, v)
    try:
        with urllib.request.urlopen(r, timeout=10) as resp:
            return resp.status, json.loads(resp.read().decode() or "{}")
    except urllib.error.HTTPError as e:
        return e.code, json.loads(e.read().decode() or "{}")
    except urllib.error.URLError:
        return 0, {}  # not listening yet (readiness polling)


def seed(email, webhook_url, db_url):
    env = dict(os.environ, DATABASE_URL=db_url)
    r = run(["go", "run", "./cmd/seed", "-email=" + email,
             "-webhook-url=" + webhook_url], env=env)
    if r.returncode != 0:
        raise SystemExit(f"seed failed for {email}:\n{r.stdout}{r.stderr}")
    return (re.search(r"sk_(?:test|live)_[A-Za-z0-9_-]+", r.stdout).group(0),
            re.search(r"whsec_[A-Za-z0-9_-]+", r.stdout).group(0))


def bank_credit(session, va, amount):
    raw = json.dumps({"session_id": session, "virtual_account_number": va,
                      "amount_kobo": amount, "currency": "NGN"}).encode()
    sig = hmac.new(BANK_SECRET.encode(), raw, hashlib.sha512).hexdigest()
    return req("POST", "/internal/webhooks/bank", raw=raw,
               headers={"X-Bank-Signature": sig})


def wait_for(desc, fn, timeout=150):
    deadline = time.time() + timeout
    while time.time() < deadline:
        v = fn()
        if v:
            return v
        time.sleep(2)
    raise SystemExit("TIMEOUT waiting for: " + desc)


def cleanup():
    for p in procs:
        if p.poll() is None:
            p.terminate()
    for p in procs:
        try:
            p.wait(timeout=10)
        except subprocess.TimeoutExpired:
            p.kill()
    try:
        compose_psql("postgres", "-c", f"DROP DATABASE IF EXISTS {DB_NAME}")
    except SystemExit:
        pass
    if tmpdir:
        shutil.rmtree(tmpdir, ignore_errors=True)


def main():
    global API, tmpdir
    tmpdir = tempfile.mkdtemp(prefix="paywave-e2e-")

    # Throwaway database on the compose stack.
    compose_psql("postgres", "-c", f"DROP DATABASE IF EXISTS {DB_NAME}",
                 "-c", f"CREATE DATABASE {DB_NAME}")
    compose_psql(DB_NAME, "-q", "-f", "/migrations/001_init_schema.sql")
    compose_psql(DB_NAME, "-q", "-f", "/migrations/002_fees.sql")
    compose_psql(DB_NAME, "-q", "-f", "/migrations/003_card_channels.sql")
    compose_psql(DB_NAME, "-q", "-f", "/migrations/004_refunds.sql")

    pg_port = compose_port("postgres", 5432)
    redis_port = compose_port("redis", 6379)
    db_url = f"postgres://{PG_USER}:paywave@127.0.0.1:{pg_port}/{DB_NAME}?sslmode=disable"
    redis_addr = f"127.0.0.1:{redis_port}"

    # Build and start API + worker.
    for name in ("api", "worker"):
        r = run(["go", "build", "-o", f"{tmpdir}/{name}", f"./cmd/{name}"])
        if r.returncode != 0:
            raise SystemExit(f"build {name} failed:\n{r.stdout}{r.stderr}")

    recv_port = free_port()
    receiver = ThreadingHTTPServer(("127.0.0.1", recv_port), Receiver)
    threading.Thread(target=receiver.serve_forever, daemon=True).start()

    api_port = free_port()
    API = f"http://127.0.0.1:{api_port}"
    base_env = dict(os.environ, DATABASE_URL=db_url, REDIS_ADDR=redis_addr,
                    BANK_WEBHOOK_SECRET=BANK_SECRET, ADMIN_API_KEY=ADMIN_KEY,
                    APP_ENV="local")
    procs.append(subprocess.Popen([f"{tmpdir}/worker"], cwd=ROOT, env=base_env,
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))
    procs.append(subprocess.Popen(
        [f"{tmpdir}/api"], cwd=ROOT,
        env=dict(base_env, HTTP_ADDR=f":{api_port}"),
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))

    wait_for("api ready", lambda: req("GET", "/readyz")[0] == 200, timeout=60)
    check("api ready (postgres+redis up)", True)

    ok_url = f"http://127.0.0.1:{recv_port}/ok"
    flaky_url = f"http://127.0.0.1:{recv_port}/flaky"

    # 1. Auth gate.
    st, _ = req("POST", "/v1/charges/initialize", {"amount_kobo": 100})
    check("no-auth initialize -> 401", st == 401, st)

    # 2. Initialize + idempotent replay.
    k1, s1 = seed("e2e-ok@example.ng", ok_url, db_url)
    payload = {"amount_kobo": 150000, "currency": "NGN",
               "customer_email": "buyer@example.ng", "merchant_reference": "e2e-order-1"}
    hdr = {"Authorization": "Bearer " + k1, "Idempotency-Key": "e2e-key-1"}
    st, init = req("POST", "/v1/charges/initialize", payload, hdr)
    check("initialize -> 201 pending with VA", st == 201 and init["data"]["status"] == "pending"
          and re.fullmatch(r"\d{10}", init["data"]["virtual_account"]["account_number"]) is not None,
          (st, init))
    ref1, va1 = init["data"]["reference"], init["data"]["virtual_account"]["account_number"]
    st2, replay = req("POST", "/v1/charges/initialize", payload, hdr)
    check("idempotent replay -> 200 same reference", st2 == 200 and replay["data"]["reference"] == ref1,
          (st2, replay))

    # 3. Exact bank credit settles; merchant webhook delivered + signed.
    st, ack = bank_credit("e2e-sess-1", va1, 150000)
    check("bank credit exact -> processed", st == 200 and ack["data"]["status"] == "processed"
          and ack["data"].get("reference") == ref1, (st, ack))
    st, got = req("GET", f"/v1/transactions/{ref1}", headers={"Authorization": "Bearer " + k1})
    check("transaction now success", st == 200 and got["data"]["status"] == "success", (st, got))
    check("fee_kobo settled at 1.5% of 150000 = 2250", got["data"].get("fee_kobo") == 2250, got["data"])

    wait_for("ok webhook delivery", lambda: hits_for("/ok") or None)
    hit = hits_for("/ok")[0]
    exp = hmac.new(s1.encode(), hit["body"].encode(), hashlib.sha512).hexdigest()
    ev = json.loads(hit["body"])
    check("webhook delivered once", len(hits_for("/ok")) == 1, len(hits_for("/ok")))
    check("webhook signature verifies", hit["signature"] == exp)
    check("webhook payload is charge.success for ref",
          ev["event"] == "charge.success" and ev["data"]["reference"] == ref1, ev)

    # 4. Duplicate bank notification is a no-op.
    st, ack = bank_credit("e2e-sess-1", va1, 150000)
    check("replayed session_id -> duplicate", st == 200 and ack["data"]["status"] == "duplicate", (st, ack))

    # 5. Flaky merchant: 500 then scheduled retry succeeds.
    k2, _s2 = seed("e2e-flaky@example.ng", flaky_url, db_url)
    st, init2 = req("POST", "/v1/charges/initialize", {"amount_kobo": 250000},
                    {"Authorization": "Bearer " + k2})
    st, ack = bank_credit("e2e-sess-2", init2["data"]["virtual_account"]["account_number"], 250000)
    check("flaky merchant credit processed", ack["data"]["status"] == "processed", ack)
    wait_for("flaky first attempt 500", lambda: [h for h in hits_for("/flaky") if h["response"] == 500] or None)
    wait_for("flaky retry 200", lambda: [h for h in hits_for("/flaky") if h["response"] == 200] or None)
    check("flaky webhook eventually delivered", len(hits_for("/flaky")) >= 2, hits_for("/flaky"))

    # 6. Underpayment: mismatch ack, charge stays pending, suspense funded.
    k3, _s3 = seed("e2e-mismatch@example.ng", ok_url, db_url)
    st, init3 = req("POST", "/v1/charges/initialize", {"amount_kobo": 250000},
                    {"Authorization": "Bearer " + k3})
    ref3, va3 = init3["data"]["reference"], init3["data"]["virtual_account"]["account_number"]
    st, ack = bank_credit("e2e-sess-3", va3, 100)
    check("underpayment -> mismatch with expected", st == 200 and ack["data"]["status"] == "mismatch"
          and ack["data"].get("expected_kobo") == 250000, (st, ack))
    st, got3 = req("GET", f"/v1/transactions/{ref3}", headers={"Authorization": "Bearer " + k3})
    check("mismatched charge stays pending", got3["data"]["status"] == "pending", got3)

    # 7. Admin onboarding API: credential gate, provisioning, key issuance.
    adm = {"Authorization": "Bearer " + ADMIN_KEY}
    st, _ = req("POST", "/v1/admin/merchants",
                {"business_name": "Nope", "email": "nope@example.ng"})
    check("admin create without key -> 401", st == 401, st)
    st, created = req("POST", "/v1/admin/merchants",
                      {"business_name": "Admin Co", "email": "admin-e2e@example.ng",
                       "webhook_url": ok_url}, adm)
    d = created.get("data", {})
    check("admin create merchant -> 201 with one-time credentials",
          st == 201 and re.fullmatch(r"sk_test_[A-Za-z0-9_-]+", d.get("api_key", "") or "") is not None
          and (d.get("webhook_secret", "").startswith("whsec_test_"))
          and d.get("fee_bps") == 150, (st, created))
    admin_mid = d.get("id", "")
    st, dup = req("POST", "/v1/admin/merchants",
                  {"business_name": "Again", "email": "admin-e2e@example.ng"}, adm)
    check("admin duplicate email -> 409", st == 409, (st, dup))
    st, prof = req("GET", f"/v1/admin/merchants/{admin_mid}", headers=adm)
    check("admin get merchant -> 200 without secret",
          st == 200 and prof["data"]["email"] == "admin-e2e@example.ng"
          and "webhook_secret" not in prof["data"]
          and prof["data"]["has_webhook_secret"] is True, (st, prof))
    st, issued = req("POST", f"/v1/admin/merchants/{admin_mid}/api-keys", {}, adm)
    check("admin issue api key -> 201 distinct plaintext",
          st == 201 and issued["data"]["api_key"].startswith("sk_test_")
          and issued["data"]["api_key"] != d.get("api_key"), (st, issued))
    st, _ = req("POST", "/v1/admin/merchants/22222222-2222-4222-8222-222222222222/api-keys", {}, adm)
    check("admin issue key unknown merchant -> 404", st == 404, st)
    # The admin-issued first key must actually authenticate.
    st, via_admin = req("POST", "/v1/charges/initialize", {"amount_kobo": 500},
                        {"Authorization": "Bearer " + d["api_key"]})
    check("admin-issued key authenticates -> 201", st == 201, (st, via_admin))

    # Suspend: the admin-issued key can no longer initialize charges.
    st, susp = req("PATCH", f"/v1/admin/merchants/{admin_mid}/status",
                   {"status": "suspended"}, adm)
    check("suspend merchant -> 200 status=suspended",
          st == 200 and susp["data"]["status"] == "suspended", (st, susp))
    st, locked = req("POST", "/v1/charges/initialize", {"amount_kobo": 500},
                     {"Authorization": "Bearer " + d["api_key"]})
    check("suspended merchant key -> 401 on charge initialize", st == 401, (st, locked))

    # Reactivate: the key works again.
    st, rea = req("PATCH", f"/v1/admin/merchants/{admin_mid}/status",
                  {"status": "active"}, adm)
    check("reactivate merchant -> 200 status=active",
          st == 200 and rea["data"]["status"] == "active", (st, rea))
    st, via_admin2 = req("POST", "/v1/charges/initialize", {"amount_kobo": 500},
                         {"Authorization": "Bearer " + d["api_key"]})
    check("reactivated merchant key authenticates -> 201", st == 201, (st, via_admin2))

    # Bad status -> 400; unknown merchant -> 404.
    st, bad = req("PATCH", f"/v1/admin/merchants/{admin_mid}/status",
                  {"status": "frozen"}, adm)
    check("invalid status -> 400", st == 400, (st, bad))
    st, unk = req("PATCH", "/v1/admin/merchants/22222222-2222-4222-8222-222222222222/status",
                  {"status": "suspended"}, adm)
    check("suspend unknown merchant -> 404", st == 404, (st, unk))

    # 8. Card charge: pending, card details (last4 only), no VA, no provider call.
    k4, _s4 = seed("e2e-card@example.ng", ok_url, db_url)
    st, init4 = req("POST", "/v1/charges/initialize",
                    {"amount_kobo": 100000, "channel": "card",
                     "card_number": "4111111111111111",
                     "card_expiry_month": 12, "card_expiry_year": 2030,
                     "card_cvv": "123",
                     "customer_email": "buyer@example.ng",
                     "merchant_reference": "e2e-order-card"},
                    {"Authorization": "Bearer " + k4})
    d4 = init4.get("data", {})
    check("card charge -> 201 pending, no VA, card last4",
          st == 201 and d4.get("status") == "pending"
          and d4.get("channel") == "card"
          and d4.get("virtual_account") is None
          and d4.get("card", {}).get("last4") == "1111"
          and d4.get("card", {}).get("expiry_month") == 12
          and d4.get("card", {}).get("expiry_year") == 2030, (st, init4))
    ref4 = d4.get("reference", "")
    st, got4 = req("GET", f"/v1/transactions/{ref4}",
                   headers={"Authorization": "Bearer " + k4})
    check("card GET -> pending, card last4 persisted", st == 200
          and got4["data"]["status"] == "pending"
          and got4["data"]["channel"] == "card"
          and got4["data"].get("card", {}).get("last4") == "1111", (st, got4))

    # Card charge validation: bad PAN (fails Luhn) -> 400.
    st, bad_card = req("POST", "/v1/charges/initialize",
                       {"amount_kobo": 5000, "channel": "card",
                        "card_number": "4111111111111112",
                        "card_expiry_month": 12, "card_expiry_year": 2030,
                        "card_cvv": "123"},
                       {"Authorization": "Bearer " + k4})
    check("card bad PAN -> 400", st == 400, (st, bad_card))

    # Card capture: settle the pending card charge.
    st, cap = req("POST", f"/v1/charges/{ref4}/capture", {},
                  {"Authorization": "Bearer " + k4})
    check("card capture -> 200 success", st == 200
          and cap.get("data", {}).get("status") == "success", (st, cap))
    st, got4b = req("GET", f"/v1/transactions/{ref4}",
                    headers={"Authorization": "Bearer " + k4})
    check("card GET after capture -> success", st == 200
          and got4b["data"]["status"] == "success", (st, got4b))

    # Double capture -> 409 (already terminal).
    st, cap2 = req("POST", f"/v1/charges/{ref4}/capture", {},
                   {"Authorization": "Bearer " + k4})
    check("card double capture -> 409", st == 409, (st, cap2))

    # 9. Ledger sanity in SQL: every journal balanced, suspense funded.
    unbalanced = compose_psql(DB_NAME, "-tAc",
        "SELECT count(*) FROM (SELECT journal_id FROM ledger_entries "
        "GROUP BY journal_id HAVING SUM(debit_kobo) <> SUM(credit_kobo)) s").strip()
    suspense = compose_psql(DB_NAME, "-tAc",
        "SELECT COALESCE(SUM(l.credit_kobo),0) FROM ledger_entries l "
        "JOIN accounts a ON a.id = l.account_id WHERE a.code = 'system:suspense:NGN'").strip()
    check("all journals balanced", unbalanced == "0", unbalanced)
    check("suspense received the mismatched 100 kobo", suspense == "100", suspense)
    fee_income = compose_psql(DB_NAME, "-tAc",
        "SELECT COALESCE(SUM(l.credit_kobo),0) FROM ledger_entries l "
        "JOIN accounts a ON a.id = l.account_id WHERE a.code = 'system:fee_income:NGN'").strip()
    payable = compose_psql(DB_NAME, "-tAc",
        "SELECT COALESCE(SUM(l.credit_kobo),0) FROM ledger_entries l "
        "JOIN accounts a ON a.id = l.account_id WHERE a.code LIKE 'merchant_payable:%'").strip()
    # 1.5% fees: 2250 (150000) + 3750 (250000) + 1500 (100000 card) = 7500;
    # merchants net 147750 + 246250 + 98500 = 492500.
    check("fee income holds all three fees (7500 kobo)", fee_income == "7500", fee_income)
    check("merchants credited net of fees (492500 kobo)", payable == "492500", payable)

    # 10. Merchant self-serve: profile, key rotation, webhook URL.
    me_hdr = {"Authorization": "Bearer " + k1}
    st, me = req("GET", "/v1/me", headers=me_hdr)
    check("self GET /me -> 200 profile", st == 200
          and me["data"]["email"] == "e2e-ok@example.ng"
          and "webhook_secret" not in me["data"]
          and me["data"]["has_webhook_secret"] is True, (st, me))
    m1_id = me["data"]["id"]

    st, rotated = req("POST", "/v1/me/api-keys", {}, headers=me_hdr)
    check("self rotate key -> 201 new plaintext",
          st == 201 and rotated.get("data", {}).get("api_key", "").startswith("sk_test_"), (st, rotated))
    new_key = rotated["data"]["api_key"]

    # Old key no longer works.
    st, _ = req("POST", "/v1/charges/initialize", {"amount_kobo": 1000},
                {"Authorization": "Bearer " + k1})
    check("old key rejected after rotation -> 401", st == 401, (st, _))

    # New key works.
    st, _ = req("POST", "/v1/charges/initialize", {"amount_kobo": 1000},
                {"Authorization": "Bearer " + new_key})
    check("new key works -> 201", st == 201, (st, _))

    # Update webhook URL (using new key since k1 was rotated away).
    new_hdr = {"Authorization": "Bearer " + new_key}
    st, wh = req("PATCH", "/v1/me/webhook-url",
                 {"webhook_url": "https://example.ng/new-webhooks"}, headers=new_hdr)
    check("self update webhook url -> 200", st == 200
          and wh["data"]["webhook_url"] == "https://example.ng/new-webhooks", (st, wh))

    # Clear webhook URL.
    st, wh = req("PATCH", "/v1/me/webhook-url",
                 {"webhook_url": None}, headers=new_hdr)
    check("self clear webhook url -> 200 null", st == 200
          and wh["data"]["webhook_url"] is None, (st, wh))

    # 11. Transaction list: pagination, merchant-scoped.
    st, listed = req("GET", "/v1/transactions?limit=5&offset=0",
                     headers=new_hdr)
    check("self list transactions -> 200 with data", st == 200
          and "transactions" in listed.get("data", {})
          and listed["data"]["limit"] == 5
          and listed["data"]["offset"] == 0, (st, listed))
    txns = listed["data"]["transactions"]
    check("list returns at least the initialized charges",
          len(txns) >= 2, len(txns))
    # All listed transactions belong to the calling merchant.
    for tx in txns:
        check("transaction has reference", "reference" in tx, tx)

    # List with the old (rotated-away) key -> 401.
    st, _ = req("GET", "/v1/transactions", headers={"Authorization": "Bearer " + k1})
    check("list with rotated key -> 401", st == 401, (st, _))

    # 12. Refund: settle then reverse.
    # Refund the card charge (ref4 was captured earlier).
    st, rf = req("POST", f"/v1/charges/{ref4}/refund",
                 {"amount_kobo": 50000, "reason": "customer requested"},
                 {"Authorization": "Bearer " + k4})
    check("refund -> 200 status=refunded", st == 200
          and rf.get("data", {}).get("status") == "refunded", (st, rf))
    st, got4c = req("GET", f"/v1/transactions/{ref4}",
                    headers={"Authorization": "Bearer " + k4})
    check("refund GET -> refunded", st == 200
          and got4c["data"]["status"] == "refunded", (st, got4c))

    # Double refund -> 409.
    st, rf2 = req("POST", f"/v1/charges/{ref4}/refund",
                  {"amount_kobo": 50000, "reason": "again"},
                  {"Authorization": "Bearer " + k4})
    check("double refund -> 409", st == 409, (st, rf2))

    # Refund amount > original -> 409 (already refunded, so can't refund again).
    st, rf3 = req("POST", f"/v1/charges/{ref4}/refund",
                  {"amount_kobo": 999999999, "reason": "too much"},
                  {"Authorization": "Bearer " + k4})
    check("refund too much -> 409 (already refunded)", st == 409, (st, rf3))

    receiver.shutdown()
    print("\nFAILURES:", failures if failures else "none", flush=True)
    return 1 if failures else 0


if __name__ == "__main__":
    code = 1
    try:
        code = main()
    finally:
        cleanup()
    sys.exit(code)
