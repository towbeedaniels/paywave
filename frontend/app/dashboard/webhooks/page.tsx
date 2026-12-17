"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { listWebhookDeliveries } from "@/lib/api";
import type { WebhookDelivery } from "@/types/paywave";

const PAGE_LIMIT = 20;

function deliveryStatusClass(status: WebhookDelivery["status"]): string {
  if (status === "success") return "bg-green-100 text-green-700 dark:bg-green-900/20 dark:text-green-300";
  if (status === "pending") return "bg-yellow-100 text-yellow-700 dark:bg-yellow-900/20 dark:text-yellow-300";
  return "bg-red-100 text-red-700 dark:bg-red-900/20 dark:text-red-300";
}

function fmtTime(value: string | null): string {
  return value ? new Date(value).toLocaleString() : "-";
}

export default function WebhooksPage() {
  const [deliveries, setDeliveries] = useState<WebhookDelivery[]>([]);
  const [offset, setOffset] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancelled = false;
    listWebhookDeliveries(PAGE_LIMIT, offset)
      .then((res) => {
        if (!cancelled) setDeliveries(res.data.deliveries ?? []);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : "Failed to load webhook deliveries");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [offset]);

  const demoTools = process.env.NEXT_PUBLIC_DEMO_TOOLS === "1";

  return (
    <div className="space-y-6">
      <div className="flex items-center justify-between">
        <div>
          <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Webhook Deliveries</h1>
          <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
            Signed <span className="font-mono">charge.success</span> notifications sent to your webhook URL, with retry attempts.
          </p>
        </div>
        {demoTools && (
          <Link href="/dashboard/webhooks/demo" className="px-4 py-2 rounded-lg bg-blue-600 text-white text-sm font-medium hover:bg-blue-700">
            Receiver Demo
          </Link>
        )}
      </div>

      {error && (
        <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
          <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
        </div>
      )}

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 overflow-hidden">
        {loading ? (
          <p className="p-6 text-zinc-500 text-sm">Loading deliveries...</p>
        ) : deliveries.length === 0 ? (
          <p className="p-6 text-zinc-500 text-sm">
            No webhook deliveries yet. Set a webhook URL in Settings, then settle a charge.
          </p>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-sm">
              <thead>
                <tr className="border-b border-zinc-200 dark:border-zinc-700 text-left text-xs uppercase text-zinc-500 dark:text-zinc-400">
                  <th className="px-4 py-3">Event</th>
                  <th className="px-4 py-3">Status</th>
                  <th className="px-4 py-3">Attempts</th>
                  <th className="px-4 py-3">Response</th>
                  <th className="px-4 py-3">Last Attempt</th>
                  <th className="px-4 py-3">Next Attempt</th>
                  <th className="px-4 py-3">Delivered</th>
                  <th className="px-4 py-3">Endpoint</th>
                </tr>
              </thead>
              <tbody>
                {deliveries.map((d) => (
                  <tr key={d.id} className="border-b border-zinc-100 dark:border-zinc-700/60 align-top">
                    <td className="px-4 py-3 font-mono text-zinc-900 dark:text-white">{d.event_type}</td>
                    <td className="px-4 py-3">
                      <span className={"inline-block rounded-full px-2 py-1 text-xs font-semibold " + deliveryStatusClass(d.status)}>{d.status}</span>
                      {d.last_error && <p className="text-xs text-red-600 dark:text-red-400 mt-1 max-w-xs break-words">{d.last_error}</p>}
                    </td>
                    <td className="px-4 py-3 text-zinc-700 dark:text-zinc-300">{d.attempts}</td>
                    <td className="px-4 py-3 text-zinc-700 dark:text-zinc-300">{d.last_response_code ?? "-"}</td>
                    <td className="px-4 py-3 text-zinc-500 dark:text-zinc-400">{fmtTime(d.last_attempt_at)}</td>
                    <td className="px-4 py-3 text-zinc-500 dark:text-zinc-400">{fmtTime(d.next_attempt_at)}</td>
                    <td className="px-4 py-3 text-zinc-500 dark:text-zinc-400">{fmtTime(d.delivered_at)}</td>
                    <td className="px-4 py-3 font-mono text-xs text-zinc-500 dark:text-zinc-400 break-all">{d.endpoint}</td>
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
        <span className="text-sm text-zinc-500 dark:text-zinc-400">Showing {offset + 1} - {offset + deliveries.length}</span>
        <button
          onClick={() => { setLoading(true); setOffset(offset + PAGE_LIMIT); }}
          disabled={deliveries.length < PAGE_LIMIT || loading}
          className="px-4 py-2 rounded-lg border border-zinc-300 dark:border-zinc-600 text-sm font-medium disabled:opacity-50"
        >
          Next
        </button>
      </div>
    </div>
  );
}
