"use client";

import { Suspense, useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { getTransaction, captureCardCharge, refundCharge } from "@/lib/api";
import { formatNaira, parseNairaToKobo } from "@/lib/money";
import type { Charge, ChargeStatus } from "@/types/paywave";

function statusClass(status: ChargeStatus): string {
  if (status === "success") return "bg-green-100 text-green-700 dark:bg-green-900/20 dark:text-green-300";
  if (status === "pending") return "bg-yellow-100 text-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300";
  if (status === "refunded") return "bg-purple-100 text-purple-700 dark:bg-purple-900/20 dark:text-purple-300";
  if (status === "failed") return "bg-red-100 text-red-700 dark:bg-red-900/20 dark:text-red-300";
  return "bg-zinc-100 text-zinc-700 dark:bg-zinc-900/20 dark:text-zinc-300";
}

const inputClass =
  "w-full rounded-md border border-zinc-300 dark:border-zinc-600 bg-zinc-50 dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none disabled:opacity-50";

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1">
      <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">{label}</p>
      <div className="text-sm text-zinc-900 dark:text-white">{children}</div>
    </div>
  );
}

export default function TransactionDetailPage() {
  return (
    <Suspense fallback={<p className="text-zinc-500 text-sm">Loading transaction...</p>}>
      <TransactionDetailInner />
    </Suspense>
  );
}

