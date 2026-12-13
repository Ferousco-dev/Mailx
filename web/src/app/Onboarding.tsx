import { useEffect, useRef, useState, type FormEvent } from "react";
import AuthLayout from "../auth/AuthLayout";
import { AuthAlert, TextField } from "../auth/AuthFields";
import { ApiError } from "../lib/api";
import { createOrg, currentOrg, orgApi, useMe } from "../lib/account";
import { authed } from "../lib/session";
import type { OrgKey } from "./types";
import { navigate } from "../lib/router";
import { DomainSetup, KeyReveal, TestSend, createKey } from "./parts";
import type { Domain } from "./types";

type Step = "workspace" | "domain" | "key";

/** Three short steps: name the workspace, connect a domain, try a key. */
export default function Onboarding() {
  const { me } = useMe();
  const [step, setStep] = useState<Step | null>(null);
  const [domain, setDomain] = useState<Domain | null>(null);

  useEffect(() => {
    if (!me || step) return;
    if (!currentOrg()) return setStep("workspace");
    orgApi<{ data: Domain[] }>("/v1/domains")
      .then((r) => {
        const verified = r.data.find((d) => d.ownership_state === "verified");
        setDomain(verified ?? r.data[0] ?? null);
        setStep("domain");
      })
      .catch(() => setStep("domain"));
  }, [me, step]);

  if (!me || !step) return null;
  const n = { workspace: 1, domain: 2, key: 3 }[step];
  const skip = <button type="button" className="auth-linkbtn" onClick={() => navigate("/", true)}>Skip to dashboard</button>;
  const cli = <p className="onb-cli">Prefer the terminal? Run <code>mailx login</code> instead.</p>;

  if (step === "workspace") {
    return (
      <AuthLayout mark={<Steps n={n} />} title="Name your workspace" intro="Usually your company or project.">
        <WorkspaceForm onDone={() => { navigate("/setup", true); setStep("domain"); }} />
        {cli}
      </AuthLayout>
    );
  }
  if (step === "domain") {
    return (
      <AuthLayout mark={<Steps n={n} />} title="Connect your domain" intro="The one your emails will come from." footer={skip}>
        <DomainSetup initial={domain} onVerified={setDomain} onDone={() => setStep("key")} doneLabel="Continue" />
        {cli}
      </AuthLayout>
    );
  }
  return (
    <AuthLayout mark={<Steps n={n} />} title="Send your first email" intro={<>Your test key can send from <b>{domain?.name}</b>.</>} footer={<button type="button" className="auth-linkbtn" onClick={() => navigate("/", true)}>Go to dashboard</button>}>
      <KeyStep domain={domain?.name ?? ""} to={me.email} />
    </AuthLayout>
  );
}

function Steps({ n }: { n: number }) {
  return (
    <ol className="steps" aria-label={`Step ${n} of 3`}>
      {[1, 2, 3].map((i) => <li key={i} className={i <= n ? "is-on" : ""} />)}
    </ol>
  );
}

function WorkspaceForm({ onDone }: { onDone: () => void }) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await createOrg(name.trim());
      onDone();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Something went wrong. Try again.");
      setBusy(false);
    }
  }
  return (
    <form className="auth-form" onSubmit={submit} noValidate>
      <AuthAlert message={error} />
      <TextField id="org" label="Workspace name" placeholder="Acme" autoFocus value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />
      <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !name.trim()}>{busy ? "Creating..." : "Continue"}</button>
    </form>
  );
}

/** Makes the test key as soon as the step opens, then offers a test send. */
function KeyStep({ domain, to }: { domain: string; to: string }) {
  const [key, setKey] = useState<string | null>(null);
  const [existing, setExisting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const started = useRef(false);

  async function make() {
    setBusy(true);
    setError(null);
    try {
      setKey(await createKey("Test key", ["emails:send", "emails:read"]));
      setExisting(false);
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Something went wrong. Try again.");
    } finally {
      setBusy(false);
    }
  }

  useEffect(() => {
    if (started.current) return;
    started.current = true; // once, even under StrictMode
    const org = currentOrg();
    if (!org) return;
    // Coming back to this step should not pile up keys.
    authed<{ data: OrgKey[] }>(`/v1/orgs/${org.id}/api-keys`)
      .then((r) => (r.data.some((k) => k.name === "Test key" && !k.revoked_at) ? setExisting(true) : make()))
      .catch(() => make());
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  return (
    <div className="auth-form">
      <AuthAlert message={error} />
      {key && <KeyReveal value={key} />}
      {!key && existing && (
        <button className="btn btn-ghost auth-submit" type="button" onClick={make} disabled={busy}>{busy ? "Creating..." : "You have a test key. Make a new one"}</button>
      )}
      {!key && !existing && busy && <p className="muted small">Creating your key...</p>}
      {!key && !existing && !busy && error && <button className="btn btn-ghost auth-submit" type="button" onClick={make}>Try again</button>}
      <div className="onb-test">
        <p className="onb-label">Send a test email</p>
        <TestSend domain={domain} to={to} />
      </div>
    </div>
  );
}
