"use client";

import { useEffect, useState, useSyncExternalStore } from "react";
import Link from "next/link";
import { getApiBase } from "@/lib/auth";
import type { DemoWebhookEvent } from "@/lib/demo-store";

export default function WebhookReceiverDemoPage() {
  const demoTools = process.env.NEXT_PUBLIC_DEMO_TOOLS === "1";
  const [events, setEvents] = useState<DemoWebhookEvent[]>([]);
  // Hydration-safe origin: "" on the server/first paint, location.origin after.
  const origin = useSyncExternalStore(
    () => () => {},
    () => window.location.origin,
    () => "",
  );
  const [loadError, setLoadError] = useState("");

  useEffect(() => {
    if (!demoTools) return;

    let cancelled = false;
    const poll = async () => {
      try {
        const res = await fetch("/api/webhooks/events");
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        const body = (await res.json()) as { events: DemoWebhookEvent[] };
        if (!cancelled) {
          setEvents(body.events ?? []);
          setLoadError("");
        }
      } catch (err) {
        if (!cancelled) setLoadError(err instanceof Error ? err.message : "Failed to load events");
      }
    };
    poll();
    const timer = window.setInterval(poll, 3000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [demoTools]);

  const receiverUrl = `${origin || "http://127.0.0.1:3000"}/api/webhooks/paywave`;

  if (!demoTools) {
    return (
      <div className="space-y-4">
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Webhook Receiver Demo</h1>
        <div className="rounded-md bg-yellow-50 dark:bg-yellow-900/20 p-4 border border-yellow-200 dark:border-yellow-800">
          <p className="text-sm text-yellow-800 dark:text-yellow-300">
            Demo tools are disabled. Restart the frontend with NEXT_PUBLIC_DEMO_TOOLS=1 to use the local receiver.
          </p>
        </div>
        <Link href="/dashboard/webhooks" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">Back to webhook deliveries</Link>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">Webhook Receiver Demo</h1>
        <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
          A local Next.js route that receives Paywave webhooks, verifies the HMAC-SHA512 signature server-side, and shows each event.
        </p>
      </div>

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6 space-y-3">
        <h2 className="text-base font-semibold text-zinc-900 dark:text-white">1. Point your merchant webhook URL here</h2>
        <p className="font-mono text-sm break-all rounded-md bg-zinc-50 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-700 px-3 py-2">{receiverUrl}</p>
        <p className="text-sm text-zinc-500 dark:text-zinc-400">
          Set it in <Link href="/dashboard/settings" className="text-blue-600 dark:text-blue-400 hover:underline">Settings</Link>, or seed the merchant with it. The frontend server must run with
          DEMO_WEBHOOK_SECRET set to that merchant webhook secret (shown once at seed/rotation time by the API tooling, never to the browser).
        </p>
        <p className="text-sm text-zinc-500 dark:text-zinc-400">
          API base for reference: <span className="font-mono">{getApiBase()}</span>. Events are kept in memory only and vanish on restart.
        </p>
      </div>

      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <h2 className="text-base font-semibold text-zinc-900 dark:text-white mb-4">2. Received events</h2>
        {loadError && <p className="text-sm text-red-600 dark:text-red-400 mb-3">{loadError}</p>}
        {events.length === 0 ? (
          <p className="text-sm text-zinc-500 dark:text-zinc-400">No events yet. Settle a charge (for example with the Bank Simulator) and it will appear here.</p>
        ) : (
          <div className="space-y-4">
            {events.map((e, i) => (
              <div key={i} className="rounded-lg border border-zinc-200 dark:border-zinc-700 p-4">
                <div className="flex flex-wrap items-center gap-2 mb-2">
                  <span className="font-mono text-sm font-semibold text-zinc-900 dark:text-white">{e.event ?? "unknown event"}</span>
                  <span className={e.signatureValid ? "rounded-full bg-green-100 text-green-700 dark:bg-green-900/20 dark:text-green-300 px-2 py-1 text-xs font-semibold" : "rounded-full bg-red-100 text-red-700 dark:bg-red-900/20 dark:text-red-300 px-2 py-1 text-xs font-semibold"}>
                    signature {e.signatureValid ? "valid" : "INVALID"}
                  </span>
                  <span className="text-xs text-zinc-500 dark:text-zinc-400">{new Date(e.receivedAt).toLocaleString()}</span>
                </div>
                {e.signature && <p className="font-mono text-xs text-zinc-500 dark:text-zinc-400 break-all mb-2">X-Gateway-Signature: {e.signature}</p>}
                <pre className="text-xs overflow-x-auto rounded-md bg-zinc-50 dark:bg-zinc-900 border border-zinc-200 dark:border-zinc-700 p-3">{JSON.stringify(e.payload, null, 2)}</pre>
              </div>
            ))}
          </div>
        )}
      </div>

      <Link href="/dashboard/webhooks" className="text-sm text-blue-600 dark:text-blue-400 hover:underline">Back to webhook deliveries</Link>
    </div>
  );
}
