import { PageHead } from "./Shell";
import ComingSoon from "../components/ComingSoon";
import { Skel, SkelText } from "./Skeleton";
import { currentOrg, orgApi, useApi } from "../lib/account";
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
