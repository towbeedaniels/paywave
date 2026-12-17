"use client";

import { useState } from "react";
import Link from "next/link";
import { initializeCharge, getTransaction, captureCardCharge } from "@/lib/api";
import type { InitializeChargeInput } from "@/lib/api";
import { formatNaira, parseNairaToKobo } from "@/lib/money";
import type { Charge, ChargeStatus } from "@/types/paywave";

type Channel = "virtual_account" | "card";

function statusClass(status: ChargeStatus): string {
  if (status === "success") return "bg-green-100 text-green-700 dark:bg-green-900/20 dark:text-green-300";
  if (status === "pending") return "bg-yellow-100 text-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300";
  return "bg-zinc-100 text-zinc-700 dark:bg-zinc-900/20 dark:text-zinc-300";
}

const inputClass =
  "w-full rounded-md border border-zinc-300 dark:border-zinc-600 bg-zinc-50 dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none disabled:opacity-50";
const labelClass = "block text-sm font-medium text-zinc-700 dark:text-zinc-300";

export default function CreateChargePage() {
  const [channel, setChannel] = useState<Channel>("virtual_account");
  const [amountNaira, setAmountNaira] = useState("");
  const [merchantReference, setMerchantReference] = useState("");
  const [customerEmail, setCustomerEmail] = useState("");
  const [customerName, setCustomerName] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [capturing, setCapturing] = useState(false);
  const [polling, setPolling] = useState(false);

  const [cardNumber, setCardNumber] = useState("");
  const [cardExpiryMonth, setCardExpiryMonth] = useState("");
  const [cardExpiryYear, setCardExpiryYear] = useState("");
  const [cardCVV, setCardCVV] = useState("");

  const [txn, setTxn] = useState<Charge | null>(null);

  const startPolling = (reference: string) => {
    setPolling(true);
    const poll = async () => {
      try {
        const updated = (await getTransaction(reference)).data;
        setTxn(updated);
        if (updated.status !== "pending") {
          setPolling(false);
          return;
        }
      } catch {
        // Keep polling through transient errors so a settled charge is still picked up.
      }
      window.setTimeout(poll, 3000);
    };
    poll();
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");

    const parsed = parseNairaToKobo(amountNaira);
    if (parsed.error || parsed.kobo <= 0) {
      setError(parsed.error ?? "Amount must be greater than zero");
      return;
    }

    const input: InitializeChargeInput = {
      amount_kobo: parsed.kobo,
      currency: "NGN",
      channel,
    };
    if (merchantReference.trim()) input.merchant_reference = merchantReference.trim();
    if (customerEmail.trim()) input.customer_email = customerEmail.trim();
    if (customerName.trim()) input.customer_name = customerName.trim();

    if (channel === "card") {
      input.card_number = cardNumber.split(" ").join("");
      input.card_expiry_month = Number(cardExpiryMonth);
      input.card_expiry_year = Number(cardExpiryYear);
      input.card_cvv = cardCVV;
    }

    setLoading(true);
    try {
      const charge = (await initializeCharge(input)).data;
      setTxn(charge);
      startPolling(charge.reference);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to initialize charge");
    } finally {
      setLoading(false);
    }
  };

  const handleCapture = async () => {
    if (!txn) return;
    setError("");
    setCapturing(true);
    try {
      await captureCardCharge(txn.reference);
      setTxn((await getTransaction(txn.reference)).data);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to capture charge");
    } finally {
      setCapturing(false);
    }
  };

  const isSettled = txn?.status === "success";

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Create Charge</h1>
        <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
          Initialize a payment. Amounts are entered in Naira and sent to the API as integer kobo.
        </p>
      </div>

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="flex gap-4">
            <button
              type="button"
              onClick={() => setChannel("virtual_account")}
              className={
                channel === "virtual_account"
                  ? "bg-blue-600 text-white rounded-lg px-4 py-2 text-sm font-medium"
                  : "bg-white text-zinc-700 border border-zinc-300 rounded-lg px-4 py-2 text-sm font-medium"
              }
            >
              Virtual Account
            </button>
            <button
              type="button"
              onClick={() => setChannel("card")}
              className={
                channel === "card"
                  ? "bg-blue-600 text-white rounded-lg px-4 py-2 text-sm font-medium"
                  : "bg-white text-zinc-700 border border-zinc-300 rounded-lg px-4 py-2 text-sm font-medium"
              }
            >
              Card
            </button>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="space-y-2">
              <label className={labelClass} htmlFor="amount">Amount (Naira)</label>
              <input
                id="amount"
                type="text"
                inputMode="decimal"
                value={amountNaira}
                onChange={(e) => setAmountNaira(e.target.value)}
                placeholder="e.g. 2500.00"
                className={inputClass}
                disabled={loading}
              />
              <p className="text-xs text-zinc-500 dark:text-zinc-400">Converted to kobo automatically.</p>
            </div>
            <div className="space-y-2">
              <label className={labelClass} htmlFor="merchant-reference">Merchant Reference (optional)</label>
              <input
                id="merchant-reference"
                type="text"
                value={merchantReference}
                onChange={(e) => setMerchantReference(e.target.value)}
                placeholder="order-1234"
                className={inputClass}
                disabled={loading}
              />
            </div>
          </div>

          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="space-y-2">
              <label className={labelClass} htmlFor="customer-email">Customer Email</label>
              <input
                id="customer-email"
                type="email"
                value={customerEmail}
                onChange={(e) => setCustomerEmail(e.target.value)}
                placeholder="ada@example.ng"
                className={inputClass}
                disabled={loading}
              />
            </div>
            <div className="space-y-2">
              <label className={labelClass} htmlFor="customer-name">Customer Name</label>
              <input
                id="customer-name"
                type="text"
                value={customerName}
                onChange={(e) => setCustomerName(e.target.value)}
                placeholder="Adaeze Obi"
                className={inputClass}
                disabled={loading}
              />
            </div>
          </div>

          {channel === "card" && (
            <div className="grid grid-cols-1 md:grid-cols-4 gap-4 pt-4 border-t border-zinc-200 dark:border-zinc-800">
              <div className="space-y-2">
                <label className={labelClass} htmlFor="card-number">Card Number</label>
                <input
                  id="card-number"
                  type="text"
                  value={cardNumber}
                  onChange={(e) => setCardNumber(e.target.value)}
                  placeholder="4111 1111 1111 1111"
                  className={inputClass + " font-mono text-sm"}
                  disabled={loading}
                />
              </div>
              <div className="space-y-2">
                <label className={labelClass} htmlFor="card-expiry-month">Expiry Month</label>
                <input
                  id="card-expiry-month"
                  type="text"
                  value={cardExpiryMonth}
                  onChange={(e) => setCardExpiryMonth(e.target.value)}
                  placeholder="12"
                  maxLength={2}
                  className={inputClass}
                  disabled={loading}
                />
              </div>
              <div className="space-y-2">
                <label className={labelClass} htmlFor="card-expiry-year">Expiry Year</label>
                <input
                  id="card-expiry-year"
                  type="text"
                  value={cardExpiryYear}
                  onChange={(e) => setCardExpiryYear(e.target.value)}
                  placeholder="2027"
                  maxLength={4}
                  className={inputClass}
                  disabled={loading}
                />
              </div>
              <div className="space-y-2">
                <label className={labelClass} htmlFor="card-cvv">CVV</label>
                <input
                  id="card-cvv"
                  type="password"
                  value={cardCVV}
                  onChange={(e) => setCardCVV(e.target.value)}
                  placeholder="123"
                  maxLength={4}
                  className={inputClass + " font-mono text-sm"}
                  disabled={loading}
                />
              </div>
            </div>
          )}

          {error && (
            <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
              <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
            </div>
          )}

          <button
            type="submit"
            disabled={loading || polling}
            className="w-full flex justify-center py-3 px-4 border border-transparent rounded-md shadow-sm text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-blue-500 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
          >
            {loading ? "Initializing..." : polling ? "Charge created - waiting for settlement..." : channel === "virtual_account" ? "Create Charge and Allocate VA" : "Create Card Charge"}
          </button>
        </form>
      </div>

      {txn && (
        <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
          <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-4">Charge Details</h2>
          <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div className="space-y-2">
              <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Reference</p>
              <p className="font-mono text-sm text-zinc-900 dark:text-white break-all">{txn.reference}</p>
            </div>
            <div className="space-y-2">
              <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Amount</p>
              <p className="text-lg font-bold text-zinc-900 dark:text-white">{formatNaira(txn.amount_kobo)}</p>
            </div>
            <div className="space-y-2">
              <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Fee</p>
              <p className="text-lg font-bold text-zinc-900 dark:text-white">{txn.fee_kobo > 0 ? formatNaira(txn.fee_kobo) : "-"}</p>
            </div>
            <div className="space-y-2">
              <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Status</p>
              <span className={"inline-block rounded-full px-2 py-1 text-xs font-semibold " + statusClass(txn.status)}>{txn.status}</span>
            </div>
            {txn.virtual_account && (
              <div className="space-y-2">
                <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Virtual Account</p>
                <p className="font-mono text-sm text-zinc-900 dark:text-white">{txn.virtual_account.account_number}</p>
                <p className="text-xs text-zinc-500 dark:text-zinc-400">{txn.virtual_account.bank_name}</p>
              </div>
            )}
            {txn.card && (
              <div className="space-y-2">
                <p className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Card</p>
                <p className="font-mono text-sm text-zinc-900 dark:text-white">**** {txn.card.last4}</p>
              </div>
            )}
          </div>

          {txn.channel === "card" && txn.status === "pending" && !polling && (
            <div className="mt-6 pt-6 border-t border-zinc-200 dark:border-zinc-800">
              <button
                onClick={handleCapture}
                disabled={capturing}
                className="flex items-center justify-center gap-2 px-4 py-2 rounded-lg text-sm font-medium text-white bg-green-600 hover:bg-green-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-green-500 disabled:opacity-50 transition-colors"
              >
                {capturing ? "Capturing..." : "Capture Card Charge"}
              </button>
              <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-2">Capturing settles the pending card charge and credits your payable account, net of fees.</p>
            </div>
          )}

          {polling && (
            <div className="mt-4 flex items-center gap-2 text-sm text-zinc-500 dark:text-zinc-400">
              <span className="flex h-3 w-3 rounded-full bg-blue-600 animate-pulse"></span>
              Waiting for settlement...
            </div>
          )}

          {isSettled && (
            <div className="mt-4 p-3 rounded-lg bg-green-50 dark:bg-green-900/20 border border-green-200 dark:border-green-800">
              <p className="text-sm text-green-700 dark:text-green-300">Charge settled successfully.</p>
            </div>
          )}

          <div className="mt-6">
            <Link href={`/dashboard/transactions/${txn.reference}`} className="text-sm text-blue-600 dark:text-blue-400 hover:underline">
              View transaction detail
            </Link>
          </div>
        </div>
      )}

      <div>
        <Link href="/dashboard/transactions" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">
          Back to transactions
        </Link>
      </div>
    </div>
  );
}