function TransactionDetailInner() {
  const params = useParams();
  const reference = typeof params.reference === "string" ? params.reference : "";

  const [txn, setTxn] = useState<Charge | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState("");
  const [busy, setBusy] = useState(false);

  const [refundAmountNaira, setRefundAmountNaira] = useState("");
  const [refundReason, setRefundReason] = useState("");

  const load = useCallback(async () => {
    if (!reference) return;
    try {
      const res = await getTransaction(reference);
      setTxn(res.data);
      setRefundAmountNaira((res.data.amount_kobo / 100).toFixed(2));
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to load transaction");
    } finally {
      setLoading(false);
    }
  }, [reference]);

  useEffect(() => {
    if (!reference) return;
    let cancelled = false;
    getTransaction(reference)
      .then((res) => {
        if (cancelled) return;
        setTxn(res.data);
        setRefundAmountNaira((res.data.amount_kobo / 100).toFixed(2));
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load transaction");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [reference]);

  const handleCapture = async () => {
    if (!txn) return;
    setError("");
    setSuccess("");
    setBusy(true);
    try {
      await captureCardCharge(txn.reference);
      setSuccess("Card charge captured. The amount has been settled to your payable account, net of fees.");
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to capture charge");
    } finally {
      setBusy(false);
    }
  };

  const handleRefund = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!txn) return;
    setError("");
    setSuccess("");

    const parsed = parseNairaToKobo(refundAmountNaira);
    if (parsed.error) {
      setError(parsed.error);
      return;
    }
    if (parsed.kobo > txn.amount_kobo) {
      setError("Refund amount cannot exceed the charge amount.");
      return;
    }

    setBusy(true);
    try {
      const res = await refundCharge(txn.reference, {
        amount_kobo: parsed.kobo,
        ...(refundReason.trim() ? { reason: refundReason.trim() } : {}),
      });
      setSuccess(`Refund recorded. Transaction status is now ${res.data.status}.`);
      await load();
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to refund charge");
    } finally {
      setBusy(false);
    }
  };

  if (loading) {
    return <p className="text-zinc-500 text-sm">Loading transaction...</p>;
  }

  if (!txn) {
    return (
      <div className="space-y-4">
        <Link href="/dashboard/transactions" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">Back to transactions</Link>
        <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
          <p className="text-sm text-red-700 dark:text-red-400">{error || "Transaction not found."}</p>
        </div>
      </div>
    );
  }

  const canCapture = txn.channel === "card" && txn.status === "pending";
  const canRefund = txn.status === "success";

  return (
    <div className="space-y-6">
      <div>
        <Link href="/dashboard/transactions" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">Back to transactions</Link>
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white mt-2">Transaction</h1>
      </div>

      {error && (
        <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
          <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
        </div>
      )}
      {success && (
        <div className="rounded-md bg-green-50 dark:bg-green-900/20 p-3 border border-green-200 dark:border-green-800">
          <p className="text-sm text-green-700 dark:text-green-300">{success}</p>
        </div>
      )}

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-5">
          <Field label="Reference"><span className="font-mono break-all">{txn.reference}</span></Field>
          <Field label="Merchant Reference">{txn.merchant_reference ?? "-"}</Field>
          <Field label="Status"><span className={"inline-block rounded-full px-2 py-1 text-xs font-semibold " + statusClass(txn.status)}>{txn.status}</span></Field>
          <Field label="Amount">{formatNaira(txn.amount_kobo)} <span className="text-zinc-400">({txn.amount_kobo.toLocaleString()} kobo)</span></Field>
          <Field label="Fee">{txn.fee_kobo > 0 ? formatNaira(txn.fee_kobo) : "-"}</Field>
          <Field label="Channel">{txn.channel}</Field>
          <Field label="Customer Email">{txn.customer_email ?? "-"}</Field>
          <Field label="Customer Name">{txn.customer_name ?? "-"}</Field>
          <Field label="Created">{new Date(txn.created_at).toLocaleString()}</Field>
          {txn.virtual_account && (
            <>
              <Field label="Virtual Account"><span className="font-mono">{txn.virtual_account.account_number}</span></Field>
              <Field label="Bank">{txn.virtual_account.bank_name ?? "-"}</Field>
              <Field label="Account Name">{txn.virtual_account.account_name ?? "-"}</Field>
            </>
          )}
          {txn.card && (
            <>
              <Field label="Card">**** {txn.card.last4}</Field>
              <Field label="Card Expiry">{String(txn.card.expiry_month).padStart(2, "0")}/{txn.card.expiry_year}</Field>
            </>
          )}
          {txn.provider_reference && (
            <Field label="Provider Reference"><span className="font-mono break-all">{txn.provider_reference}</span></Field>
          )}
        </div>
      </div>

      {canCapture && (
        <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
          <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-2">Capture</h2>
          <p className="text-sm text-zinc-500 dark:text-zinc-400 mb-4">
            This card charge is authorized but not yet settled. Capturing credits your payable account, net of fees.
          </p>
          <button
            onClick={handleCapture}
            disabled={busy}
            className="px-4 py-2 rounded-lg text-sm font-medium text-white bg-green-600 hover:bg-green-700 disabled:opacity-50"
          >
            {busy ? "Working..." : "Capture Card Charge"}
          </button>
        </div>
      )}

      {canRefund && (
        <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
          <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-2">Refund</h2>
          <p className="text-sm text-zinc-500 dark:text-zinc-400 mb-4">
            Refund up to {formatNaira(txn.amount_kobo)}. A reversal journal is posted against your settlement and the fee is returned pro-rata.
          </p>
          <form onSubmit={handleRefund} className="space-y-4">
            <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
              <div className="space-y-2">
                <label className="block text-sm font-medium text-zinc-700 dark:text-zinc-300" htmlFor="refund-amount">Refund Amount (Naira)</label>
                <input
                  id="refund-amount"
                  type="text"
                  inputMode="decimal"
                  value={refundAmountNaira}
                  onChange={(e) => setRefundAmountNaira(e.target.value)}
                  className={inputClass}
                  disabled={busy}
                />
              </div>
              <div className="space-y-2">
                <label className="block text-sm font-medium text-zinc-700 dark:text-zinc-300" htmlFor="refund-reason">Reason (optional)</label>
                <input
                  id="refund-reason"
                  type="text"
                  value={refundReason}
                  onChange={(e) => setRefundReason(e.target.value)}
                  placeholder="Customer cancelled order"
                  className={inputClass}
                  disabled={busy}
                />
              </div>
            </div>
            <button
              type="submit"
              disabled={busy}
              className="px-4 py-2 rounded-lg text-sm font-medium text-white bg-red-600 hover:bg-red-700 disabled:opacity-50"
            >
              {busy ? "Refunding..." : "Refund Charge"}
            </button>
          </form>
        </div>
      )}
    </div>
  );
}
