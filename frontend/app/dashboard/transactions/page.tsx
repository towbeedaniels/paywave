"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { listTransactions, getTransaction } from "@/lib/api";
import { formatNaira } from "@/lib/money";
import type { Charge, ChargeStatus } from "@/types/paywave";

const PAGE_LIMIT = 20;

function statusClass(status: ChargeStatus): string {
  if (status === "success") return "bg-green-100 text-green-700 dark:bg-green-900/20 dark:text-green-300";
  if (status === "pending") return "bg-yellow-100 text-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300";
  if (status === "refunded") return "bg-purple-100 text-purple-700 dark:bg-purple-900/20 dark:text-purple-300";
  if (status === "failed") return "bg-red-100 text-red-700 dark:bg-red-900/20 dark:text-red-300";
  return "bg-zinc-100 text-zinc-700 dark:bg-zinc-900/20 dark:text-zinc-300";
}

export default function TransactionsPage() {
  const router = useRouter();
  const [transactions, setTransactions] = useState<Charge[]>([]);
  const [offset, setOffset] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [searchRef, setSearchRef] = useState("");
  const [searching, setSearching] = useState(false);

  useEffect(() => {
    let cancelled = false;
    listTransactions(PAGE_LIMIT, offset)
      .then((res) => {
        if (!cancelled) setTransactions(res.data.transactions ?? []);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load transactions");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [offset]);

  const handleSearch = async (e: React.FormEvent) => {
    e.preventDefault();
    const reference = searchRef.trim();
    if (!reference) return;
    setSearching(true);
    setError("");
    try {
      await getTransaction(reference);
      router.push(`/dashboard/transactions/${encodeURIComponent(reference)}`);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Transaction not found");
      setSearching(false);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Transactions</h1>
          <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">Your charges, newest first.</p>
        </div>
        <Link
          href="/dashboard/charges/new"
          className="px-4 py-2 rounded-lg bg-blue-600 text-white text-sm font-medium hover:bg-blue-700"
        >
          New Charge
        </Link>
      </div>

      <form onSubmit={handleSearch} className="flex gap-2">
        <input
          type="text"
          value={searchRef}
          onChange={(e) => setSearchRef(e.target.value)}
          placeholder="Search by reference, e.g. paywave_txn_..."
          className="flex-1 rounded-md border border-zinc-300 dark:border-zinc-600 bg-white dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none font-mono text-sm"
        />
        <button
          type="submit"
          disabled={searching || !searchRef.trim()}
          className="px-4 py-2 rounded-lg bg-zinc-900 dark:bg-white text-white dark:text-zinc-900 text-sm font-medium disabled:opacity-50"
        >
          {searching ? "Searching..." : "Search"}
        </button>
      </form>

      {error && (
        <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
          <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
        </div>
      )}

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 overflow-hidden">
        {loading ? (
          <p className="p-6 text-zinc-500 text-sm">Loading transactions...</p>
        ) : transactions.length === 0 ? (
          <p className="p-6 text-zinc-500 text-sm">No transactions yet. Create your first charge.</p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-zinc-200 dark:border-zinc-700 text-left text-xs uppercase text-zinc-500 dark:text-zinc-400">
                  <th className="px-4 py-3">Reference</th>
                  <th className="px-4 py-3">Merchant Ref</th>
                  <th className="px-4 py-3">Amount</th>
                  <th className="px-4 py-3">Fee</th>
                  <th className="px-4 py-3">Status</th>
                  <th className="px-4 py-3">Channel</th>
                  <th className="px-4 py-3">Created</th>
                </tr>
              </thead>
              <tbody>
                {transactions.map((txn) => (
                  <tr key={txn.reference} className="border-b border-zinc-100 dark:border-zinc-700/60">
                    <td className="px-4 py-3">
                      <Link
                        href={`/dashboard/transactions/${encodeURIComponent(txn.reference)}`}
                        className="font-mono text-blue-600 dark:text-blue-400 hover:underline break-all"
                      >
                        {txn.reference}
                      </Link>
                    </td>
                    <td className="px-4 py-3 font-mono text-zinc-700 dark:text-zinc-300">{txn.merchant_reference ?? "-"}</td>
                    <td className="px-4 py-3 font-medium text-zinc-900 dark:text-white">{formatNaira(txn.amount_kobo)}</td>
                    <td className="px-4 py-3 text-zinc-700 dark:text-zinc-300">{txn.fee_kobo > 0 ? formatNaira(txn.fee_kobo) : "-"}</td>
                    <td className="px-4 py-3">
                      <span className={"inline-block rounded-full px-2 py-1 text-xs font-semibold " + statusClass(txn.status)}>{txn.status}</span>
                    </td>
                    <td className="px-4 py-3 text-zinc-700 dark:text-zinc-300">{txn.channel}</td>
                    <td className="px-4 py-3 text-zinc-500 dark:text-zinc-400">{new Date(txn.created_at).toLocaleString()}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      <div className="flex items-center justify-between">
        <button
          onClick={() => { setLoading(true); setOffset(Math.max(0, offset - PAGE_LIMIT)); }}
          disabled={offset === 0 || loading}
          className="px-4 py-2 rounded-lg border border-zinc-300 dark:border-zinc-600 text-sm font-medium disabled:opacity-50"
        >
          Previous
        </button>
        <span className="text-sm text-zinc-500 dark:text-zinc-400">Showing {offset + 1} - {offset + transactions.length}</span>
        <button
          onClick={() => { setLoading(true); setOffset(offset + PAGE_LIMIT); }}
          disabled={transactions.length < PAGE_LIMIT || loading}
          className="px-4 py-2 rounded-lg border border-zinc-300 dark:border-zinc-600 text-sm font-medium disabled:opacity-50"
        >
          Next
        </button>
      </div>
    </div>
  );
}
