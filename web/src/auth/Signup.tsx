import { useState, type FormEvent } from "react";
import AuthLayout from "./AuthLayout";
import { AuthAlert, PasswordField, TextField } from "./AuthFields";
import Link from "../components/Link";
import GitHubButton from "./GitHubButton";
import { ApiError } from "../lib/api";
import { signUp } from "../lib/session";
import { navigate, safeNext } from "../lib/router";

export default function Signup({ next }: { next: string | null }) {
  const target = safeNext(next);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [emailError, setEmailError] = useState<string | undefined>();
  const short = password.length > 0 && password.length < 8;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (password.length < 8) return;
    setBusy(true);
    setError(null);
    setEmailError(undefined);
    try {
      await signUp(name.trim(), email.trim(), password);
      navigate(target, true);
    } catch (err) {
      if (err instanceof ApiError && err.code === "email_taken") setEmailError("This email already has an account. Sign in instead.");
      else setError(err instanceof ApiError ? err.message : "Something went wrong. Try again.");
      setBusy(false);
    }
  }

  const loginHref = "/login" + (next ? `?next=${encodeURIComponent(target)}` : "");
  return (
    <AuthLayout
      title="Create your account"
      intro="Free to start. No card needed."
      footer={<>Already have an account? <Link to={loginHref}>Sign in</Link></>}
    >
      <form className="auth-form" onSubmit={submit} noValidate>
        <AuthAlert message={error} />
        <GitHubButton next={target} onError={setError} />
        <TextField
          id="name" label="Name" placeholder="Your name" autoComplete="name"
          value={name} onChange={(e) => setName(e.target.value)} required maxLength={200}
        />
        <TextField
          id="email" label="Email" type="email" placeholder="Email" autoComplete="email"
          value={email} onChange={(e) => setEmail(e.target.value)} required error={emailError}
        />
        <PasswordField
          id="password" label="Password" placeholder="Password" autoComplete="new-password"
          value={password} onChange={(e) => setPassword(e.target.value)} required
          error={short ? "Use at least 8 characters." : undefined}
          hint={short ? undefined : "At least 8 characters."}
        />
        <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !name.trim() || !email || password.length < 8}>
          {busy ? "Creating account..." : "Create account"}
        </button>
      </form>
    </AuthLayout>
  );
}
