import { ArrowRight01Icon, CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import { PageHead } from "./Shell";
import { TestSend } from "./parts";
import { orgApi, useApi, useMe, currentOrg } from "../lib/account";
import { fmt, type Domain, type Email, type Usage } from "./types";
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

      <div className="stats">
        <Stat label="Sent today" value={usage.data ? fmt(usage.data.used_today) : "-"} />
        <Stat label="Domains" value={domains.data ? String(domains.data.data.length) : "-"} sub={verified ? <><Icon icon={CheckmarkCircle02Icon} size={14} /> {verified.name}</> : undefined} />
        <Stat label="Recent" value={emails.data ? String(emails.data.data.length) : "-"} />
      </div>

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

function Stat({ label, value, sub }: { label: string; value: string; sub?: React.ReactNode }) {
  return (
    <div className="stat">
      <p className="stat-label">{label}</p>
      <p className="stat-value">{value}</p>
      {sub && <p className="stat-sub">{sub}</p>}
    </div>
  );
}
