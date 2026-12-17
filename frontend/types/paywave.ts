// Paywave API types mirroring api/openapi.yaml. All money amounts are
// integer kobo — never floats.

export type ChargeStatus =
  | "pending"
  | "success"
  | "failed"
  | "abandoned"
  | "expired"
  | "refunded";

export type ChargeChannel = "virtual_account" | "card" | "bank_transfer";

export interface VirtualAccount {
  account_number: string;
  bank_name: string | null;
  account_name: string | null;
}

export interface Card {
  last4: string;
  expiry_month: number;
  expiry_year: number;
}

export interface Charge {
  reference: string;
  merchant_reference: string | null;
  amount_kobo: number;
  fee_kobo: number;
  currency: string;
  status: ChargeStatus;
  channel: ChargeChannel;
  customer_email: string | null;
  customer_name: string | null;
  created_at: string;
  virtual_account?: VirtualAccount;
  card?: Card;
  provider_reference?: string;
}

export interface ChargeEnvelope {
  status: boolean;
  message: string;
  data: Charge;
}

export interface TransactionsListResponse {
  status: boolean;
  message: string;
  data: {
    transactions: Charge[];
    limit: number;
    offset: number;
  };
}

export interface Merchant {
  id: string;
  business_name: string;
  email: string;
  fee_bps: number;
  webhook_url: string | null;
  has_webhook_secret: boolean;
  status: "active" | "suspended";
  created_at: string;
  updated_at: string;
}

export interface MerchantEnvelope {
  status: boolean;
  message: string;
  data: Merchant;
}

export interface MerchantSummary {
  payable_balance_kobo: number;
  total_volume_kobo: number;
  total_fees_kobo: number;
  status_counts: Record<string, number>;
}

export interface MerchantSummaryResponse {
  status: boolean;
  message: string;
  data: MerchantSummary;
}

export interface WebhookDelivery {
  id: string;
  transaction_id: string | null;
  event_type: string;
  endpoint: string;
  status: "pending" | "success" | "failed";
  attempts: number;
  last_error: string | null;
  last_response_code: number | null;
  last_attempt_at: string | null;
  next_attempt_at: string | null;
  delivered_at: string | null;
  created_at: string;
  updated_at: string;
}

export interface WebhookDeliveriesResponse {
  status: boolean;
  message: string;
  data: {
    deliveries: WebhookDelivery[];
    limit: number;
    offset: number;
  };
}

export interface ErrorEnvelope {
  status: boolean;
  message: string;
}

export interface BankCreditRequest {
  session_id: string;
  virtual_account_number: string;
  amount_kobo: number;
  currency?: string;
  narration?: string;
}

export interface BankCreditAck {
  status:
    | "processed"
    | "duplicate"
    | "unmatched"
    | "mismatch"
    | "already_paid";
  amount_kobo: number;
  session_id: string;
  reference?: string;
  expected_kobo?: number;
}

export interface BankCreditAckEnvelope {
  status: boolean;
  message: string;
  data: BankCreditAck;
}

export interface IssuedAPIKeyEnvelope {
  status: boolean;
  message: string;
  data: {
    api_key: string;
    api_key_id: string;
    key_prefix: string;
    key_type: string;
    created_at: string;
  };
}
