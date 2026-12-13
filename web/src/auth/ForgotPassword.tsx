import { useState, type FormEvent } from "react";
import { Mail01Icon } from "@hugeicons/core-free-icons";
import AuthLayout from "./AuthLayout";
import { AuthAlert, TextField } from "./AuthFields";
import Link from "../components/Link";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { forgotPassword } from "../lib/session";
import { EMAIL_HINT, looksLikeEmail } from "../lib/email";

export default function ForgotPassword() {
  const [email, setEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (!looksLikeEmail(email)) return setError(EMAIL_HINT);
    setBusy(true);
    setError(null);
    try {
      await forgotPassword(email.trim());
      setSent(true);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Something went wrong. Try again.");
    } finally {
      setBusy(false);
    }
  }

  if (sent) {
    return (
      <AuthLayout
        mark={<span className="auth-badge"><Icon icon={Mail01Icon} size={22} /></span>}
        title="Check your email"
        intro={<>If <b>{email.trim()}</b> has an account, a reset link is on its way. It works for 5 minutes.</>}
        footer={<Link to="/login">Back to sign in</Link>}
      >
        <div className="auth-form">
          <button className="btn btn-ghost auth-submit" type="button" onClick={() => setSent(false)}>Use a different email</button>
        </div>
      </AuthLayout>
    );
  }

  return (
    <AuthLayout title="Reset your password" intro="We'll email you a link to set a new one." footer={<Link to="/login">Back to sign in</Link>}>
      <form className="auth-form" onSubmit={submit} noValidate>
        <AuthAlert message={error} />
        <TextField id="email" label="Email" type="email" placeholder="Email" autoComplete="email" autoFocus value={email} onChange={(e) => setEmail(e.target.value)} />
        <button className="btn btn-primary auth-submit" type="submit" disabled={busy || !email.includes("@")}>
          {busy ? "Sending..." : "Send reset link"}
        </button>
      </form>
    </AuthLayout>
  );
}
