import { ArrowRight01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import { orgApi, useApi } from "../lib/account";
import { PLAN_NAME, fmt, hoursToReset, type Usage } from "./types";

/** Bottom of the sidebar: what the plan leaves you today. */
export default function UsageCard({ org, onNavigate }: { org: string; onNavigate?: () => void }) {
  const { data: u } = useApi(() => orgApi<Usage>("/v1/usage"), [org]);
  if (!u || !u.metered) return null;
  const resets = `Resets in ${hoursToReset()} hours`;
  let label: string, big: number, unit: string, line: string;
  if (u.plan === "payg") {
    label = "Pay as you go";
    big = u.credit_emails;
    unit = "emails";
    line = u.free_left_today > 0 ? `Plus ${fmt(u.free_left_today)} free today` : `Free emails back in ${hoursToReset()} hours`;
  } else if (u.plan === "plus" || u.plan === "pro") {
    label = `${PLAN_NAME[u.plan]} plan`;
    big = Math.max(0, u.daily_cap - u.used_today);
    unit = "left today";
    line = resets;
  } else {
    label = "Free plan";
    big = u.free_left_today;
    unit = "emails left today";
    line = resets;
  }
  return (
    <section className="usage" aria-label="Usage">
      <p className="usage-label">{label}</p>
      <p className="usage-big"><b>{fmt(big)}</b> <span>{unit}</span></p>
      <p className="usage-line">{line}</p>
      <Link className="usage-btn" to="/billing" onClick={onNavigate}>
        Plan and billing <Icon icon={ArrowRight01Icon} size={16} />
      </Link>
    </section>
  );
}
