import { useRef, useState, type FormEvent } from "react";
import AuthLayout from "./AuthLayout";
import { AuthAlert, PasswordField, TextField } from "./AuthFields";
import Link from "../components/Link";
import GitHubButton from "./GitHubButton";
import { ApiError } from "../lib/api";
import { signUp } from "../lib/session";
import { navigate, safeNext } from "../lib/router";
import { EMAIL_HINT, looksLikeEmail } from "../lib/email";
import { PASSWORD_HINT, passwordProblem } from "../lib/password";

export default function Signup({ next }: { next: string | null }) {
  const target = safeNext(next);
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [emailError, setEmailError] = useState<string | undefined>();
  const [agreed, setAgreed] = useState(false);
  const [termsError, setTermsError] = useState(false);
  const termsBox = useRef<HTMLInputElement>(null);
  const problem = passwordProblem(password);
  const showProblem = password.length >= 8 && problem; // only nag once they have typed enough

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!looksLikeEmail(email)) {
      setEmailError(EMAIL_HINT);
      return;
    }
    if (problem) return;
    if (!agreed) {
      setTermsError(true);
      termsBox.current?.focus();
      return;
    }
    setBusy(true);
    setError(null);
    setEmailError(undefined);
    try {
      await signUp(name.trim(), email.trim(), password, agreed);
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
        <GitHubButton
          next={target}
          onError={setError}
          terms={{ agreed, missing: () => { setTermsError(true); termsBox.current?.focus(); } }}
        />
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
          error={showProblem ? problem : undefined}
          hint={showProblem ? undefined : PASSWORD_HINT}
        />
        <div className={termsError ? "auth-check is-error" : "auth-check"}>
          <input
            ref={termsBox}
            id="terms"
            type="checkbox"
            checked={agreed}
            onChange={(e) => { setAgreed(e.target.checked); if (e.target.checked) setTermsError(false); }}
            aria-describedby={termsError ? "terms-error" : undefined}
            aria-invalid={termsError || undefined}
          />
          <label htmlFor="terms">
            I agree to the <a href="/terms" target="_blank" rel="noopener">Terms of service</a> and{" "}
            <a href="/privacy" target="_blank" rel="noopener">Privacy policy</a>.
          </label>
        </div>
        {termsError && <p className="auth-check-error" id="terms-error" role="alert">Tick the box to agree before you create an account.</p>}
        <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !agreed || !name.trim() || !email || !!problem}>
          {busy ? "Creating account..." : "Create account"}
        </button>
      </form>
    </AuthLayout>
  );
}
