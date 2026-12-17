"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { getSummary } from "@/lib/api";
import { formatNaira } from "@/lib/money";
import type { MerchantSummary } from "@/types/paywave";

export default function OverviewPage() {
  const [summary, setSummary] = useState<MerchantSummary | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    getSummary()
      .then((res) => {
        setSummary(res.data);
        setLoading(false);
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : "Failed to load summary");
        setLoading(false);
      });
  }, []);

  const counts = summary?.status_counts ?? {};
  const totalTxns = Object.values(counts).reduce((a, b) => a + b, 0);

  if (loading) {
    return (
      <div className="flex items-center justify-center h-64">
        <p className="text-zinc-500">Loading dashboard…</p>
      </div>
    );
  }

  if (error) {
    return (
      <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-4 border border-red-200 dark:border-red-800">
        <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
      </div>
    );
  }

  if (!summary) {
    return (
      <div className="flex items-center justify-center h-64">
        <p className="text-zinc-500">No summary data yet.</p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">
          Overview
        </h1>
        <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
          Settlement summary for your merchant account. All amounts in kobo
          (₦1 = 100 kobo).
        </p>
      </div>

      {/* Stat cards */}
      <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-4 gap-4">
        <StatCard
          title="Payable Balance"
          value={formatNaira(summary.payable_balance_kobo)}
          subtitle={`Kobo: ${summary.payable_balance_kobo.toLocaleString()}`}
          color="blue"
        />
        <StatCard
          title="Total Volume"
          value={formatNaira(summary.total_volume_kobo)}
          subtitle={`Kobo: ${summary.total_volume_kobo.toLocaleString()}`}
          color="green"
        />
        <StatCard
          title="Total Fees"
          value={formatNaira(summary.total_fees_kobo)}
          subtitle={`Kobo: ${summary.total_fees_kobo.toLocaleString()}`}
          color="purple"
        />
        <StatCard
          title="Transactions"
          value={totalTxns.toString()}
          subtitle={Object.entries(counts)
            .map(([s, c]) => `${s}: ${c}`)
            .join(" · ")}
          color="zinc"
        />
      </div>

      {/* Status breakdown */}
      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-4">
          Transactions by Status
        </h2>
        <div className="grid grid-cols-1 sm:grid-cols-3 gap-4">
          {Object.entries(counts).map(([status, count]) => (
            <div
              key={status}
              className="p-4 rounded-lg border border-zinc-100 dark:border-zinc-700 bg-zinc-50 dark:bg-zinc-900"
            >
              <div className="text-xs font-medium text-zinc-500 dark:text-zinc-400 uppercase tracking-wider">
                {status}
              </div>
              <div className="text-2xl font-semibold text-zinc-900 dark:text-white mt-1">
                {count}
              </div>
            </div>
          ))}
        </div>
      </div>

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-4">
          Quick Actions
        </h2>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <Link
            href="/dashboard/charges/new"
            className="flex items-center justify-center gap-2 px-4 py-3 rounded-lg border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-zinc-700 dark:text-zinc-100 hover:bg-zinc-100 dark:hover:bg-zinc-800 transition-colors"
          >
            <span className="text-lg">➕</span>
            Create Charge
          </Link>
          <Link
            href="/dashboard/transactions"
            className="flex items-center justify-center gap-2 px-4 py-3 rounded-lg border border-zinc-200 dark:border-zinc-700 bg-white dark:bg-zinc-900 text-zinc-700 dark:text-zinc-100 hover:bg-zinc-100 dark:hover:bg-zinc-800 transition-colors"
          >
            <span className="text-lg">📋</span>
            View Transactions
          </Link>
        </div>
      </div>
    </div>
  );
}

function StatCard({
  title,
  value,
  subtitle,
  color,
}: {
  title: string;
  value: string;
  subtitle: string;
  color: "blue" | "green" | "purple" | "zinc";
}) {
  const colorMap: Record<string, string> = {
    blue: "bg-blue-50 dark:bg-blue-900/20 border-blue-200 dark:border-blue-800 text-blue-600 dark:text-blue-400",
    green: "bg-green-50 dark:bg-green-900/20 border-green-200 dark:border-green-800 text-green-600 dark:text-green-400",
    purple: "bg-purple-50 dark:bg-purple-900/20 border-purple-200 dark:border-purple-800 text-purple-600 dark:text-purple-400",
    zinc: "bg-zinc-50 dark:bg-zinc-900/20 border-zinc-200 dark:border-zinc-700 text-zinc-600 dark:text-zinc-400",
  };
  return (
    <div className={`p-5 rounded-xl border ${colorMap[color]}`}>
      <div className="text-xs font-medium uppercase tracking-wider mb-1 opacity-70">
        {title}
      </div>
      <div className="text-2xl font-bold">{value}</div>
      <div className="text-xs text-zinc-500 dark:text-zinc-400 mt-1">
        {subtitle}
      </div>
    </div>
  );
}
