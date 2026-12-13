import { useState, type FormEvent } from "react";
import AuthLayout from "./AuthLayout";
import { AuthAlert, PasswordField, TextField } from "./AuthFields";
import Link from "../components/Link";
import GitHubButton from "./GitHubButton";
import CodeInput from "./CodeInput";
import { ApiError } from "../lib/api";
import { logIn, verifyMFA } from "../lib/session";
import { navigate, safeNext } from "../lib/router";
import { EMAIL_HINT, looksLikeEmail } from "../lib/email";

function message(e: unknown) {
  return e instanceof ApiError ? e.message : "Something went wrong. Try again.";
}

export default function Login({ next, initialMfaToken }: { next: string | null; initialMfaToken?: string }) {
  const target = safeNext(next);
  const forCLI = target.startsWith("/cli");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [mfaToken, setMfaToken] = useState<string | null>(initialMfaToken ?? null);
  const [code, setCode] = useState("");
  const [backup, setBackup] = useState(false); // typing a backup code instead of an app code
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!mfaToken && !looksLikeEmail(email)) return setError(EMAIL_HINT);
    setBusy(true);
    setError(null);
    try {
      if (mfaToken) {
        await verifyMFA(mfaToken, code.trim().toLowerCase());
        navigate(target, true);
        return;
      }
      const challenge = await logIn(email.trim(), password);
      if (challenge) {
        setMfaToken(challenge.mfa_token);
        setBusy(false);
        return;
      }
      navigate(target, true);
    } catch (err) {
      const mfaFailed = mfaToken && err instanceof ApiError && err.status === 401;
      setError(mfaFailed ? "That code didn't work. Check it and try again, or start over." : message(err));
      setBusy(false);
    }
  }

  function switchCode() {
    setBackup((b) => !b);
    setCode("");
    setError(null);
  }

  // A challenge that keeps failing (expired, or too many tries) can't be
  // saved: start sign-in again, which for GitHub means a fresh GitHub trip.
  function startOver() {
    setMfaToken(null);
    setCode("");
    setBackup(false);
    setError(null);
  }

  if (mfaToken) {
    const ready = backup ? code.replace(/[\s-]/g, "").length === 16 : code.trim().length === 6;
    return (
      <AuthLayout
        title="Enter your code"
        intro={backup ? "Type one of the backup codes you saved when you turned on two-step sign-in." : "Open your authenticator app and type the 6-digit code."}
      >
        <form className="auth-form" onSubmit={submit} noValidate>
          <AuthAlert message={error} />
          {backup ? (
            <TextField
              id="backup" label="Backup code" placeholder="xxxx-xxxx-xxxx-xxxx" autoComplete="off" spellCheck={false}
              maxLength={19} value={code} onChange={(e) => setCode(e.target.value)} autoFocus
            />
          ) : (
            <CodeInput id="code" label="6-digit code" value={code} onChange={setCode} groups={[3, 3]} kind="digits" autoFocus error={Boolean(error)} />
          )}
          <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !ready}>
            {busy ? "Checking..." : "Continue"}
          </button>
          <p className="auth-forgot">
            <button type="button" className="auth-linkbtn" onClick={switchCode}>{backup ? "Use your app instead" : "Use a backup code"}</button>
            {error && <> · <button type="button" className="auth-linkbtn" onClick={startOver}>Start over</button></>}
          </p>
        </form>
      </AuthLayout>
    );
  }

  // Signed out here, but the server could not be told (see logOut).
  const query = new URLSearchParams(location.search);
  const incomplete = query.get("signout") === "incomplete";
  const deleted = query.get("deleted") === "1";
  const signupHref = "/signup" + (next ? `?next=${encodeURIComponent(target)}` : "");
  return (
    <AuthLayout
      title="Welcome back"
      intro={forCLI ? <>Sign in to connect the <b>MailX CLI</b> on your computer.</> : "Sign in to MailX."}
      footer={<>New to MailX? <Link to={signupHref}>Create an account</Link></>}
    >
      <form className="auth-form" onSubmit={submit} noValidate>
        <AuthAlert message={error} />
        {incomplete && !error && (
          <AuthAlert message="You're signed out on this device, but we couldn't reach MailX to end the session. If someone else may use this device, change your password to end every session." />
        )}
        {deleted && !error && (
          <p className="ok-note" role="status">Your account will be deleted for good in 30 days. Check your email if you change your mind.</p>
        )}
        <GitHubButton next={target} onError={setError} />
        <TextField
          id="email" label="Email" type="email" placeholder="Email" autoComplete="email"
          value={email} onChange={(e) => setEmail(e.target.value)} required
        />
        <PasswordField
          id="password" label="Password" placeholder="Password" autoComplete="current-password"
          value={password} onChange={(e) => setPassword(e.target.value)} required
        />
        <p className="auth-forgot"><Link to="/forgot-password">Forgot password?</Link></p>
        <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !email || !password}>
          {busy ? "Signing in..." : "Sign in"}
        </button>
      </form>
    </AuthLayout>
  );
}
