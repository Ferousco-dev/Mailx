import { useState } from "react";
import { PageHead } from "./Shell";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { currentOrg, orgApi, useApi } from "../lib/account";
import { PLAN_NAME, fmt, hoursToReset, type Usage } from "./types";

export default function Billing() {
  const org = currentOrg()?.id ?? "";
  const { data: u, error } = useApi(() => orgApi<Usage>("/v1/usage"), [org]);
  return (
    <>
      <PageHead title="Plan and billing" />
      <section className="card">
        {error && <p className="empty">{error}</p>}
        {u && !u.metered && <p className="empty">This server doesn't charge for email.</p>}
        {u && u.metered && (
          <dl className="facts">
            <div><dt>Plan</dt><dd>{PLAN_NAME[u.plan] ?? u.plan}</dd></div>
            <div><dt>Free today</dt><dd>{fmt(u.free_left_today)} of {fmt(u.free_daily)} left, resets in {hoursToReset()} hours</dd></div>
            <div><dt>Balance</dt><dd>{fmt(u.credit_emails)} emails</dd></div>
            <div><dt>Sent today</dt><dd>{fmt(u.used_today)}</dd></div>
          </dl>
        )}
      </section>
      {u && u.metered && <TopUp org={org} />}
    </>
  );
}

const AMOUNTS = [10, 25, 100];

/** Pay-as-you-go top-up: $1 buys 1,000 emails. Payment happens on Paystack. */
function TopUp({ org }: { org: string }) {
  const [busy, setBusy] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  async function buy(dollars: number) {
    setBusy(dollars);
    setError(null);
    try {
      const { authorization_url } = await authed<{ authorization_url: string }>("/v1/billing/checkout", { method: "POST", body: { tenant_id: org, amount_cents: dollars * 100 } });
      if (new URL(authorization_url).protocol !== "https:") throw new ApiError(0, "checkout", "Could not open checkout. Try again.");
      window.location.assign(authorization_url);
    } catch (e) {
      setError(e instanceof ApiError && e.status !== 404 ? e.message : "Payments aren't set up on this server yet.");
      setBusy(null);
    }
  }
  return (
    <section className="card">
      <h2>Add emails</h2>
      <p className="muted small">$1 buys 1,000 emails.</p>
      <AuthAlert message={error} />
      <div className="amounts">
        {AMOUNTS.map((d) => (
          <button key={d} type="button" className="amount" onClick={() => buy(d)} disabled={busy !== null}>
            <b>${d}</b><span>{fmt(d * 1000)} emails</span>
          </button>
        ))}
      </div>
    </section>
  );
}
