import { useState, type FormEvent } from "react";
import { ArrowDown01Icon, WebhookIcon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { PageHead } from "./Shell";
import { SkelList, SkelText } from "./Skeleton";
import EmptyState from "./EmptyState";
import { confirm } from "./Confirm";
import { CopyButton } from "./parts";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { currentOrg, orgApi, useApi, useIsOwner } from "../lib/account";
import { shortDate } from "./types";

type Webhook = { id: string; url: string; events: string[]; created_at: string };
type Delivery = {
  id: string;
  status: string;
  attempt_count: number;
  last_response_code?: number | null;
  last_error_category?: string | null;
  created_at: string;
  delivered_at?: string | null;
  failed_at?: string | null;
  next_attempt_at?: string | null;
};

/** Every event a webhook can receive, in the order people think about them. */
const EVENTS: { id: string; label: string }[] = [
  { id: "email.queued", label: "Queued" },
  { id: "email.delivered", label: "Delivered" },
  { id: "email.delivery_delayed", label: "Delayed" },
  { id: "email.bounced", label: "Bounced" },
  { id: "email.failed", label: "Failed" },
  { id: "email.complained", label: "Marked as spam" },
  { id: "email.suppressed", label: "Suppressed" },
  { id: "email.unsubscribed", label: "Unsubscribed" },
];
const DEFAULT_EVENTS = ["email.delivered", "email.bounced", "email.failed", "email.complained"];
const label = (id: string) => EVENTS.find((e) => e.id === id)?.label ?? id;
const order = (id: string) => { const i = EVENTS.findIndex((e) => e.id === id); return i < 0 ? EVENTS.length : i; };
const eventNames = (ids: string[]) => [...ids].sort((a, b) => order(a) - order(b)).map(label).join(", ");

/** The server's reason for refusing a URL is technical; say it plainly. */
function hookError(e: unknown): string {
  if (e instanceof ApiError && e.code === "invalid_webhook") {
    return /resolve/i.test(e.message)
      ? "We couldn't find that address. Check the domain name."
      : "That URL can't receive webhooks. Use a public https address.";
  }
  return msg(e);
}
const msg = (e: unknown) => (e instanceof ApiError ? e.message : "Something went wrong. Try again.");
const when = (iso: string) => new Date(iso).toLocaleString("en-US", { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });

/** The signing secret is shown once, like an API key. */
function SecretReveal({ value }: { value: string }) {
  return (
    <div className="key-reveal">
      <code>{value}</code>
      <CopyButton text={value} />
      <p>This is the signing secret. Copy it now, you won't see it again.</p>
    </div>
  );
}

export default function Webhooks() {
  const org = currentOrg()?.id ?? "";
  const owner = useIsOwner();
  const { data, error, reload } = useApi(() => orgApi<{ data: Webhook[] }>("/v1/webhooks?limit=100"), [org]);
  const [url, setUrl] = useState("");
  const [events, setEvents] = useState<string[]>(DEFAULT_EVENTS);
  const [busy, setBusy] = useState(false);
  const [fail, setFail] = useState<string | null>(null);
  const [secret, setSecret] = useState<string | null>(null);
  const [open, setOpen] = useState<string | null>(null);

  function toggle(id: string) {
    setEvents((cur) => (cur.includes(id) ? cur.filter((e) => e !== id) : [...cur, id]));
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    const target = url.trim();
    if (!/^https?:\/\/\S+$/i.test(target)) return setFail("Enter the full URL of your endpoint, starting with https://");
    if (events.length === 0) return setFail("Pick at least one event to send.");
    setBusy(true);
    setFail(null);
    setSecret(null);
    try {
      const made = await orgApi<Webhook & { signing_secret: string }>("/v1/webhooks", { method: "POST", body: { url: target, events } });
      setSecret(made.signing_secret);
      setUrl("");
      setEvents(DEFAULT_EVENTS);
      reload();
    } catch (err) {
      setFail(hookError(err));
    } finally {
      setBusy(false);
    }
  }

  async function rotate(w: Webhook) {
    const ok = await confirm({
      title: "Make a new signing secret?",
      text: "The old secret stops working at once. Update your server with the new one before the next event arrives.",
      yes: "Make new secret",
    });
    if (!ok) return;
    setFail(null);
    try {
      const res = await orgApi<{ signing_secret: string }>(`/v1/webhooks/${encodeURIComponent(w.id)}/rotate-secret`, { method: "POST" });
      setSecret(res.signing_secret);
      window.scrollTo({ top: 0 });
    } catch (err) {
      setFail(msg(err));
    }
  }

  async function remove(w: Webhook) {
    const ok = await confirm({ title: "Delete this webhook?", text: `Events stop going to ${w.url}. This can't be undone.`, yes: "Delete webhook", danger: true });
    if (!ok) return;
    setFail(null);
    try {
      await orgApi(`/v1/webhooks/${encodeURIComponent(w.id)}`, { method: "DELETE" });
      if (open === w.id) setOpen(null);
      reload();
    } catch (err) {
      setFail(msg(err));
    }
  }

  const list = data?.data ?? [];
  return (
    <>
      <PageHead title="Webhooks" intro="We POST a signed JSON event to your URL when an email is delivered, bounces and more." />

      {owner && (
        <section className="card">
          <h2>Add an endpoint</h2>
          <form className="inline-form" onSubmit={submit} noValidate>
            <AuthAlert message={fail} />
            <label className="sr-only" htmlFor="hook-url">Endpoint URL</label>
            <div className="combo">
              <Icon icon={WebhookIcon} size={18} className="combo-lead" />
              <input id="hook-url" className="combo-input" placeholder="https://example.com/mailx/events" value={url} onChange={(e) => setUrl(e.target.value)} inputMode="url" autoComplete="off" />
              <button className="btn btn-primary" type="submit" disabled={busy}>{busy ? "Adding..." : "Add endpoint"}</button>
            </div>
            <fieldset className="event-picks">
              <legend>Send these events</legend>
              {EVENTS.map((ev) => (
                <label key={ev.id} className={`event-pick${events.includes(ev.id) ? " is-on" : ""}`}>
                  <input type="checkbox" checked={events.includes(ev.id)} onChange={() => toggle(ev.id)} />
                  {ev.label}
                </label>
              ))}
            </fieldset>
          </form>
          {secret && <SecretReveal value={secret} />}
        </section>
      )}
      {!owner && fail && <AuthAlert message={fail} />}
      {owner === false && <p className="muted small">Only workspace owners can add or change webhooks.</p>}

      {error && <p className="empty">{error}</p>}
      {!data && !error && <SkelList rows={2} />}
      {data && list.length === 0 && <EmptyState art="webhooks" title="No webhooks yet" text={owner === false ? "A workspace owner can add one. Events then go to that URL as emails send." : "Add an endpoint and we'll tell your server what happens to every email."} />}
      {list.length > 0 && (
        <ul className="list">
          {list.map((w) => {
            const isOpen = open === w.id;
            return (
              <li key={w.id} className={`list-item${isOpen ? " is-open" : ""}`}>
                <button type="button" className="list-head" aria-expanded={isOpen} onClick={() => setOpen(isOpen ? null : w.id)}>
                  <span className="tile"><Icon icon={WebhookIcon} size={18} /></span>
                  <span className="list-text">
                    <b>{w.url}</b>
                    <small>{eventNames(w.events)}</small>
                  </span>
                  <Icon icon={ArrowDown01Icon} size={18} className={`chev${isOpen ? " is-up" : ""}`} />
                </button>
                {isOpen && (
                  <div className="list-body">
                    <Deliveries id={w.id} />
                    {owner && (
                      <div className="row-actions">
                        <button type="button" className="btn btn-ghost btn-sm" onClick={() => rotate(w)}>New signing secret</button>
                        <button type="button" className="btn btn-ghost btn-sm btn-danger-text" onClick={() => remove(w)}>Delete</button>
                      </div>
                    )}
                    <p className="muted small">Added {shortDate(w.created_at)}</p>
                  </div>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </>
  );
}

function deliveryState(d: Delivery): { text: string; cls: string } {
  if (d.status === "succeeded" || d.delivered_at) return { text: "Sent", cls: "is-ok" };
  if (d.status === "failed" || d.failed_at) return { text: "Failed", cls: "is-bad" };
  if (d.status === "cancelled") return { text: "Cancelled", cls: "" };
  return { text: d.attempt_count > 0 ? "Retrying" : "Waiting", cls: "is-wait" };
}

/** The last events sent to one endpoint, newest first. */
function Deliveries({ id }: { id: string }) {
  const { data, error, reload, loading } = useApi(() => orgApi<{ data: Delivery[] }>(`/v1/webhooks/${encodeURIComponent(id)}/deliveries?limit=20`), [id]);
  if (error) return <p className="empty">{error}</p>;
  if (!data) return <SkelText lines={3} />;
  if (data.data.length === 0) return <p className="empty">Nothing sent yet. Events show up here once an email sends.</p>;
  return (
    <div className="deliveries">
      <div className="deliveries-head">
        <h3>Recent deliveries</h3>
        <button type="button" className="btn btn-ghost btn-sm" onClick={reload} disabled={loading}>Refresh</button>
      </div>
      <table className="dlv-table">
        <thead>
          <tr><th>Status</th><th>Response</th><th>Tries</th><th>Time</th></tr>
        </thead>
        <tbody>
          {data.data.map((d) => {
            const s = deliveryState(d);
            return (
              <tr key={d.id}>
                <td><span className={`status ${s.cls}`}>{s.text}</span></td>
                <td>{d.last_response_code ? `HTTP ${d.last_response_code}` : d.last_error_category ? d.last_error_category.replace(/_/g, " ") : "-"}</td>
                <td>{d.attempt_count}</td>
                <td>{when(d.created_at)}</td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}
