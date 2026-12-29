// The dashboard's client for the Twixt dashboard API. The session lives in
// an HttpOnly cookie the browser attaches; this code never sees or stores a
// credential.

const BASE = (import.meta.env.VITE_API_URL ?? "") + "/dashboard";

/** The address of a dashboard API route, for links the browser follows itself. */
export const apiUrl = (path: string) => BASE + path;

export interface AuthProviders {
  providers: ("google" | "github")[];
  dev_sign_in: boolean;
}

export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly suggestion: string,
    readonly requestId: string,
  ) {
    super(message);
  }
}

export async function api<T>(method: "GET" | "POST" | "DELETE", path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(BASE + path, {
      method,
      credentials: "include",
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, "network_error", "Could not reach Twixt.", "Check your connection and try again.", "");
  }
  const text = await res.text();
  let data: unknown = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    // Not JSON: handled below as an unexpected response.
  }
  if (!res.ok) {
    const e = (data as { error?: Record<string, string> } | null)?.error;
    throw new ApiError(
      res.status,
      e?.code ?? "unexpected_response",
      e?.message ?? "Something went wrong.",
      e?.suggestion ?? "Try again in a moment.",
      e?.request_id ?? res.headers.get("Twixt-Request-Id") ?? "",
    );
  }
  return data as T;
}

export type Mode = "test" | "live";

export interface Page<T> {
  object: "list";
  data: T[];
  has_more: boolean;
}

export interface Project {
  id: string;
  name: string;
  organization_id: string;
}

export interface Session {
  user: { id: string; email: string; name: string };
  projects: Project[];
  /** Whether this person runs Twixt and may use the admin screens. */
  operator?: boolean;
}

export interface AdminSummary {
  users: number;
  projects: number;
  signup_credits_given: number;
  signup_credit_slots: number;
}

/** A project as an operator sees it. */
export interface AdminProject {
  id: string;
  name: string;
  owners: string[];
  created_at: string;
  available: Money;
  daily_spend_limit: Money;
  live: boolean;
  suspension: { reason: string; suspended_at: string } | null;
  /** Live messages in the last seven days. */
  sending: { sent: number; bounced: number; complained: number };
}

export interface Money {
  amount: string;
  currency: string;
}

export interface Address {
  phone_number?: string;
  email?: string;
}

export interface Attempt {
  id: string;
  channel: string;
  status: string;
  reason: string | null;
  cost: Money;
  sent_at: string | null;
  delivered_at: string | null;
  created_at: string;
}

export interface Verification {
  id: string;
  object: "verification";
  status: string;
  reason: string | null;
  to: Address;
  channels: string[];
  verified_to: Address | null;
  verified_channel: string | null;
  checks: { failed: number; remaining: number };
  attempts: Attempt[];
  cost: Money;
  metadata: Record<string, string>;
  expires_at: string;
  verified_at: string | null;
  created_at: string;
}

export interface EmailEvent {
  id: string;
  type: string;
  recipient: string | null;
  bounce?: { type: string; reason: string; smtp_response: string; suggestion: string };
  complaint?: { type: string; suggestion: string };
  failure?: { reason: string; suggestion: string };
  occurred_at: string;
}

export interface Email {
  id: string;
  object: "email";
  status: string;
  from: string;
  to: string[];
  cc: string[];
  bcc: string[];
  subject: string;
  cost: { amount: string; currency: string };
  tags: string[];
  metadata: Record<string, string>;
  events: EmailEvent[];
  created_at: string;
}

export interface EmailContent {
  html: string | null;
  text: string | null;
  headers: Record<string, string>;
}

export interface Delivery {
  id: string;
  endpoint_id: string;
  status: "pending" | "succeeded" | "failed";
  attempts: number;
  last_response_status: number | null;
  last_error: string | null;
  next_attempt_at: string | null;
}

export interface TwixtEvent {
  id: string;
  type: string;
  sequence: number;
  created_at: string;
  data: { id?: string; object?: string; status?: string };
  deliveries: Delivery[];
}

export interface ApiKey {
  id: string;
  name: string;
  mode: Mode;
  last_four: string;
  created_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
  secret?: string;
}

export interface WebhookEndpoint {
  id: string;
  url: string;
  events: string[];
  description: string;
  status: "enabled" | "disabled";
  disabled_reason: string | null;
  created_at: string;
  secret?: string;
}

/** Every event type an endpoint can subscribe to, grouped for display. */
export interface Balance {
  available: Money;
  reserved: Money;
  daily_spend_limit: Money;
  spent_today: Money;
  /** False while live sending is suspended. */
  live: boolean;
  suspension: { reason: string; suspended_at: string } | null;
}

export interface BalanceTransaction {
  id: string;
  type: "top_up" | "credit" | "charge" | "refund" | "refund_reversal";
  amount: Money;
  reference: string;
  created_at: string;
}

export interface TopUpOptions {
  available: boolean;
  minimum: Money;
  maximum: Money;
}

export interface TopUp {
  id: string;
  status: "created" | "paid" | "expired";
  amount: Money;
  /** Only in the response that creates it. */
  checkout?: { key_id: string; order_id: string; amount_paise: number; currency: string };
}

export interface Suppression {
  id: string;
  email: string;
  reason: string;
  email_id: string | null;
  verification_id: string | null;
  created_at: string;
}

export interface Domain {
  id: string;
  name: string;
  status: "pending" | "verified" | "failed";
  dns_records: { type: string; name: string; value: string }[];
  verified_at: string | null;
  created_at: string;
}

export const eventTypes = {
  Verifications: ["verification.created", "verification.verified", "verification.failed", "verification.expired", "verification.canceled", "verification.blocked", "verification.bounced", "verification.complained"],
  Emails: ["email.sent", "email.delivered", "email.bounced", "email.complained", "email.failed"],
  Domains: ["domain.verified", "domain.failed"],
  Wallet: ["balance.topped_up", "balance.credited", "balance.refunded", "balance.refund_reversed"],
  Project: ["project.suspended", "project.resumed"],
} as const;
