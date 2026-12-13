import { useState, type FormEvent } from "react";
import { PageHead } from "./Shell";
import { KeyReveal, createKey } from "./parts";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { currentOrg, useApi } from "../lib/account";
import type { OrgKey } from "./types";

const date = (iso?: string | null) => (iso ? new Date(iso).toLocaleDateString("en-US", { month: "short", day: "numeric", year: "numeric" }) : "Never");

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

  async function revoke(id: string) {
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
        <h2>New key</h2>
        <form className="inline-form" onSubmit={submit} noValidate>
          <AuthAlert message={fail} />
          <div className="inline-row">
            <label className="sr-only" htmlFor="key-name">Key name</label>
            <input id="key-name" className="field" placeholder="Production server" value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
            <button className="btn btn-primary" type="submit" disabled={busy || !name.trim()}>{busy ? "Creating..." : "Create key"}</button>
          </div>
          <label className="check"><input type="checkbox" checked={full} onChange={(e) => setFull(e.target.checked)} /> Also manage domains and webhooks</label>
        </form>
        {made && <KeyReveal value={made} />}
      </section>
      <section className="card">
        {error && <p className="empty">{error}</p>}
        {data && live.length === 0 && <p className="empty">No keys yet.</p>}
        {live.length > 0 && (
          <div className="table keys" role="table">
            <div className="tr th" role="row"><span>Name</span><span>Can</span><span>Last used</span><span /></div>
            {live.map((k) => (
              <div className="tr" role="row" key={k.id}>
                <span className="truncate"><b>{k.name}</b></span>
                <span className="muted truncate">{canDo(k.scopes)}</span>
                <span className="muted">{date(k.last_used_at)}</span>
                <span><button type="button" className="text-link danger" onClick={() => revoke(k.id)}>Revoke</button></span>
              </div>
            ))}
          </div>
        )}
      </section>
    </>
  );
}
