"use client";

import { useState } from "react";
import { useRouter } from "next/navigation";
import { getApiKey, isLiveKey, setApiBase, setApiKey } from "@/lib/auth";

export default function ConnectGate() {
  const [apiKey, setApiKeyValue] = useState("");
  const [apiBase, setApiBaseValue] = useState("http://localhost:8080");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const router = useRouter();

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setLoading(true);

    try {
      if (!apiKey.trim()) {
        throw new Error("Please paste your API key");
      }
      if (isLiveKey(apiKey)) {
        throw new Error(
          "Live keys (sk_live_...) are not supported in this demo. Use a sk_test_ key.",
        );
      }
      if (!apiKey.startsWith("sk_test_")) {
        throw new Error("API key must start with sk_test_");
      }

      setApiKey(apiKey.trim());
      setApiBase(apiBase.trim());
      router.replace("/dashboard");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Invalid input");
    } finally {
      setLoading(false);
    }
  };

  const hasStored = typeof window !== "undefined" && !!getApiKey();

  return (
    <div className="flex min-h-screen items-center justify-center bg-zinc-50 dark:bg-zinc-900">
      <div className="w-full max-w-md p-6">
        <div className="mb-6">
          <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">
            Paywave Dashboard
          </h1>
          <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
            Connect your sandbox merchant account to view charges, settle
            card payments, and manage webhooks.
          </p>
        </div>

        <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
          <form onSubmit={handleSubmit} className="space-y-4">
            <div className="space-y-2">
              <label className="block text-sm font-medium text-zinc-700 dark:text-zinc-300">
                API Base URL
              </label>
              <input
                type="url"
                value={apiBase}
                onChange={(e) => setApiBaseValue(e.target.value)}
                placeholder="http://localhost:8080"
                className="w-full rounded-md border border-zinc-300 dark:border-zinc-600 bg-zinc-50 dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none transition-colors"
                disabled={loading}
              />
              <p className="text-xs text-zinc-400 dark:text-zinc-500">
                Defaults to http://localhost:8080
              </p>
            </div>

            <div className="space-y-2">
              <label className="block text-sm font-medium text-zinc-700 dark:text-zinc-300">
                Test API Key
              </label>
              <input
                type="password"
                value={apiKey}
                onChange={(e) => setApiKeyValue(e.target.value)}
                placeholder="sk_test_..."
                className="w-full rounded-md border border-zinc-300 dark:border-zinc-600 bg-zinc-50 dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none transition-colors font-mono text-sm"
                disabled={loading}
              />
              <p className="text-xs text-zinc-400 dark:text-zinc-500">
                Paste your sk_test_ key (shown once at provisioning).
              </p>
            </div>

            {error && (
              <div className="rounded-md bg-red-50 dark:bg-red-900/20 p-3 border border-red-200 dark:border-red-800">
                <p className="text-sm text-red-700 dark:text-red-400">{error}</p>
              </div>
            )}

            <button
              type="submit"
              disabled={loading || !apiKey.trim()}
              className="w-full flex justify-center py-3 px-4 border border-transparent rounded-md shadow-sm text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 focus:outline-none focus:ring-2 focus:ring-offset-2 focus:ring-blue-500 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
            >
              {loading ? "Connecting..." : "Connect to Dashboard"}
            </button>
          </form>
        </div>

        {hasStored && (
          <div className="mt-4 flex items-center gap-2 text-xs text-zinc-500 dark:text-zinc-400">
            <span className="w-2 h-2 rounded-full bg-green-500"></span>
            A key is already stored — click connect to use it.
          </div>
        )}
      </div>
    </div>
  );
}
