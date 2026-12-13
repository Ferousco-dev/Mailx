import { useState, type FormEvent } from "react";
import AuthLayout from "./AuthLayout";
import { AuthAlert, PasswordField, TextField } from "./AuthFields";
import Link from "../components/Link";
import GitHubButton from "./GitHubButton";
import CodeInput from "./CodeInput";
import { ApiError } from "../lib/api";
import { logIn, verifyMFA } from "../lib/session";
import { navigate, safeNext } from "../lib/router";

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
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      if (mfaToken) {
        await verifyMFA(mfaToken, code.trim());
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
      setError(message(err));
      setBusy(false);
    }
  }

  if (mfaToken) {
    return (
      <AuthLayout title="Enter your code" intro="Open your authenticator app and type the 6-digit code.">
        <form className="auth-form" onSubmit={submit} noValidate>
          <AuthAlert message={error} />
          <CodeInput id="code" label="6-digit code" value={code} onChange={setCode} groups={[3, 3]} kind="digits" autoFocus error={Boolean(error)} />
          <button className="btn btn-primary auth-submit" type="submit" disabled={busy || code.trim().length < 6}>
            {busy ? "Checking..." : "Continue"}
          </button>
        </form>
      </AuthLayout>
    );
  }

  const signupHref = "/signup" + (next ? `?next=${encodeURIComponent(target)}` : "");
  return (
    <AuthLayout
      title="Welcome back"
      intro={forCLI ? <>Sign in to connect the <b>MailX CLI</b> on your computer.</> : "Sign in to MailX."}
      footer={<>New to MailX? <Link to={signupHref}>Create an account</Link></>}
    >
      <form className="auth-form" onSubmit={submit} noValidate>
        <AuthAlert message={error} />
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
