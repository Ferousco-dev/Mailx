import { useState, type FormEvent } from "react";
import { CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import AuthLayout from "./AuthLayout";
import { AuthAlert, PasswordField } from "./AuthFields";
import Link from "../components/Link";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { resetPassword } from "../lib/session";
import { PASSWORD_HINT, passwordProblem } from "../lib/password";

export default function ResetPassword({ token }: { token: string | null }) {
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const problem = passwordProblem(password);
  const showProblem = password.length >= 8 && problem;
  const mismatch = confirm.length > 0 && confirm !== password;

  if (!token) {
    return (
      <AuthLayout title="This link is incomplete" intro="Open the link from your email again, or ask for a new one." footer={<Link to="/login">Back to sign in</Link>}>
        <div className="auth-form"><Link className="btn btn-primary auth-submit" to="/forgot-password">Get a new link</Link></div>
      </AuthLayout>
    );
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (problem || mismatch || !password) return;
    setBusy(true);
    setError(null);
    try {
      await resetPassword(token as string, password);
      setDone(true);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Something went wrong. Try again.");
      setBusy(false);
    }
  }

  if (done) {
    return (
      <AuthLayout
        mark={<span className="auth-badge is-ok"><Icon icon={CheckmarkCircle02Icon} size={22} /></span>}
        title="Password updated"
        intro="You're signed out everywhere else. Sign in with your new password."
      >
        <div className="auth-form"><Link className="btn btn-primary auth-submit" to="/login">Sign in</Link></div>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title="Set a new password" footer={<Link to="/login">Back to sign in</Link>}>
      <form className="auth-form" onSubmit={submit} noValidate>
        <AuthAlert message={error}>
          {error && <p><Link to="/forgot-password">Get a new link</Link></p>}
        </AuthAlert>
        <PasswordField
          id="password" label="New password" placeholder="New password" autoComplete="new-password" autoFocus
          value={password} onChange={(e) => setPassword(e.target.value)}
          error={showProblem ? problem : undefined} hint={showProblem ? undefined : PASSWORD_HINT}
        />
        <PasswordField
          id="confirm" label="Repeat password" placeholder="Repeat password" autoComplete="new-password"
          value={confirm} onChange={(e) => setConfirm(e.target.value)} error={mismatch ? "The passwords don't match." : undefined}
        />
        <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !!problem || confirm !== password}>
          {busy ? "Saving..." : "Save password"}
        </button>
      </form>
    </AuthLayout>
  );
}
