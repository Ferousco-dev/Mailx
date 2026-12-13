import { useEffect, useRef, useState } from "react";
import AuthLayout from "./AuthLayout";
import { AuthAlert } from "./AuthFields";
import Link from "../components/Link";
import Login from "./Login";
import { ApiError } from "../lib/api";
import { finishOAuth } from "../lib/session";
import { navigate, safeNext } from "../lib/router";

export default function OAuthCallback({ search }: { search: string }) {
  const [error, setError] = useState<string | null>(null);
  const [mfa, setMfa] = useState<{ token: string; next: string } | null>(null);
  const once = useRef(false);

  useEffect(() => {
    if (once.current) return; // the code works once; StrictMode runs effects twice
    once.current = true;
    finishOAuth("github", search)
      .then(({ next, mfa }) => {
        if (mfa) setMfa({ token: mfa.mfa_token, next });
        else navigate(safeNext(next), true);
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "GitHub sign-in didn't finish. Try again."));
  }, [search]);

  if (mfa) return <Login next={mfa.next} initialMfaToken={mfa.token} />;
  return (
    <AuthLayout title={error ? "Sign-in didn't finish" : "Signing you in..."} footer={error ? <Link to="/login">Back to sign in</Link> : undefined}>
      <div className="auth-form"><AuthAlert message={error} /></div>
    </AuthLayout>
  );
}
