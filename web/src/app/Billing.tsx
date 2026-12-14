import { PageHead } from "./Shell";
import ComingSoon from "../components/ComingSoon";
import { Skel, SkelText } from "./Skeleton";
import { useEffect, useState, type FormEvent } from "react";
import { currentOrg, orgApi, useApi, useIsOwner } from "../lib/account";
import { ApiError } from "../lib/api";
import { AuthAlert } from "../auth/AuthFields";
import { topUpProblem } from "../lib/topup";
import { PLAN_NAME, fmt, hoursToReset, type Usage } from "./types";

export default function Billing() {
  const org = currentOrg()?.id ?? "";
  const { data: u, error } = useApi(() => orgApi<Usage>("/v1/usage"), [org]);
  return (
    <>
      <PageHead title="Plan and billing" />
      {error && <p className="empty">{error}</p>}
      {!u && !error && (
        <div className="billing" role="status" aria-label="Loading">
          <Skel className="plan-skel" h={0} r={22} />
          <div className="card"><SkelText lines={4} /></div>
        </div>
      )}
      {u && !u.metered && <p className="empty">This server doesn't charge for email.</p>}
      {u && u.metered && (
        <div className="billing">
          <PlanCard u={u} />
          <dl className="facts card">
            <div><dt>Plan</dt><dd>{PLAN_NAME[u.plan] ?? u.plan}</dd></div>
            <div><dt>Free today</dt><dd>{fmt(u.free_left_today)} of {fmt(u.free_daily)}</dd></div>
            <div><dt>Balance</dt><dd>{fmt(u.credit_emails)} emails</dd></div>
            <div><dt>Sent today</dt><dd>{fmt(u.used_today)}</dd></div>
            <div><dt>Resets</dt><dd>In {hoursToReset()} hours</dd></div>
          </dl>
        </div>
      )}
      {u && u.metered && <TopUp />}
      {u && u.metered && <AutoTopUp org={org} />}
    </>
  );
}

/** The plan as a card you could hold: what you can still send today, up front. */
function PlanCard({ u }: { u: Usage }) {
  const capped = u.plan === "plus" || u.plan === "pro";
  const left = capped ? Math.max(0, u.daily_cap - u.used_today) : u.free_left_today;
  const total = capped ? u.daily_cap : u.free_daily;
  const used = total > 0 ? Math.min(1, (total - left) / total) : 0;
  return (
    <section className="plan-card" aria-label="Your plan">
      <div className="plan-card-top">
        <span className="plan-card-brand">MailX</span>
        <span className="plan-card-pill">{PLAN_NAME[u.plan] ?? u.plan}</span>
      </div>
      <div>
        <p className="plan-card-big">{fmt(left)}</p>
        <p className="plan-card-sub">emails left today</p>
        <div className="plan-card-bar" role="meter" aria-label="Used today" aria-valuemin={0} aria-valuemax={total} aria-valuenow={total - left}>
          <span style={{ width: `${Math.round(used * 100)}%` }} />
        </div>
      </div>
      <div className="plan-card-foot">
        <span><small>Balance</small>{fmt(u.credit_emails)}</span>
        <span><small>Resets in</small>{hoursToReset()}h</span>
      </div>
    </section>
  );
}

/** Buying emails opens after the test month. No prices or buy buttons in the page until then. */
function TopUp() {
  return (
    <section className="card">
      <div className="card-head">
        <h2>Add emails</h2>
      </div>
      <ComingSoon rows={3} />
    </section>
  );
}

type AutoTopUpState = {
  enabled: boolean; below_cents: number; amount_cents: number; monthly_cap_cents: number;
  spent_cents: number; available: boolean;
};
type Subscription = { plan: string; card_on_file: boolean; auto_topup: AutoTopUpState };

const dollars = (cents: number) => String(Math.round(cents / 100));

/**
 * Opt-in automatic top-up (DEC-285). Shown only once a card is saved, which
 * takes one top-up by hand, so it stays hidden during the test month.
 */
function AutoTopUp({ org }: { org: string }) {
  const owner = useIsOwner();
  const sub = useApi(() => orgApi<Subscription>(`/v1/billing/subscription?tenant_id=${encodeURIComponent(org)}`), [org]);
  const [on, setOn] = useState(false);
  const [below, setBelow] = useState("");
  const [amount, setAmount] = useState("");
  const [cap, setCap] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);
  const a = sub.data?.auto_topup;

  useEffect(() => {
    if (!a) return;
    setOn(a.enabled);
    setBelow(dollars(a.below_cents));
    setAmount(dollars(a.amount_cents));
    setCap(dollars(a.monthly_cap_cents));
  }, [a]);

  if (!sub.data || !a || !a.available || sub.data.plan !== "payg" || !sub.data.card_on_file) return null;

  const dirty = on !== a.enabled || below !== dollars(a.below_cents) || amount !== dollars(a.amount_cents) || cap !== dollars(a.monthly_cap_cents);
  const canEdit = owner === true;

  async function save(e: FormEvent) {
    e.preventDefault();
    setSaved(false);
    const [b, m, c] = [below, amount, cap].map((v) => Number(v.trim()));
    const problem = topUpProblem(b, m, c);
    if (problem) return setError(problem);
    setError(null);
    setBusy(true);
    try {
      await orgApi("/v1/billing/auto-topup", {
        method: "PATCH",
        body: { tenant_id: org, enabled: on, below_cents: b * 100, amount_cents: m * 100, monthly_cap_cents: c * 100 },
      });
      sub.reload();
      setSaved(true);
    } catch (err) {
      setError(err instanceof ApiError ? (err.code === "invalid_auto_topup" ? "Check the amounts and try again." : err.message) : "Something went wrong. Try again.");
    } finally {
      setBusy(false);
    }
  }

  const money = (id: string, label: string, value: string, set: (v: string) => void, after?: string) => (
    <label className="topup-field" htmlFor={id}>
      <span>{label}</span>
      <span className="topup-input">
        <span aria-hidden="true">$</span>
        <input id={id} className="field-plain" inputMode="numeric" value={value} disabled={!canEdit || !on}
          onChange={(e) => { set(e.target.value.replace(/[^0-9]/g, "")); setSaved(false); }} />
      </span>
      {after && <small>{after}</small>}
    </label>
  );

  return (
    <section className="card">
      <div className="card-head"><h2>Automatic top-up</h2></div>
      <form className="inline-form" onSubmit={save} noValidate>
        <label className="toggle">
          <input type="checkbox" role="switch" checked={on} disabled={!canEdit} onChange={(e) => { setOn(e.target.checked); setSaved(false); }} />
          <span className="toggle-text">
            <b>Top up when my balance runs low</b>
            <small>Off unless you turn it on. We charge your saved card and email you each time.</small>
          </span>
        </label>
        {on && (
          <div className="topup-rule">
            {money("topup-below", "When balance is below", below, setBelow)}
            {money("topup-amount", "Add", amount, setAmount)}
            {money("topup-cap", "Spend at most", cap, setCap, "every 30 days")}
          </div>
        )}
        <p className="muted topup-note">
          {a.spent_cents > 0 ? `Charged $${(a.spent_cents / 100).toFixed(2)} in the last 30 days. ` : ""}
          If a charge fails, we turn this off.
        </p>
        {owner === false && <p className="muted topup-note">Only owners can change this.</p>}
        {canEdit && dirty && (
          <div className="row-actions">
            <button type="submit" className="btn btn-primary btn-sm" disabled={busy}>{busy ? "Saving..." : "Save"}</button>
          </div>
        )}
        {saved && !dirty && <p className="ok-note">Saved.</p>}
        <AuthAlert message={error} />
      </form>
    </section>
  );
}
