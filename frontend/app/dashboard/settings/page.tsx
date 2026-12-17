"use client";

import { useEffect, useState } from "react";
import { getProfile, rotateAPIKey, updateWebhookURL } from "@/lib/api";
import { clearApiKey, setApiKey } from "@/lib/auth";
import { useRouter } from "next/navigation";
import type { Merchant } from "@/types/paywave";

export default function SettingsPage() {
  const [merchant, setMerchant] = useState<Merchant | null>(null);
  const [webhookURL, setWebhookURL] = useState("");
  const [webhookLoading, setWebhookLoading] = useState(false);
  const [keyLoading, setKeyLoading] = useState(false);
  const [newKey, setNewKey] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [success, setSuccess] = useState("");
  const router = useRouter();

  useEffect(() => {
    getProfile()
      .then((res) => {
        setMerchant(res.data);
        setWebhookURL(res.data.webhook_url ?? "");
      })
      .catch((err) => {
        setError(err instanceof Error ? err.message : "Failed to load profile");
      });
  }, []);

  const handleWebhookURL = async (e: React.FormEvent) => {
    e.preventDefault();
    setError("");
    setWebhookLoading(true);
    try {
      const url = webhookURL.trim() || null;
      const res = await updateWebhookURL({ webhook_url: url });
      setMerchant(res.data);
      setSuccess("Webhook URL updated");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to update webhook URL");
    } finally {
      setWebhookLoading(false);
    }
  };

  const handleRotateKey = async () => {
    setError("");
    setKeyLoading(true);
    try {
      const res = await rotateAPIKey({ key_type: "test", revoke_existing: true });
      setNewKey(res.data.api_key);
      // The old key is now revoked, so this dashboard must switch to the new
      // one or every subsequent call will 401.
      setApiKey(res.data.api_key);
      setSuccess("API key rotated. Save it now - it won't be shown again. This dashboard is now using the new key.");
    } catch (err) {
      setError(err instanceof Error ? err.message : "Failed to rotate API key");
    } finally {
      setKeyLoading(false);
    }
  };

  const handleSignOut = () => {
    clearApiKey();
    router.replace("/");
  };

  if (!merchant) {
    return (
      <div className="flex items-center justify-center h-64">
        <p className="text-zinc-500">Loading settings…</p>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-semibold text-zinc-900 dark:text-white">
          Settings
        </h1>
        <p className="text-zinc-500 dark:text-zinc-400 text-sm mt-1">
          Manage your merchant profile, webhook URL, and API keys.
        </p>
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

      {/* Profile */}
      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-4">
          Merchant Profile
        </h2>
        <dl className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div>
            <dt className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Business Name</dt>
            <dd className="text-sm text-zinc-900 dark:text-white">{merchant.business_name}</dd>
          </div>
          <div>
            <dt className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Email</dt>
            <dd className="text-sm text-zinc-900 dark:text-white">{merchant.email}</dd>
          </div>
          <div>
            <dt className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Fee Rate</dt>
            <dd className="text-sm text-zinc-900 dark:text-white">
              {(merchant.fee_bps / 100).toFixed(2)}%
            </dd>
          </div>
          <div>
            <dt className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Status</dt>
            <dd className={`text-sm font-medium ${
              merchant.status === "active"
                ? "text-green-600 dark:text-green-400"
                : "text-red-600 dark:text-red-400"
            }`}>
              {merchant.status}
            </dd>
          </div>
          <div>
            <dt className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Webhook Secret</dt>
            <dd className="text-sm text-zinc-900 dark:text-white">
              {merchant.has_webhook_secret ? "Configured" : "Not configured"}
            </dd>
          </div>
          <div>
            <dt className="text-xs font-semibold text-zinc-500 dark:text-zinc-400 uppercase">Created</dt>
            <dd className="text-sm text-zinc-900 dark:text-white font-mono">
              {new Date(merchant.created_at).toLocaleString()}
            </dd>
          </div>
        </dl>
      </div>

      {/* Webhook URL */}
      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-4">
          Webhook URL
        </h2>
        <p className="text-sm text-zinc-500 dark:text-zinc-400 mb-4">
          Set the HTTPS endpoint where Paywave sends signed `charge.success`
          webhooks. Pass an empty value to clear it.
        </p>
        <form onSubmit={handleWebhookURL} className="space-y-3">
          <div className="space-y-2">
            <label className="block text-sm font-medium text-zinc-700 dark:text-zinc-300">
              Webhook URL
            </label>
            <input
              type="url"
              value={webhookURL}
              onChange={(e) => setWebhookURL(e.target.value)}
              placeholder="https://example.ng/webhooks/paywave"
              className="w-full rounded-md border border-zinc-300 dark:border-zinc-600 bg-zinc-50 dark:bg-zinc-900 text-zinc-900 dark:text-white px-3 py-2 focus:ring-2 focus:ring-blue-500 focus:border-blue-500 outline-none"
              disabled={webhookLoading}
            />
          </div>
          <button
            type="submit"
            disabled={webhookLoading}
            className="w-full flex justify-center py-2 px-4 border border-transparent rounded-md shadow-sm text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 disabled:opacity-50 transition-colors"
          >
            {webhookLoading ? "Updating…" : "Update Webhook URL"}
          </button>
          <p className="text-xs text-zinc-500 dark:text-zinc-400">
            Leave empty to clear webhook deliveries.
          </p>
        </form>
      </div>

      {/* API Key Rotation */}
      <div className="bg-white dark:bg-zinc-800 rounded-xl shadow-sm border border-zinc-200 dark:border-zinc-700 p-6">
        <h2 className="text-lg font-semibold text-zinc-900 dark:text-white mb-4">
          API Key
        </h2>
        <p className="text-sm text-zinc-500 dark:text-zinc-400 mb-4">
          Rotating issues a new `sk_test_` key and revokes all others. The
          new key is shown once and replaces your current key immediately.
        </p>

        {newKey && (
          <div className="mb-4 p-4 rounded-lg border border-green-200 dark:border-green-800 bg-green-50 dark:bg-green-900/20">
            <p className="text-sm font-medium text-green-800 dark:text-green-200 mb-1">
              New API key (save it now):
            </p>
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={newKey}
                readOnly
                className="flex-1 font-mono text-sm bg-white dark:bg-zinc-900 border border-zinc-300 dark:border-zinc-700 rounded px-3 py-2"
              />
              <button
                onClick={() => navigator.clipboard.writeText(newKey ?? "")}
                className="p-1.5 text-zinc-500 hover:text-zinc-900 dark:hover:text-white"
                title="Copy to clipboard"
              >
                📋
              </button>
            </div>
          </div>
        )}

        <button
          onClick={handleRotateKey}
          disabled={keyLoading || !!newKey}
          className="w-full flex justify-center py-2 px-4 border border-transparent rounded-md shadow-sm text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 disabled:opacity-50 disabled:cursor-not-allowed transition-colors"
        >
          {keyLoading ? "Rotating…" : "Rotate API Key"}
        </button>
        <p className="text-xs text-zinc-500 dark:text-zinc-400 mt-2">
          Rotating revokes your previous key immediately. Update any
          integrations using the old key.
        </p>
      </div>

      <div className="pt-6">
        <button
          onClick={handleSignOut}
          className="text-sm text-red-600 dark:text-red-400 hover:underline"
        >
          Sign out
        </button>
      </div>
    </div>
  );
}
