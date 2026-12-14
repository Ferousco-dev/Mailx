export type DNSRecord = { type: string; name: string; value: string };
export type Domain = { id: string; name: string; ownership_state: "pending" | "verified"; records: DNSRecord[]; created_at: string; verified_at?: string | null };
export type DkimKey = { selector: string; status: string; dns: DNSRecord };
export type DkimStatus = { signing: boolean; active: DkimKey | null; pending: DkimKey | null };
export type Spf = { status: string; expected: { action: string; type?: string; name?: string; value?: string } };
export type Usage = {
  metered: boolean; plan: string; credit_emails: number; used_today: number;
  free_daily: number; free_left_today: number; daily_cap: number;
};
export type OrgKey = { id: string; name: string; scopes: string[]; created_at: string; last_used_at?: string | null; revoked_at?: string | null; expires_at?: string | null; status?: string };
export type EmailTag = { name: string; value: string };
export type EmailAttachment = { filename: string; content_type: string; size_bytes: number; content_id?: string };
export type Email = {
  id: string;
  from: string;
  to: string[] | null;
  cc?: string[] | null;
  subject: string;
  status: string;
  created_at: string;
  delivered_at?: string | null;
  content_deleted?: boolean;
  tags?: EmailTag[];
  attachments?: EmailAttachment[];
};

export const PLAN_NAME: Record<string, string> = { free: "Free", payg: "Pay as you go", plus: "Plus", pro: "Pro" };

export const fmt = (n: number) => n.toLocaleString("en-US");

/** Hours until the free allowance resets at midnight UTC. */
export function hoursToReset(now = new Date()): number {
  const next = Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate() + 1);
  return Math.max(1, Math.ceil((next - now.getTime()) / 3_600_000));
}

export const shortDate = (iso: string) => new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" });
