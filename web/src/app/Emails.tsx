import { PageHead } from "./Shell";
import { currentOrg, orgApi, useApi } from "../lib/account";
import type { Email } from "./types";

const when = (iso: string) => new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

export function EmailRows({ rows, error }: { rows: Email[] | null; error: string | null }) {
  if (error) return <p className="empty">{error}</p>;
  if (!rows) return <p className="empty">Loading...</p>;
  if (rows.length === 0) return <p className="empty">Nothing sent yet. Emails show up here as soon as you send one.</p>;
  return (
    <div className="table" role="table">
      <div className="tr th" role="row"><span>To</span><span>Subject</span><span>Status</span><span>Sent</span></div>
      {rows.map((e) => (
        <div className="tr" role="row" key={e.id}>
          <span className="truncate">{e.to.join(", ")}</span>
          <span className="truncate">{e.subject || <span className="muted">{e.content_deleted ? "Deleted after sending" : "No subject"}</span>}</span>
          <span><span className={`pill pill-${e.status}`}>{e.status}</span></span>
          <span className="muted">{when(e.created_at)}</span>
        </div>
      ))}
    </div>
  );
}

export default function Emails() {
  const org = currentOrg()?.id ?? "";
  const { data, error } = useApi(() => orgApi<{ data: Email[] }>("/v1/emails?limit=50"), [org]);
  return (
    <>
      <PageHead title="Emails" intro="Every email you send. We delete the content once it's delivered and keep the receipt." />
      <section className="card"><EmailRows rows={data?.data ?? null} error={error} /></section>
    </>
  );
}
