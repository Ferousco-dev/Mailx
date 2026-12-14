import { useState, type FormEvent } from "react";
import { ArrowDown01Icon, Tag01Icon } from "@hugeicons/core-free-icons";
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

type Topic = { id: string; name: string; description?: string; created_at: string };
type Unsub = { id: string; email: string; created_at: string };

const msg = (e: unknown) => (e instanceof ApiError ? e.message : "Something went wrong. Try again.");

export default function Topics() {
  const org = currentOrg()?.id ?? "";
  const owner = useIsOwner();
  const { data, error, reload } = useApi(() => orgApi<{ data: Topic[] }>("/v1/topics"), [org]);
  const [name, setName] = useState("");
  const [about, setAbout] = useState("");
  const [busy, setBusy] = useState(false);
  const [fail, setFail] = useState<string | null>(null);
  const [open, setOpen] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!name.trim()) return setFail("Name the topic, like Newsletter or Product updates.");
    setBusy(true);
    setFail(null);
    try {
      await orgApi("/v1/topics", { method: "POST", body: { name: name.trim(), description: about.trim() } });
      setName("");
      setAbout("");
      reload();
    } catch (err) {
      setFail(msg(err));
    } finally {
      setBusy(false);
    }
  }

  async function remove(t: Topic) {
    const ok = await confirm({
      title: `Delete "${t.name}"?`,
      text: "Its unsubscribe list is deleted too. Emails sent with this topic id after that are refused. This can't be undone.",
      yes: "Delete topic",
      danger: true,
    });
    if (!ok) return;
    setFail(null);
    try {
      await orgApi(`/v1/topics/${encodeURIComponent(t.id)}`, { method: "DELETE" });
      if (open === t.id) setOpen(null);
      reload();
    } catch (err) {
      setFail(msg(err));
    }
  }

  const list = data?.data ?? [];
  return (
    <>
      <PageHead title="Topics" intro="Let people leave one kind of email, like a newsletter, and keep getting the rest." />

      {owner && (
        <section className="card">
          <h2>Create a topic</h2>
          <form className="inline-form" onSubmit={submit} noValidate>
            <AuthAlert message={fail} />
            <label className="sr-only" htmlFor="topic-name">Topic name</label>
            <div className="combo">
              <Icon icon={Tag01Icon} size={18} className="combo-lead" />
              <input id="topic-name" className="combo-input" placeholder="Name it, like Newsletter" value={name} onChange={(e) => setName(e.target.value)} maxLength={128} />
              <button className="btn btn-primary" type="submit" disabled={busy}>{busy ? "Creating..." : "Create topic"}</button>
            </div>
            <label className="sr-only" htmlFor="topic-about">Description</label>
            <input id="topic-about" className="field-plain" placeholder="What people get from it (optional)" value={about} onChange={(e) => setAbout(e.target.value)} maxLength={500} />
          </form>
        </section>
      )}
      {!owner && fail && <AuthAlert message={fail} />}
      {owner === false && <p className="muted small">Only workspace owners can create or delete topics.</p>}

      {error && <p className="empty">{error}</p>}
      {!data && !error && <SkelList rows={2} />}
      {data && list.length === 0 && (
        <EmptyState art="topics" title="No topics yet" text={owner === false ? "A workspace owner can create one. People who unsubscribe then leave only that topic." : "Create one, then send with its topic_id. People who unsubscribe leave only that topic."} />
      )}
      {list.length > 0 && (
        <ul className="list">
          {list.map((t) => {
            const isOpen = open === t.id;
            return (
              <li key={t.id} className={`list-item${isOpen ? " is-open" : ""}`}>
                <button type="button" className="list-head" aria-expanded={isOpen} onClick={() => setOpen(isOpen ? null : t.id)}>
                  <span className="tile"><Icon icon={Tag01Icon} size={18} /></span>
                  <span className="list-text">
                    <b>{t.name}</b>
                    <small>{t.description || `Created ${shortDate(t.created_at)}`}</small>
                  </span>
                  <Icon icon={ArrowDown01Icon} size={18} className={`chev${isOpen ? " is-up" : ""}`} />
                </button>
                {isOpen && (
                  <div className="list-body">
                    <div className="id-row">
                      <span className="muted small">topic_id</span>
                      <code>{t.id}</code>
                      <CopyButton text={t.id} what="topic id" />
                    </div>
                    <Unsubscribed topic={t} owner={Boolean(owner)} />
                    {owner && (
                      <div className="row-actions">
                        <button type="button" className="btn btn-ghost btn-sm btn-danger-text" onClick={() => remove(t)}>Delete topic</button>
                      </div>
                    )}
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

/** People who left this topic. An owner can put someone back if they ask. */
function Unsubscribed({ topic, owner }: { topic: Topic; owner: boolean }) {
  const { data, error, reload } = useApi(() => orgApi<{ data: Unsub[] }>(`/v1/topics/${encodeURIComponent(topic.id)}/unsubscribes`), [topic.id]);
  const [fail, setFail] = useState<string | null>(null);

  async function resubscribe(u: Unsub) {
    const ok = await confirm({
      title: `Resubscribe ${u.email}?`,
      text: `Only do this if they asked to get "${topic.name}" again.`,
      yes: "Resubscribe",
    });
    if (!ok) return;
    setFail(null);
    try {
      await orgApi(`/v1/topics/${encodeURIComponent(topic.id)}/unsubscribes/${encodeURIComponent(u.email)}`, { method: "DELETE" });
      reload();
    } catch (err) {
      setFail(msg(err));
    }
  }

  if (error) return <p className="empty">{error}</p>;
  if (!data) return <SkelText lines={2} />;
  return (
    <div className="unsubs">
      <h3>Unsubscribed ({data.data.length})</h3>
      <AuthAlert message={fail} />
      {data.data.length === 0 ? (
        <p className="empty">Nobody has left this topic.</p>
      ) : (
        <ul className="unsub-list">
          {data.data.map((u) => (
            <li key={u.id}>
              <span>{u.email}</span>
              <small className="muted">{shortDate(u.created_at)}</small>
              {owner && <button type="button" className="btn btn-ghost btn-sm" onClick={() => resubscribe(u)}>Resubscribe</button>}
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
