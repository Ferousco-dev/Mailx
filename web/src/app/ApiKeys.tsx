import { useState, type FormEvent } from "react";
import { Key01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { PageHead } from "./Shell";
import { SkelList } from "./Skeleton";
import EmptyState from "./EmptyState";
import { confirm } from "./Confirm";
import { KeyReveal, createKey } from "./parts";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { currentOrg, useApi } from "../lib/account";
import { shortDate, type OrgKey } from "./types";

const date = (iso?: string | null) => (iso ? shortDate(iso) : "never");

/** What a key may do, in words. Anything unusual shows its scopes as they are. */
function canDo(scopes: string[]) {
  const set = [...scopes].sort().join(" ");
  if (set === "emails:send") return "Send only";
  if (scopes.includes("emails:send") && scopes.includes("domains:write")) return "Send and manage";
  return scopes.join(", ") || "Nothing";
}

export default function ApiKeys() {
  const org = currentOrg()?.id ?? "";
  const { data, error, reload } = useApi(() => authed<{ data: OrgKey[] }>(`/v1/orgs/${org}/api-keys`), [org]);
  const [name, setName] = useState("");
  const [full, setFull] = useState(false);
  const [busy, setBusy] = useState(false);
  const [fail, setFail] = useState<string | null>(null);
  const [made, setMade] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!name.trim()) {
      setFail("Give the key a name, like the server that will use it.");
      return;
    }
    setBusy(true);
    setFail(null);
    try {
      setMade(await createKey(name.trim(), full ? ["emails:send", "emails:read", "domains:read", "domains:write", "webhooks:read", "webhooks:write"] : ["emails:send"]));
      setName("");
      reload();
    } catch (err) {
      setFail(err instanceof ApiError ? err.message : "Something went wrong. Try again.");
    } finally {
      setBusy(false);
    }
  }

  async function revoke(id: string, keyName: string) {
    const ok = await confirm({
      title: `Revoke "${keyName}"?`,
      text: "Anything still using this key stops sending at once. This can't be undone.",
      yes: "Revoke key",
      danger: true,
    });
    if (!ok) return;
    try {
      await authed(`/v1/orgs/${org}/api-keys/${id}`, { method: "DELETE" });
      reload();
    } catch (err) {
      setFail(err instanceof ApiError ? err.message : "Could not revoke that key.");
    }
  }

  const live = data?.data.filter((k) => !k.revoked_at) ?? [];
  return (
    <>
      <PageHead title="API keys" intro="Keys let your code send email. Each one is shown once." />
      <section className="card">
        <h2>Create a key</h2>
        <form className="inline-form" onSubmit={submit} noValidate>
          <AuthAlert message={fail} />
          <label className="sr-only" htmlFor="key-name">Key name</label>
          <div className="combo">
            <Icon icon={Key01Icon} size={18} className="combo-lead" />
            <input id="key-name" className="combo-input" placeholder="Name it, like Production server" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
            <button className="btn btn-primary" type="submit" disabled={busy}>{busy ? "Creating..." : "Create key"}</button>
          </div>
          <label className="toggle">
            <input type="checkbox" role="switch" checked={full} onChange={(e) => setFull(e.target.checked)} />
            <span className="toggle-text">
              <b>Full access</b>
              <small>Also manage domains and webhooks. Leave off for a key that only sends.</small>
            </span>
          </label>
        </form>
        {made && <KeyReveal value={made} />}
      </section>

      {error && <p className="empty">{error}</p>}
      {!data && !error && <SkelList rows={2} />}
      {data && live.length === 0 && <EmptyState art="keys" title="No keys yet" text="The one you create shows up here." />}
      {live.length > 0 && (
        <ul className="list">
          {live.map((k) => (
            <li className="list-item" key={k.id}>
              <div className="list-head is-static">
                <span className="tile"><Icon icon={Key01Icon} size={18} /></span>
                <span className="list-text">
                  <b>{k.name}</b>
                  <small>Created {date(k.created_at)}, last used {date(k.last_used_at)}</small>
                </span>
                <span className="status">{canDo(k.scopes)}</span>
                <button type="button" className="btn btn-ghost btn-sm btn-danger-text" onClick={() => revoke(k.id, k.name)} aria-label={`Revoke ${k.name}`}>Revoke</button>
              </div>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
