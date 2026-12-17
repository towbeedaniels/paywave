// Typed Paywave API client. Every call carries the merchant's Bearer key
// (except the bank webhook endpoint, which is not merchant-authenticated).
// Responses follow the standard envelope: { status, message, data }.

import { getApiBase, getApiKey } from "./auth";
import type {
  BankCreditAckEnvelope,
  BankCreditRequest,
  ChargeEnvelope,
  ErrorEnvelope,
  IssuedAPIKeyEnvelope,
  MerchantEnvelope,
  MerchantSummaryResponse,
  TransactionsListResponse,
  WebhookDeliveriesResponse,
} from "@/types/paywave";

class PaywaveError extends Error {
  constructor(
    public status: number,
    message: string,
    public body?: unknown,
  ) {
    super(message);
    this.name = "PaywaveError";
  }
}

async function request<T>(
  path: string,
  init: RequestInit = {},
): Promise<T> {
  const url = `${getApiBase()}${path}`;
  const headers: Record<string, string> = {
    "Content-Type": "application/json",
    ...(init.headers as Record<string, string>),
  };

  const apiKey = getApiKey();
  if (apiKey) {
    headers["Authorization"] = `Bearer ${apiKey}`;
  }

  const res = await fetch(url, { ...init, headers });

  let body: unknown;
  const contentType = res.headers.get("content-type") ?? "";
  if (contentType.includes("application/json")) {
    body = await res.json();
  } else {
    body = await res.text();
  }

  if (!res.ok) {
    const envelope = body as ErrorEnvelope | undefined;
    throw new PaywaveError(
      res.status,
      envelope?.message ?? `HTTP ${res.status}`,
      body,
    );
  }

  return body as T;
}

// ----- Charges -----

export interface InitializeChargeInput {
  amount_kobo: number;
  currency?: string;
  merchant_reference?: string;
  customer_email?: string;
  customer_name?: string;
  metadata?: Record<string, unknown>;
  channel?: "virtual_account" | "card";
  card_number?: string;
  card_expiry_month?: number;
  card_expiry_year?: number;
  card_cvv?: string;
}

export function initializeCharge(
  input: InitializeChargeInput,
  idempotencyKey?: string,
): Promise<ChargeEnvelope> {
  return request<ChargeEnvelope>("/v1/charges/initialize", {
    method: "POST",
    body: JSON.stringify(input),
    ...(idempotencyKey ? { headers: { "Idempotency-Key": idempotencyKey } } : {}),
  });
}

export function getTransaction(reference: string): Promise<ChargeEnvelope> {
  return request<ChargeEnvelope>(`/v1/transactions/${encodeURIComponent(reference)}`);
}

export function listTransactions(
  limit = 50,
  offset = 0,
): Promise<TransactionsListResponse> {
  const qs = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  return request<TransactionsListResponse>(`/v1/transactions?${qs.toString()}`);
}

export function captureCardCharge(reference: string): Promise<ChargeEnvelope> {
  return request<ChargeEnvelope>(`/v1/charges/${encodeURIComponent(reference)}/capture`, {
    method: "POST",
  });
}

export interface RefundInput {
  amount_kobo: number;
  reason?: string;
}

export function refundCharge(
  reference: string,
  input: RefundInput,
): Promise<ChargeEnvelope> {
  return request<ChargeEnvelope>(
    `/v1/charges/${encodeURIComponent(reference)}/refund`,
    { method: "POST", body: JSON.stringify(input) },
  );
}

// ----- Self-serve -----

export function getProfile(): Promise<MerchantEnvelope> {
  return request<MerchantEnvelope>("/v1/me");
}

export function getSummary(): Promise<MerchantSummaryResponse> {
  return request<MerchantSummaryResponse>("/v1/me/summary");
}

export function listWebhookDeliveries(
  limit = 50,
  offset = 0,
): Promise<WebhookDeliveriesResponse> {
  const qs = new URLSearchParams({ limit: String(limit), offset: String(offset) });
  return request<WebhookDeliveriesResponse>(`/v1/me/webhook-deliveries?${qs.toString()}`);
}

export interface IssueAPIKeyInput {
  key_type?: "test" | "live";
  revoke_existing?: boolean;
}

export function rotateAPIKey(
  input: IssueAPIKeyInput,
): Promise<IssuedAPIKeyEnvelope> {
  return request<IssuedAPIKeyEnvelope>("/v1/me/api-keys", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export interface UpdateWebhookURLInput {
  webhook_url: string | null;
}

export function updateWebhookURL(
  input: UpdateWebhookURLInput,
): Promise<MerchantEnvelope> {
  return request<MerchantEnvelope>("/v1/me/webhook-url", {
    method: "PATCH",
    body: JSON.stringify(input),
  });
}

// ----- Bank webhook simulator (dev-only, not merchant-authenticated) -----

export function notifyBankCredit(
  body: BankCreditRequest,
  signature: string,
): Promise<BankCreditAckEnvelope> {
  return request<BankCreditAckEnvelope>("/internal/webhooks/bank", {
    method: "POST",
    body: JSON.stringify(body),
    headers: { "X-Bank-Signature": signature },
  });
}

export { PaywaveError };
