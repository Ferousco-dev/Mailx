import { useEffect, useState, type FormEvent } from "react";
import { CommandLineIcon, Tick02Icon, Cancel01Icon } from "@hugeicons/core-free-icons";
import AuthLayout from "./AuthLayout";
import { AuthAlert, TextField } from "./AuthFields";
import CodeInput from "./CodeInput";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { authed } from "../lib/session";
import { navigate } from "../lib/router";
import { createOrg } from "../lib/account";

type Pending = { user_code: string; client_name: string; expires_at: string };
type Org = { id: string; name: string };
type State =
  | { kind: "enter" }
  | { kind: "loading" }
  | { kind: "gone" }
  | { kind: "error"; message: string }
  | { kind: "ready"; login: Pending; orgs: Org[] }
  | { kind: "approved"; org: string }
  | { kind: "denied" };

const mark = (
  <span className="auth-mark" aria-hidden="true">
    <Icon icon={CommandLineIcon} size={26} strokeWidth={2} />
  </span>
);

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : "Something went wrong. Try again.";
}

export default function CliApprove({ code }: { code: string | null }) {
  const [state, setState] = useState<State>(code ? { kind: "loading" } : { kind: "enter" });
  const [typed, setTyped] = useState("");
  const [orgID, setOrgID] = useState("");
  const [newOrg, setNewOrg] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!code) {
      setState({ kind: "enter" });
      return;
    }
    let live = true;
    setState({ kind: "loading" });
    Promise.all([
      authed<Pending>(`/v1/cli/login/${encodeURIComponent(code)}`),
      authed<{ data: Org[] }>("/v1/orgs"),
    ])
      .then(([login, orgs]) => {
        if (!live) return;
        setState({ kind: "ready", login, orgs: orgs.data });
        setOrgID(orgs.data.length === 1 ? orgs.data[0].id : "");
      })
      .catch((e) => {
        if (!live) return;
        if (e instanceof ApiError && e.status === 404) setState({ kind: "gone" });
        else if (e instanceof ApiError && e.status === 401) navigate(`/login?next=${encodeURIComponent(`/cli?code=${code}`)}`, true);
        else setState({ kind: "error", message: errText(e) }); // server or network trouble: the code may still be good
      });
    return () => {
      live = false;
    };
  }, [code, attempt]);

  if (state.kind === "enter") {
    return (
      <AuthLayout mark={mark} title="Connect the CLI" intro="Type the code shown in your terminal.">
        <form
          className="auth-form"
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            if (typed.length === 8) navigate(`/cli?code=${typed.slice(0, 4)}-${typed.slice(4)}`);
          }}
        >
          <CodeInput
            id="code" label="Code from your terminal" value={typed} onChange={setTyped} groups={[4, 4]} kind="letters" autoFocus
            onComplete={(v) => navigate(`/cli?code=${v.slice(0, 4)}-${v.slice(4)}`)}
          />
          <button className="btn btn-primary auth-submit" type="submit" disabled={typed.length < 8}>Continue</button>
        </form>
      </AuthLayout>
    );
  }

  if (state.kind === "loading") {
    return <AuthLayout mark={mark} title="Connect the CLI" intro="Checking your code..."><span /></AuthLayout>;
  }

  if (state.kind === "gone") {
    return (
      <AuthLayout mark={mark} title="This code has expired" intro={<>Codes expire after 10 minutes and work only once. Run <b>mailx login</b> to get a new one.</>}>
        <div className="auth-form"><AuthAlert message={error} /></div>
      </AuthLayout>
    );
  }

  if (state.kind === "error") {
    return (
      <AuthLayout mark={mark} title="Connect the CLI" intro="We couldn't check your code just now.">
        <div className="auth-form">
          <AuthAlert message={state.message} />
          <button className="btn btn-primary auth-submit" type="button" onClick={() => setAttempt((n) => n + 1)}>Try again</button>
        </div>
      </AuthLayout>
    );
  }

  if (state.kind === "approved") {
    return (
      <AuthLayout
        mark={<span className="cli-done-icon" aria-hidden="true"><Icon icon={Tick02Icon} size={26} strokeWidth={2.2} /></span>}
        title="You're signed in"
        intro={<>Your terminal is signed in to <b>{state.org}</b>. You can close this tab.</>}
      >
        <span />
      </AuthLayout>
    );
  }

  if (state.kind === "denied") {
    return (
      <AuthLayout
        mark={<span className="cli-done-icon is-denied" aria-hidden="true"><Icon icon={Cancel01Icon} size={26} strokeWidth={2.2} /></span>}
        title="Sign-in denied"
        intro="That computer didn't get access. You can close this tab."
      >
        <span />
      </AuthLayout>
    );
  }

  const { login, orgs } = state;

  async function approve(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      let id = orgID;
      let name = orgs.find((o) => o.id === id)?.name ?? "";
      if (orgs.length === 0) {
        // Keep the new workspace in this page, so a retry approves it
        // instead of making a second one. createOrg also refreshes the app.
        const created = await createOrg(newOrg.trim());
        id = created.id;
        name = created.name;
        setOrgID(id);
        setState({ kind: "ready", login, orgs: [created] });
      }
      await authed(`/v1/cli/login/${encodeURIComponent(login.user_code)}/approve`, { method: "POST", body: { tenant_id: id } });
      setState({ kind: "approved", org: name });
    } catch (err) {
      if (err instanceof ApiError && err.status === 404 && err.code === "login_not_found") setState({ kind: "gone" });
      else setError(errText(err));
      setBusy(false);
    }
  }

  async function deny() {
    setBusy(true);
    setError(null);
    try {
      await authed(`/v1/cli/login/${encodeURIComponent(login.user_code)}/deny`, { method: "POST" });
      setState({ kind: "denied" });
    } catch (err) {
      setError(errText(err));
      setBusy(false);
    }
  }

  const ready = orgs.length === 0 ? newOrg.trim().length > 0 : orgID !== "";
  return (
    <AuthLayout mark={mark} title="Connect the CLI" intro="Approve only if this code matches the one in your terminal.">
      <div className="code code-show" aria-label={`Code ${login.user_code.split("").join(" ")}`} role="img">
        {login.user_code.split("-").map((part, g) => (
          <div className="code-group" key={g}>
            {g > 0 && <span className="code-sep" aria-hidden="true" />}
            {part.split("").map((ch, i) => (
              <span className="code-box is-filled" key={i}>{ch}</span>
            ))}
          </div>
        ))}
      </div>
      <p className="cli-device">Requested by <b>{login.client_name}</b></p>
      <form className="auth-form" onSubmit={approve} noValidate>
        <AuthAlert message={error} />
        {orgs.length === 0 ? (
          <TextField
            id="org" label="Workspace name" placeholder="Name your workspace" autoComplete="organization"
            value={newOrg} onChange={(e) => setNewOrg(e.target.value)} hint="You need a workspace to send email." maxLength={200}
          />
        ) : (
          <fieldset className="cli-orgs">
            <legend className="sr-only">Workspace</legend>
            {orgs.map((o) => (
              <label key={o.id} className="cli-org">
                <input type="radio" name="org" value={o.id} checked={orgID === o.id} onChange={() => setOrgID(o.id)} />
                {o.name}
              </label>
            ))}
          </fieldset>
        )}
        <div className="cli-actions">
          <button className="btn btn-ghost" type="button" onClick={deny} disabled={busy}>Deny</button>
          <button className="btn btn-primary" type="submit" disabled={busy || !ready}>{busy ? "Approving..." : "Approve"}</button>
        </div>
      </form>
    </AuthLayout>
  );
}
