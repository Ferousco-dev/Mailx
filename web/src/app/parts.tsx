import { useEffect, useRef, useState, type FormEvent } from "react";
import { CheckmarkCircle02Icon, Copy01Icon, Loading03Icon, SentIcon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { currentOrg, orgApi } from "../lib/account";
import type { DNSRecord, DkimStatus, Domain, Spf } from "./types";

const msg = (e: unknown) => (e instanceof ApiError ? e.message : "Something went wrong. Try again.");

export function CopyButton({ text, label = "Copy" }: { text: string; label?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className="copy-btn"
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setDone(true);
          window.setTimeout(() => setDone(false), 1500);
        } catch {
          /* clipboard blocked: the value is still selectable */
        }
      }}
    >
      <Icon icon={done ? CheckmarkCircle02Icon : Copy01Icon} size={15} /> {done ? "Copied" : label}
    </button>
  );
}

type DnsState = { records: DNSRecord[]; signing: boolean };

/**
 * The records the domain needs right now. Ownership comes first; once it
 * passes, MailX makes the DKIM key and the SPF record to add.
 */
async function recordsFor(d: Domain): Promise<DnsState> {
  if (d.ownership_state !== "verified") return { records: d.records, signing: false };
  const out: DNSRecord[] = [];
  let dkim = await orgApi<DkimStatus>(`/v1/domains/${d.id}/dkim`).catch(() => null);
  if (dkim && !dkim.active && !dkim.pending) {
    // Another tab or check may have made the key first (409): read it back.
    dkim = await orgApi<DkimStatus>(`/v1/domains/${d.id}/dkim`, { method: "POST" })
      .catch(() => orgApi<DkimStatus>(`/v1/domains/${d.id}/dkim`))
      .catch(() => dkim);
  }
  const key = dkim?.pending ?? dkim?.active;
  if (key) out.push(key.dns);
  const spf = await orgApi<Spf>(`/v1/domains/${d.id}/spf`).catch(() => null);
  const e = spf?.expected;
  if (e && e.action !== "none" && e.type && e.name && e.value) out.push({ type: e.type, name: e.name, value: e.value });
  return { records: out, signing: Boolean(dkim?.signing && !dkim.pending) };
}

/**
 * Add a domain and get it ready to send. MailX makes every record (ownership,
 * DKIM key, SPF) and keeps checking DNS on its own, so the person only pastes
 * records at their DNS host.
 */
