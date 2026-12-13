import { useEffect, useRef, useState } from "react";
import { Alert02Icon, CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import AuthLayout from "./AuthLayout";
import Link from "../components/Link";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { currentHuman, verifyEmail } from "../lib/session";
import { loadMe } from "../lib/account";

type State = "checking" | "done" | "failed";

/** The page the confirmation email links to. */
export default function VerifyEmail({ token }: { token: string | null }) {
  const [state, setState] = useState<State>(token ? "checking" : "failed");
  const [error, setError] = useState("This link is incomplete. Open it from your email again.");
  const ran = useRef(false);

  useEffect(() => {
    if (!token || ran.current) return;
    ran.current = true; // tokens work once; StrictMode must not spend it twice
    verifyEmail(token)
      .then(() => {
        setState("done");
        if (currentHuman()) loadMe(true).catch(() => undefined);
      })
      .catch((e) => {
        setError(e instanceof ApiError ? e.message : "Something went wrong. Try again.");
        setState("failed");
      });
  }, [token]);

  const signedIn = currentHuman() !== null;
  if (state === "checking") return <AuthLayout title="Confirming your email..."><div /></AuthLayout>;
  if (state === "done") {
    return (
      <AuthLayout
        mark={<span className="auth-badge is-ok"><Icon icon={CheckmarkCircle02Icon} size={22} /></span>}
        title="Email confirmed"
        intro="You're all set. Let's get your domain sending."
      >
        <div className="auth-form">
          <Link className="btn btn-primary auth-submit" to={signedIn ? "/" : "/login"}>{signedIn ? "Continue" : "Sign in"}</Link>
        </div>
      </AuthLayout>
    );
  }
  return (
    <AuthLayout
      mark={<span className="auth-badge is-bad"><Icon icon={Alert02Icon} size={22} /></span>}
      title="That link didn't work"
      intro={error}
    >
      <div className="auth-form">
        <Link className="btn btn-primary auth-submit" to={signedIn ? "/check-email" : "/login"}>{signedIn ? "Send a new link" : "Sign in"}</Link>
      </div>
    </AuthLayout>
  );
}
