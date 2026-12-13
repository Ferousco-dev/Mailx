import { PageHead } from "./Shell";
import { SkelTable } from "./Skeleton";
import EmptyState from "./EmptyState";
import { useEffect, useState } from "react";
import { ApiError } from "../lib/api";
import { currentOrg, orgApi } from "../lib/account";
import type { Email } from "./types";

const when = (iso: string) => new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

export function EmailRows({ rows, error }: { rows: Email[] | null; error: string | null }) {
  if (error) return <p className="empty">{error}</p>;
  if (!rows) return <SkelTable />;
  if (rows.length === 0) return <EmptyState bare art="emails" title="No emails yet" text="They show up here as soon as you send one." />;
  return (
    <div className="table emails" role="table">
      <div className="tr th" role="row"><span>To</span><span>Subject</span><span>Status</span><span>Sent</span></div>
      {rows.map((e) => (
        <div className="tr" role="row" key={e.id}>
          <span className="truncate">{e.to?.length ? e.to.join(", ") : <span className="muted">Erased</span>}</span>
          <span className="truncate">{e.subject || <span className="muted">{e.content_deleted ? "Deleted after sending" : "No subject"}</span>}</span>
          <span><span className={`pill pill-${e.status}`}>{e.status}</span></span>
          <span className="muted">{when(e.created_at)}</span>
        </div>
      ))}
    </div>
  );
}

type Page = { data: Email[]; next_cursor?: string | null };

export default function Emails() {
  const org = currentOrg()?.id ?? "";
  const [rows, setRows] = useState<Email[] | null>(null);
  const [cursor, setCursor] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function load(after: string | null, live = () => true) {
    setBusy(true);
    try {
      const page = await orgApi<Page>("/v1/emails?limit=50" + (after ? `&cursor=${encodeURIComponent(after)}` : ""));
      if (!live()) return;
      setRows((r) => (after && r ? [...r, ...page.data] : page.data));
      setCursor(page.next_cursor || null);
      setError(null);
    } catch (e) {
      if (live()) setError(e instanceof ApiError ? e.message : "Something went wrong.");
    } finally {
      if (live()) setBusy(false);
    }
  }

  useEffect(() => {
    let live = true;
    setRows(null);
    load(null, () => live);
    return () => {
      live = false;
    };
  }, [org]); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <>
      <PageHead title="Emails" intro="Every email you send. We delete the content once it's delivered and keep the receipt." />
      <section className="card">
        <EmailRows rows={rows} error={rows ? null : error} />
        {rows && error && <p className="empty">{error}</p>}
        {cursor && (
          <div className="more">
            <button className="btn" type="button" onClick={() => load(cursor)} disabled={busy}>{busy ? "Loading..." : "Load older emails"}</button>
          </div>
        )}
      </section>
    </>
  );
}