export function DomainSetup({ initial, onVerified, onDone, doneLabel }: { initial?: Domain | null; onVerified?: (d: Domain) => void; onDone?: () => void; doneLabel?: string }) {
  const [name, setName] = useState("");
  const [domain, setDomain] = useState<Domain | null>(initial ?? null);
  const [dns, setDns] = useState<DnsState>({ records: initial?.records ?? [], signing: false });
  const [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const told = useRef(false);

  const owned = domain?.ownership_state === "verified";
  useEffect(() => {
    if (!domain) return;
    let live = true; // a slower, older answer must not overwrite a newer one
    recordsFor(domain).then((r) => live && setDns(r)).catch(() => undefined);
    return () => {
      live = false;
    };
  }, [domain?.id, owned]); // eslint-disable-line react-hooks/exhaustive-deps

  async function check() {
    if (!domain) return;
    setChecking(true);
    setError(null);
    try {
      if (!owned) {
        const d = await orgApi<Domain>(`/v1/domains/${domain.id}/verify`, { method: "POST" });
        setDomain(d);
        if (d.ownership_state === "verified" && !told.current) {
          told.current = true;
          onVerified?.(d);
        }
      } else {
        await orgApi(`/v1/domains/${domain.id}/dkim/verify`, { method: "POST" }).catch(() => undefined);
        setDns(await recordsFor(domain));
      }
    } catch (e) {
      if (!(e instanceof ApiError && e.status === 429)) setError(msg(e));
    } finally {
      setChecking(false);
    }
  }

  // Keep checking DNS while the page is open, until everything passes.
  const pending = Boolean(domain) && (!owned || !dns.signing);
  useEffect(() => {
    if (!pending) return;
    const id = window.setInterval(check, 15000);
    return () => window.clearInterval(id);
  }, [domain?.id, owned, pending]); // eslint-disable-line react-hooks/exhaustive-deps

  async function add(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      const d = await orgApi<Domain>("/v1/domains", { method: "POST", body: { name: name.trim().toLowerCase() } });
      setDomain(d);
      setDns({ records: d.records, signing: false });
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(false);
    }
  }

  if (!domain) {
    return (
      <form className="inline-form" onSubmit={add} noValidate>
        <AuthAlert message={error} />
        <label className="sr-only" htmlFor="domain">Domain</label>
        <div className="inline-row">
          <input id="domain" className="field" placeholder="yourcompany.com" autoComplete="off" autoCapitalize="none" spellCheck={false} value={name} onChange={(e) => setName(e.target.value)} autoFocus />
          <button className="btn btn-primary" type="submit" disabled={busy || !name.includes(".")}>{busy ? "Adding..." : "Add domain"}</button>
        </div>
      </form>
    );
  }

  const status = !owned
    ? <span>Waiting for DNS on <b>{domain.name}</b>. We check every few seconds.</span>
    : dns.signing
      ? <span><b>{domain.name}</b> is ready to send.</span>
      : <span><b>{domain.name}</b> is verified. Add {dns.records.length === 1 ? "this record" : "these records"} so your email lands in the inbox.</span>;
  return (
    <div className="dns">
      <AuthAlert message={error} />
      <div className={`dns-status${owned ? " is-ok" : ""}`} role="status">
        <Icon icon={owned ? CheckmarkCircle02Icon : Loading03Icon} size={18} className={owned ? "" : "spin"} />
        {status}
      </div>
      {!owned && <p className="dns-help">Add this record at your DNS host. Changes can take a few minutes to show up.</p>}
      {dns.records.length > 0 && !dns.signing && (
        <div className="dns-table" role="table" aria-label="DNS records">
          <div className="dns-row dns-headrow" role="row">
            <span role="columnheader">Type</span><span role="columnheader">Name</span><span role="columnheader">Value</span><span />
          </div>
          {dns.records.map((r) => (
            <div className="dns-row" role="row" key={r.type + r.name + r.value}>
              <span role="cell" className="dns-type">{r.type}</span>
              <code role="cell" className="dns-name">{r.name}</code>
              <code role="cell" className="dns-value">{r.value}</code>
              <span role="cell"><CopyButton text={r.value} /></span>
            </div>
          ))}
        </div>
      )}
      <div className="dns-actions">
        {pending && <button className="btn btn-ghost" type="button" onClick={check} disabled={checking}>{checking ? "Checking..." : "Check now"}</button>}
        {pending && dns.records.length > 1 && <CopyButton text={dns.records.map((r) => `${r.type}\t${r.name}\t${r.value}`).join("\n")} label="Copy all" />}
        {owned && onDone && <button className="btn btn-primary dns-next" type="button" onClick={onDone}>{doneLabel ?? "Continue"}</button>}
      </div>
    </div>
  );
}

/** A key is shown once; this makes that obvious and easy to copy. */
export function KeyReveal({ value }: { value: string }) {
  return (
    <div className="key-reveal">
      <code>{value}</code>
      <CopyButton text={value} />
      <p>Copy it now. You won't see it again.</p>
    </div>
  );
}

/** Sends one real email from the verified domain. */
export function TestSend({ domain, to: initialTo }: { domain: string; to: string }) {
  const [to, setTo] = useState(initialTo);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    setSent(null);
    try {
      await orgApi("/v1/emails", {
        method: "POST",
        body: {
          from: `MailX test <hello@${domain}>`,
          to: [to.trim()],
          subject: "Your first email from MailX",
          text: `It works. This email came from ${domain} through MailX.\n\nYou can send the same thing with your API key or the mailx CLI.`,
        },
      });
      setSent(to.trim());
    } catch (err) {
      setError(msg(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form className="inline-form" onSubmit={send} noValidate>
      <AuthAlert message={error} />
      <label className="sr-only" htmlFor="test-to">Send a test to</label>
      <div className="inline-row">
        <input id="test-to" className="field" type="email" placeholder="you@example.com" value={to} onChange={(e) => setTo(e.target.value)} />
        <button className="btn btn-primary" type="submit" disabled={busy || !to.includes("@")}>
          <Icon icon={SentIcon} size={16} /> {busy ? "Sending..." : "Send test"}
        </button>
      </div>
      {sent && <p className="ok-note" role="status">Sent to {sent}. It should arrive in a minute.</p>}
    </form>
  );
}

/** Creates an API key for the current workspace (owners only). */
export async function createKey(name: string, scopes: string[]): Promise<string> {
  const org = currentOrg();
  if (!org) throw new ApiError(0, "no_org", "Create a workspace first.");
  const res = await authed<{ key: string }>(`/v1/orgs/${org.id}/api-keys`, { method: "POST", body: { name, scopes } });
  return res.key;
}

export function curlFor(key: string, domain: string, to: string) {
  return `curl ${location.origin.replace(":5173", ":8080")}/v1/emails \\
  -H "Authorization: Bearer ${key}" \\
  -H "Content-Type: application/json" \\
  -d '{"from":"hello@${domain}","to":["${to}"],"subject":"Hello","text":"Sent with MailX"}'`;
}
