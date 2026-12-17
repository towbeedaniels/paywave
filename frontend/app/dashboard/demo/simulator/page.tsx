"use client";

import { useState } from "react";
import Link from "next/link";
import { getApiBase } from "@/lib/auth";
import { parseNairaToKobo } from "@/lib/money";

async function signHmacSha512Hex(secret: string, payload: string): Promise<string> {
  const enc = new TextEncoder();
  const key = await crypto.subtle.importKey(
    "raw",
    enc.encode(secret),
    { name: "HMAC", hash: "SHA-512" },
    false,
    ["sign"],
  );
  const sig = await crypto.subtle.sign("HMAC", key, enc.encode(payload));
  return Array.from(new Uint8Array(sig))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("");
}

function newSessionId(): string {
  if (typeof crypto !== "undefined" && "randomUUID" in crypto) {
    return `sim_${crypto.randomUUID().replace(/-/g, "").slice(0, 24)}`;
  }
  return `sim_${Date.now()}`;
}

const inputClass =
  "w-full rounded-md border border-zinc-300 dark:border-zinc-600 bg-zinc-50 dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none disabled:opacity-50";
const labelClass = "block text-sm font-medium text-zinc-700 dark:text-zinc-300";

export default function BankSimulatorPage() {
  const demoTools = process.env.NEXT_PUBLIC_DEMO_TOOLS === "1";

  // Generated on submit when blank, so prerendering never evaluates randomness.
  const [sessionId, setSessionId] = useState("");
  const [virtualAccount, setVirtualAccount] = useState("");
  const [amountNaira, setAmountNaira] = useState("");
  const [narration, setNarration] = useState("");
  // Kept in component state only - never persisted, logged, or sent anywhere
  // except as the HMAC key computed locally in the browser.
  const [bankSecret, setBankSecret] = useState("");
  const [sending, setSending] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<{ httpStatus: number; body: string } | null>(null);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setResult(null);

    const effectiveSessionId = sessionId.trim() || newSessionId();
    setSessionId(effectiveSessionId);
    if (!virtualAccount.trim()) return setError("Virtual account number is required");
    if (!bankSecret) return setError("Bank webhook secret is required");

    const parsed = parseNairaToKobo(amountNaira);
    if (parsed.error || parsed.kobo <= 0) {
      setError(parsed.error ?? "Amount must be greater than zero");
      return;
    }

    const body = {
      session_id: effectiveSessionId,
      virtual_account_number: virtualAccount.trim(),
      amount_kobo: parsed.kobo,
      currency: "NGN",
      ...(narration.trim() ? { narration: narration.trim() } : {}),
    };
    const raw = JSON.stringify(body);

    setSending(true);
    try {
      const signature = await signHmacSha512Hex(bankSecret, raw);
      const res = await fetch(`${getApiBase()}/internal/webhooks/bank`, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "X-Bank-Signature": signature,
        },
        body: raw,
      });
      const text = await res.text();
      setResult({ httpStatus: res.status, body: text });
      if (res.ok) setSessionId(newSessionId());
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to send bank credit");
    } finally {
      setSending(false);
    }
  };

  if (!demoTools) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Bank Simulator</h1>
        <div className="rounded-md bg-yellow-50 dark:bg-yellow-900/20 p-4 border border-yellow-200 dark:border-yellow-800">
          <p className="text-sm text-yellow-800 dark:text-yellow-300">
            Demo tools are disabled. Restart the frontend with NEXT_PUBLIC_DEMO_TOOLS=1 to simulate bank credits locally.
          </p>
        </div>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Bank Simulator</h1>
        <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
          Simulate a NIP bank credit to a virtual account. The payload is signed locally with HMAC-SHA512 (X-Bank-Signature)
          using the API BANK_WEBHOOK_SECRET and posted to the exact internal bank webhook endpoint.
        </p>
      </div>

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="space-y-2">
              <label className={labelClass} htmlFor="session-id">Session ID</label>
              <input
                id="session-id"
                type="text"
                placeholder="Auto-generated on send if left blank"
                value={sessionId}
                onChange={(e) => setSessionId(e.target.value)}
                className={inputClass + " font-mono text-sm"}
                disabled={sending}
              />
              <p className="text-xs text-zinc-500 dark:text-zinc-400">Must be unique per credit - the API deduplicates on it.</p>
            </div>
            <div className="space-y-2">
              <label className={labelClass} htmlFor="va-number">Virtual Account Number</label>
              <input
                id="va-number"
                type="text"
                value={virtualAccount}
                onChange={(e) => setVirtualAccount(e.target.value)}
                placeholder="10-digit NUBAN from a pending charge"
                className={inputClass + " font-mono text-sm"}
                disabled={sending}
              />
            </div>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="space-y-2">
              <label className={labelClass} htmlFor="sim-amount">Amount (Naira)</label>
              <input
                id="sim-amount"
                type="text"
                inputMode="decimal"
                value={amountNaira}
                onChange={(e) => setAmountNaira(e.target.value)}
                placeholder="Must match the charge amount exactly to settle"
                className={inputClass}
                disabled={sending}
              />
            </div>
            <div className="space-y-2">
              <label className={labelClass} htmlFor="narration">Narration (optional)</label>
              <input
                id="narration"
                type="text"
                value={narration}
                onChange={(e) => setNarration(e.target.value)}
                placeholder="Transfer to Paywave VA"
                className={inputClass}
                disabled={sending}
              />
            </div>
          </div>

          <div className="space-y-2">
            <label className={labelClass} htmlFor="bank-secret">Bank Webhook Secret (BANK_WEBHOOK_SECRET)</label>
            <input
              id="bank-secret"
              type="password"
              value={bankSecret}
              onChange={(e) => setBankSecret(e.target.value)}
              placeholder="Local sandbox secret configured on the API"
              className={inputClass + " font-mono text-sm"}
              disabled={sending}
              autoComplete="off"
            />
            <p className="text-xs text-zinc-500 dark:text-zinc-400">
              Held only in this page state for signing. It is never stored or logged. Defaults to change-me-local-sandbox-secret in local dev.
            </p>
          </div>

          {error && (
            <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
              <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
            </div>
          )}

          <button
            type="submit"
            disabled={sending}
            className="w-full flex justify-center py-3 px-4 rounded-md text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 disabled:opacity-50"
          >
            {sending ? "Signing and sending..." : "Simulate Bank Credit"}
          </button>
        </form>
      </div>

      {result && (
        <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
          <h2 className="text-base font-semibold text-zinc-900 dark:text-white mb-2">Bank webhook response (HTTP {result.httpStatus})</h2>
          <pre className="text-xs overflow-x-auto rounded-md bg-zinc-50 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-700 p-3">{result.body}</pre>
          <div className="flex gap-4 mt-4">
            <Link href="/dashboard/transactions" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">View transactions</Link>
            <Link href="/dashboard/webhooks/demo" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">View receiver demo</Link>
          </div>
        </div>
      )}
    </div>
  );
}
