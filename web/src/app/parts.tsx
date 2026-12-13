import { useEffect, useRef, useState, type FormEvent } from "react";
import { CheckmarkCircle02Icon, Copy01Icon, Globe02Icon, Loading03Icon, Mail01Icon, SentIcon, Clock01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { AuthAlert } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { currentOrg, orgApi } from "../lib/account";
import type { DNSRecord, DkimStatus, Domain, Spf } from "./types";
import { EMAIL_HINT, looksLikeEmail } from "../lib/email";

const msg = (e: unknown) => (e instanceof ApiError ? e.message : "Something went wrong. Try again.");

export function CopyButton({ text, label = "Copy", what }: { text: string; label?: string; what?: string }) {
  const [done, setDone] = useState(false);
  return (
    <button
      type="button"
      className={what ? "copy-btn is-icon" : "copy-btn"}
      aria-label={what ? (done ? `${what} copied` : `Copy ${what}`) : undefined}
      title={what ? `Copy ${what}` : undefined}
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
      <Icon icon={done ? CheckmarkCircle02Icon : Copy01Icon} size={15} />
      {!what && (done ? "Copied" : label)}
    </button>
  );
}

// spf: "ok" (published and covers MailX), "add" (no SPF yet; the record to
// add is in records), "replace" (an SPF record exists; records holds its
// merged version, which must replace it, never sit next to it), "fix" (a record exists that MailX can't merge into automatically),
// "owner" (only an owner can run the check), "unknown" (DNS failed, or the
// server can't say yet; nothing for the person to do).
type SpfState = "ok" | "add" | "replace" | "fix" | "owner" | "unknown";
type DnsState = { records: DNSRecord[]; signing: boolean; spf: SpfState };

/**
 * The records the domain needs right now. Ownership comes first; once it
 * passes, MailX makes the DKIM key and the SPF record to add.
 */
async function recordsFor(d: Domain): Promise<DnsState> {
  if (d.ownership_state !== "verified") return { records: d.records, signing: false, spf: "unknown" };
  const out: DNSRecord[] = [];
  let dkim = await orgApi<DkimStatus>(`/v1/domains/${d.id}/dkim`).catch(() => null);
  if (dkim && !dkim.active && !dkim.pending) {
    // Another tab or check may have made the key first (409): read it back.
    dkim = await orgApi<DkimStatus>(`/v1/domains/${d.id}/dkim`, { method: "POST" })
      .catch(() => orgApi<DkimStatus>(`/v1/domains/${d.id}/dkim`))
      .catch(() => dkim);
  }
  const signing = Boolean(dkim?.signing && !dkim.pending);
  const key = dkim?.pending ?? dkim?.active;
  if (key && !signing) out.push(key.dns); // once DKIM signs, its record is done
  // The check reads the domain's live SPF record, so a domain that already
  // has one is told to update it, never to publish a second (that breaks
  // SPF). The plain GET makes no DNS lookup, so it is never shown as a
  // record to add. The check needs domains:write (owners).
  let forbidden = false;
  const spf = await orgApi<Spf>(`/v1/domains/${d.id}/spf/verify`, { method: "POST" }).catch((err) => {
    forbidden = err instanceof ApiError && err.status === 403;
    return null;
  });
  const e = spf?.expected;
  let spfState: SpfState = forbidden ? "owner" : "unknown";
  if (spf?.status === "verified" || e?.action === "none") spfState = "ok";
  else if (e && (e.action === "create" || e.action === "update_existing") && e.type && e.name && e.value) {
    out.push({ type: e.type, name: e.name, value: e.value });
    spfState = e.action === "update_existing" ? "replace" : "add";
  } else if (spf && ["mismatch", "conflict", "invalid"].includes(spf.status)) spfState = "fix"; // their record needs a hand edit
  return { records: out, signing, spf: spfState };
}

/**
 * Add a domain and get it ready to send. MailX makes every record (ownership,
 * DKIM key, SPF) and keeps checking DNS on its own, so the person only pastes
 * records at their DNS host.
 */
const AUTO_CHECK_MS = 10 * 60 * 1000;

export function DomainSetup({ initial, onVerified, onDone, doneLabel }: { initial?: Domain | null; onVerified?: (d: Domain) => void; onDone?: () => void; doneLabel?: string }) {
  const [name, setName] = useState("");
  const [domain, setDomain] = useState<Domain | null>(initial ?? null);
  const [dns, setDns] = useState<DnsState>({ records: initial?.records ?? [], signing: false, spf: "unknown" });
  const [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const told = useRef(false);
  // Auto-checking stops after AUTO_CHECK_MS; "Check now" starts it again.
  const [round, setRound] = useState(0);
  const [paused, setPaused] = useState(false);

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

  // Check DNS every 15 seconds while the page is open, until DKIM signs and
  // SPF passes, for at most 10 minutes; then stop and say so. SPF never
  // blocks sending; it only helps the inbox.
  const ready = dns.signing && (dns.spf === "ok" || dns.spf === "unknown");
  const pending = Boolean(domain) && (!owned || !ready);
  useEffect(() => {
    if (!pending) return;
    setPaused(false);
    const until = Date.now() + AUTO_CHECK_MS;
    const id = window.setInterval(() => {
      if (Date.now() >= until) {
        window.clearInterval(id);
        setPaused(true);
        return;
      }
      check();
    }, 15000);
    return () => window.clearInterval(id);
  }, [domain?.id, owned, pending, round]); // eslint-disable-line react-hooks/exhaustive-deps

  function checkNow() {
    setRound((n) => n + 1); // restarts the 10 minutes
    check();
  }

  async function add(e: FormEvent) {
    e.preventDefault();
    if (!/^[a-z0-9-]+(\.[a-z0-9-]+)+$/i.test(name.trim())) {
      setError("Enter a domain like yourcompany.com.");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      const d = await orgApi<Domain>("/v1/domains", { method: "POST", body: { name: name.trim().toLowerCase() } });
      setDomain(d);
      setDns({ records: d.records, signing: false, spf: "unknown" });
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
        <div className="combo">
          <Icon icon={Globe02Icon} size={18} className="combo-lead" />
          <input id="domain" className="combo-input" placeholder="yourcompany.com" autoComplete="off" autoCapitalize="none" spellCheck={false} value={name} onChange={(e) => setName(e.target.value)} autoFocus />
          <button className="btn btn-primary" type="submit" disabled={busy}>{busy ? "Adding..." : "Add domain"}</button>
        </div>
      </form>
    );
  }

  const status = !owned
    ? paused
      ? <span>We stopped checking <b>{domain.name}</b> after 10 minutes. Once the record is in, press Check now.</span>
      : <span>Waiting for DNS on <b>{domain.name}</b>. We check every 15 seconds for 10 minutes.</span>
    : ready
      ? <span><b>{domain.name}</b> is ready to send.</span>
      : dns.records.length > 0
        ? <span><b>{domain.name}</b> is verified. {dns.spf === "replace" ? "Set" : "Add"} {dns.records.length === 1 ? "this record" : "these records"} so your email lands in the inbox.</span>
        : <span><b>{domain.name}</b> is {dns.signing ? "signing email" : "verified"}.</span>;
  return (
    <div className="dns">
      <AuthAlert message={error} />
      <div className={`dns-status${owned ? " is-ok" : ""}`} role="status">
        <Icon icon={owned ? CheckmarkCircle02Icon : paused ? Clock01Icon : Loading03Icon} size={18} className={owned || paused ? "" : "spin"} />
        {status}
      </div>
      {!owned && <p className="dns-help">Add this record at your DNS host. Changes can take a few minutes to show up.</p>}
      {owned && dns.spf === "replace" && <p className="dns-help">Your domain already has an SPF record (it starts with <code>v=spf1</code>). Replace it with the SPF value below. Don't add a second one: two SPF records break it.</p>}
      {owned && dns.spf === "fix" && <p className="dns-help">Your domain's SPF record needs a manual fix before it can include MailX. Check it at your DNS host.</p>}
      {owned && dns.spf === "owner" && <p className="dns-help">A workspace owner can check this domain's SPF record here.</p>}
      {dns.records.length > 0 && (
        <ul className="records" aria-label="DNS records">
          {dns.records.map((r) => (
            <li className="record" key={r.type + r.name + r.value}>
              <div className="record-head">
                <span className="record-type">{r.type}</span>
                <span className="record-purpose">{purpose(r)}</span>
              </div>
              <RecordField label="Name" value={r.name} />
              <RecordField label="Value" value={r.value} />
            </li>
          ))}
        </ul>
      )}
      <div className="dns-actions">
        {pending && <button className="btn btn-ghost" type="button" onClick={checkNow} disabled={checking}>{checking ? "Checking..." : "Check now"}</button>}
        {pending && dns.records.length > 1 && <CopyButton text={dns.records.map((r) => `${r.type}\t${r.name}\t${r.value}`).join("\n")} label="Copy all" />}
        {owned && onDone && <button className="btn btn-primary dns-next" type="button" onClick={onDone}>{doneLabel ?? "Continue"}</button>}
      </div>
    </div>
  );
}

/** What a record is for, in plain words. */
function purpose(r: DNSRecord) {
  if (r.name.startsWith("_mailx-verification")) return "Proves you own the domain";
  if (r.name.includes("._domainkey")) return "Signs your email (DKIM)";
  if (r.value.startsWith("v=spf1")) return "Lets MailX send for you (SPF)";
  return "";
}

/** One part of a record: never wrapped mid-word; long values scroll. */
function RecordField({ label, value }: { label: string; value: string }) {
  return (
    <div className="record-field">
      <span className="record-label">{label}</span>
      <code className="record-value" tabIndex={0}>{value}</code>
      <CopyButton text={value} what={label.toLowerCase()} />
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
    if (!looksLikeEmail(to)) {
      setError(EMAIL_HINT);
      return;
    }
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
      <div className="combo">
        <Icon icon={Mail01Icon} size={18} className="combo-lead" />
        <input id="test-to" className="combo-input" type="email" placeholder="you@example.com" value={to} onChange={(e) => setTo(e.target.value)} />
        <button className="btn btn-primary" type="submit" disabled={busy}>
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
