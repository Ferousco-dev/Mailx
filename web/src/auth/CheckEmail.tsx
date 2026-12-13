import { useEffect, useState } from "react";
import { Mail01Icon } from "@hugeicons/core-free-icons";
import AuthLayout from "./AuthLayout";
import { AuthAlert } from "./AuthFields";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { logOut, resendVerification } from "../lib/session";
import { loadMe, useMe } from "../lib/account";
import { navigate } from "../lib/router";

// Confirmed: show the page this tab was opened on (a /cli link keeps its code).
const stay = () => navigate(location.pathname + location.search, true);

/** Shown after sign-up until the email is confirmed. */
export default function CheckEmail() {
  const { me } = useMe();
  const [note, setNote] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // Confirming in another tab moves this one on by itself.
  useEffect(() => {
    const id = window.setInterval(() => {
      loadMe(true).then((m) => m.email_verified_at && stay()).catch(() => undefined);
    }, 5000);
    return () => window.clearInterval(id);
  }, []);
  useEffect(() => {
    if (me?.email_verified_at) stay();
  }, [me]);

  async function resend() {
    if (!me) return;
    setBusy(true);
    setError(null);
    setNote(null);
    try {
      await resendVerification(me.email);
      setNote("Sent. Check your inbox and spam folder.");
    } catch (e) {
      setError(e instanceof ApiError ? e.message : "Something went wrong. Try again.");
    } finally {
      setBusy(false);
    }
  }

  return (
    <AuthLayout
      mark={<span className="auth-badge"><Icon icon={Mail01Icon} size={22} /></span>}
      title="Confirm your email"
      intro={<>We sent a link to <b>{me?.email ?? "your inbox"}</b>. Open it to finish setting up.</>}
      footer={
        <button type="button" className="auth-linkbtn" onClick={async () => { const ended = await logOut(); navigate(ended ? "/login" : "/login?signout=incomplete", true); }}>
          Wrong email? Sign out
        </button>
      }
    >
      <div className="auth-form">
        <AuthAlert message={error} />
        {note && <p className="auth-note" role="status">{note}</p>}
        <button className="btn btn-ghost auth-submit" type="button" onClick={resend} disabled={busy || !me}>
          {busy ? "Sending..." : "Send the link again"}
        </button>
      </div>
    </AuthLayout>
  );
}
