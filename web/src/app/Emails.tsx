import { Search01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { PageHead } from "./Shell";
import { SkelTable } from "./Skeleton";
import EmptyState from "./EmptyState";
import { useEffect, useState } from "react";
import { ApiError } from "../lib/api";
import { currentOrg, orgApi } from "../lib/account";
import type { Email } from "./types";

const when = (iso: string) => new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / (1024 * 1024)).toFixed(1)} MB`;
}

export function EmailRows({
  rows,
  error,
  onSelect,
  selectedId,
}: {
  rows: Email[] | null;
  error: string | null;
  onSelect?: (email: Email) => void;
  selectedId?: string | null;
}) {
  if (error) return <p className="empty">{error}</p>;
  if (!rows) return <SkelTable />;
  if (rows.length === 0) return <EmptyState bare art="emails" title="No emails yet" text="They show up here as soon as you send one." />;
  return (
    <div className="table emails" role="table">
      <div className="tr th" role="row"><span>To</span><span>Subject</span><span>Status</span><span>Sent</span></div>
      {rows.map((e) => {
        const clickable = Boolean(onSelect);
        const active = selectedId === e.id;
        return (
          <div
            className={`tr${clickable ? " tr-click" : ""}${active ? " tr-selected" : ""}`}
            role="row"
            key={e.id}
            onClick={onSelect ? () => onSelect(e) : undefined}
            onKeyDown={onSelect ? (ev) => { if (ev.key === "Enter" || ev.key === " ") { ev.preventDefault(); onSelect(e); } } : undefined}
            tabIndex={clickable ? 0 : undefined}
          >
            <span className="truncate">{e.to?.length ? e.to.join(", ") : <span className="muted">Erased</span>}</span>
            <span className="truncate email-subj-cell">
              <span className="truncate">{e.subject || <span className="muted">{e.content_deleted ? "Deleted after sending" : "No subject"}</span>}</span>
              {e.tags && e.tags.length > 0 && (
                <span className="tag-list">
                  {e.tags.slice(0, 3).map((t) => (
                    <span className="tag-badge" key={`${t.name}:${t.value}`}>{t.name}:{t.value}</span>
                  ))}
                  {e.tags.length > 3 && <span className="tag-badge">+{e.tags.length - 3}</span>}
                </span>
              )}
            </span>
            <span><span className={`pill pill-${e.status}`}>{e.status}</span></span>
            <span className="muted">{when(e.created_at)}</span>
          </div>
        );
      })}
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

  const [tagInput, setTagInput] = useState("");
  const [activeTag, setActiveTag] = useState("");

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detail, setDetail] = useState<Email | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  async function load(after: string | null, tag: string, live = () => true) {
    setBusy(true);
    try {
      const qs = new URLSearchParams({ limit: "50" });
      if (after) qs.set("cursor", after);
      if (tag) qs.set("tag", tag);
      const page = await orgApi<Page>(`/v1/emails?${qs.toString()}`);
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
    setSelectedId(null);
    setDetail(null);
    load(null, activeTag, () => live);
    return () => {
      live = false;
    };
  }, [org, activeTag]); // eslint-disable-line react-hooks/exhaustive-deps

  async function inspectEmail(email: Email) {
    if (selectedId === email.id) {
      setSelectedId(null);
      setDetail(null);
      setDetailError(null);
      return;
    }
    setSelectedId(email.id);
    setDetail(email);
    setDetailError(null);
    setDetailLoading(true);
    try {
      const full = await orgApi<Email>(`/v1/emails/${encodeURIComponent(email.id)}`);
      setDetail(full);
    } catch (e) {
      setDetailError(e instanceof ApiError ? e.message : "Could not load email details.");
    } finally {
      setDetailLoading(false);
    }
  }

  function applyTagFilter(ev: React.FormEvent) {
    ev.preventDefault();
    setActiveTag(tagInput.trim());
  }

  function clearTagFilter() {
    setTagInput("");
    setActiveTag("");
  }

  return (
    <>
      <PageHead title="Emails" intro="Every email you send. We delete the content once it's delivered and keep the receipt." />
      <section className="card">
        <form className="email-filter" onSubmit={applyTagFilter}>
          <div className="combo">
            <Icon icon={Search01Icon} size={18} className="combo-lead" />
            <input
              type="text"
              className="combo-input"
              placeholder="Filter by tag, like plan:pro"
              aria-label="Filter by tag"
              value={tagInput}
              onChange={(e) => setTagInput(e.target.value)}
              autoComplete="off"
            />
            <button className="btn btn-primary btn-sm" type="submit" disabled={busy}>Filter</button>
          </div>
          {activeTag && (
            <button className="btn btn-ghost" type="button" onClick={clearTagFilter} disabled={busy}>Clear</button>
          )}
        </form>

        <EmailRows rows={rows} error={rows ? null : error} onSelect={inspectEmail} selectedId={selectedId} />
        {rows && error && <p className="empty">{error}</p>}

        {detail && (
          <div className="email-detail" aria-live="polite">
            <div className="email-detail-head">
              <div>
                <strong>{detail.subject || (detail.content_deleted ? "Content deleted after sending" : "No subject")}</strong>
                <div className="muted email-detail-meta">
                  ID: <code>{detail.id}</code> · From: {detail.from} · To: {detail.to?.length ? detail.to.join(", ") : "Erased"}
                </div>
              </div>
              <button className="btn btn-ghost" type="button" onClick={() => { setSelectedId(null); setDetail(null); }}>Close</button>
            </div>

            {detailLoading && <p className="muted">Loading details...</p>}
            {detailError && <p className="empty">{detailError}</p>}

            <div className="email-detail-section">
              <h4>Tags</h4>
              {detail.tags && detail.tags.length > 0 ? (
                <div className="tag-list">
                  {detail.tags.map((t) => (
                    <span className="tag-badge" key={`${t.name}:${t.value}`}>{t.name}:{t.value}</span>
                  ))}
                </div>
              ) : (
                <p className="muted">No tags on this email.</p>
              )}
            </div>

            <div className="email-detail-section">
              <h4>Attachments</h4>
              {detail.attachments && detail.attachments.length > 0 ? (
                <ul className="attachment-list">
                  {detail.attachments.map((a, idx) => (
                    <li key={`${a.filename}-${idx}`}>
                      <span>{a.filename}</span>
                      <span className="muted">
                        {a.content_type} · {formatBytes(a.size_bytes)}
                        {a.content_id ? ` · inline (cid:${a.content_id})` : ""}
                      </span>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="muted">
                  {detail.content_deleted ? "Attachments are deleted after delivery along with the email body." : "No attachments."}
                </p>
              )}
            </div>
          </div>
        )}

        {cursor && (
          <div className="more">
            <button className="btn" type="button" onClick={() => load(cursor, activeTag)} disabled={busy}>{busy ? "Loading..." : "Load older emails"}</button>
          </div>
        )}
      </section>
    </>
  );
}
