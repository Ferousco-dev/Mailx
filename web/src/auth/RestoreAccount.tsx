import { useEffect, useRef, useState } from "react";
import { Alert02Icon, CheckmarkCircle02Icon } from "@hugeicons/core-free-icons";
import AuthLayout from "./AuthLayout";
import Link from "../components/Link";
import Icon from "../components/Icon";
import { ApiError } from "../lib/api";
import { cancelDeletion } from "../lib/session";

type State = "checking" | "done" | "failed";

/** The page the account-deletion confirmation email links to. */
export default function RestoreAccount({ token }: { token: string | null }) {
  const [state, setState] = useState<State>(token ? "checking" : "failed");
  const [error, setError] = useState("This link is incomplete. Open it from your email again.");
  const ran = useRef(false);

  useEffect(() => {
    if (!token || ran.current) return;
    ran.current = true; // tokens work once; StrictMode must not spend it twice
    cancelDeletion(token)
      .then(() => {
        setState("done");
      })
      .catch((e) => {
        setError(e instanceof ApiError ? e.message : "Something went wrong. Try again.");
        setState("failed");
      });
  }, [token]);

  if (state === "checking") return <AuthLayout title="Restoring your account..."><div /></AuthLayout>;
  if (state === "done") {
    return (
      <AuthLayout
        mark={<span className="auth-badge is-ok"><Icon icon={CheckmarkCircle02Icon} size={22} /></span>}
        title="Account restored"
        intro="Your account won't be deleted. Sign in to continue."
      >
        <div className="auth-form">
          <Link className="btn btn-primary auth-submit" to="/login">Sign in</Link>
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
        <Link className="btn btn-primary auth-submit" to="/login">Sign in</Link>
      </div>
    </AuthLayout>
  );
}
