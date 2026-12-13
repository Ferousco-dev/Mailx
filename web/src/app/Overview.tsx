import { ArrowRight01Icon, CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import { PageHead } from "./Shell";
import { Skel, SkelText } from "./Skeleton";
import { TestSend } from "./parts";
import { orgApi, useApi, useMe, currentOrg } from "../lib/account";
import { PLAN_NAME, fmt, hoursToReset, type Domain, type Email, type Usage } from "./types";
import { EmailRows } from "./Emails";

function greeting(now = new Date()) {
  const h = now.getHours();
  return h < 12 ? "Good morning" : h < 17 ? "Good afternoon" : "Good evening";
}

export default function Overview() {
  const { me } = useMe();
  const org = currentOrg()?.id ?? "";
  const domains = useApi(() => orgApi<{ data: Domain[] }>("/v1/domains"), [org]);
  const emails = useApi(() => orgApi<{ data: Email[] }>("/v1/emails?limit=8"), [org]);
  const usage = useApi(() => orgApi<Usage>("/v1/usage"), [org]);
  const verified = domains.data?.data.find((d) => d.ownership_state === "verified");
  const date = new Date().toLocaleDateString("en-US", { weekday: "long", month: "long", day: "numeric" });
  const first = me?.name.split(" ")[0] ?? "";

  return (
    <>
      <p className="page-date">{date}</p>
      <PageHead title={`${greeting()}${first ? `, ${first}` : ""}`} />

      {domains.data && !verified && (
        <Link className="setup-banner" to="/setup">
          <div>
            <b>Finish setting up</b>
            <span>Connect a domain to start sending.</span>
          </div>
          <Icon icon={ArrowRight01Icon} />
        </Link>
      )}

      {!usage.data && !usage.error ? (
        <div className="billing" role="status" aria-label="Loading">
          <Skel className="plan-skel" h={0} r={22} />
          <div className="card"><SkelText lines={4} /></div>
        </div>
      ) : (
        <div className="billing">
          <TodayCard u={usage.data} />
          <dl className="facts card">
            <div><dt>Workspace</dt><dd>{currentOrg()?.name ?? "None"}</dd></div>
            <div><dt>Domains</dt><dd>{domains.data ? fmt(domains.data.data.length) : "..."}</dd></div>
            <div>
              <dt>Sending from</dt>
              <dd>{verified ? <span className="fact-ok"><Icon icon={CheckmarkCircle02Icon} size={15} /> {verified.name}</span> : domains.data ? <Link to="/domains" className="text-link">Add a domain</Link> : "..."}</dd>
            </div>
            <div><dt>Recent emails</dt><dd>{emails.data ? fmt(emails.data.data.length) : "..."}</dd></div>
            <div><dt>Plan</dt><dd><Link to="/billing" className="text-link">{usage.data ? PLAN_NAME[usage.data.plan] ?? usage.data.plan : "View"}</Link></dd></div>
          </dl>
        </div>
      )}

      {verified && (
        <section className="card">
          <h2>Send a test</h2>
          <TestSend domain={verified.name} to={me?.email ?? ""} />
        </section>
      )}

      <section className="card">
        <div className="card-head">
          <h2>Recent emails</h2>
          <Link to="/emails" className="text-link">View all</Link>
        </div>
        <EmailRows rows={emails.data?.data ?? null} error={emails.error} />
      </section>
    </>
  );
}

/** Today at a glance, as a card like the plan card on Plan and billing. */
function TodayCard({ u }: { u: Usage | null }) {
  const capped = u ? u.plan === "plus" || u.plan === "pro" : false;
  const total = !u || !u.metered ? 0 : capped ? u.daily_cap : u.free_daily;
  const left = !u || !u.metered ? null : capped ? Math.max(0, u.daily_cap - u.used_today) : u.free_left_today;
  const share = total > 0 && u ? Math.min(1, u.used_today / total) : 0;
  return (
    <section className="plan-card" aria-label="Today">
      <div className="plan-card-top">
        <span className="plan-card-brand">Today</span>
        {u && <span className="plan-card-pill">{PLAN_NAME[u.plan] ?? u.plan}</span>}
      </div>
      <div>
        <p className="plan-card-big">{u ? fmt(u.used_today) : "0"}</p>
        <p className="plan-card-sub">emails sent today</p>
        {total > 0 && (
          <div className="plan-card-bar" role="meter" aria-label="Sent today" aria-valuemin={0} aria-valuemax={total} aria-valuenow={u?.used_today ?? 0}>
            <span style={{ width: `${Math.round(share * 100)}%` }} />
          </div>
        )}
      </div>
      <div className="plan-card-foot">
        <span><small>Left today</small>{left === null ? "No limit" : fmt(left)}</span>
        <span><small>Resets in</small>{hoursToReset()}h</span>
      </div>
    </section>
  );
}
