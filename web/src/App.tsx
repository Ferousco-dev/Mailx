import { useEffect, useState } from "react";
import Login from "./auth/Login";
import Signup from "./auth/Signup";
import CliApprove from "./auth/CliApprove";
import OAuthCallback from "./auth/OAuthCallback";
import ForgotPassword from "./auth/ForgotPassword";
import ResetPassword from "./auth/ResetPassword";
import VerifyEmail from "./auth/VerifyEmail";
import CheckEmail from "./auth/CheckEmail";
import Onboarding from "./app/Onboarding";
import Shell from "./app/Shell";
import Overview from "./app/Overview";
import Emails from "./app/Emails";
import Domains from "./app/Domains";
import ApiKeys from "./app/ApiKeys";
import Billing from "./app/Billing";
import { currentHuman, onSessionChange, restore } from "./lib/session";
import { currentOrg, useMe } from "./lib/account";
import { navigate, safeNext, useLocation } from "./lib/router";

// Pages anyone can open. The two email-link pages work signed in or out.
const SIGNED_OUT_ONLY = new Set(["/login", "/signup", "/forgot-password"]);
const EITHER = new Set(["/reset-password", "/verify-email", "/v1/auth/oauth/github/callback"]);

export default function App() {
  const { path, search } = useLocation();
  const params = new URLSearchParams(search);
  const [ready, setReady] = useState(false);
  const [, bump] = useState(0);

  useEffect(() => {
    restore().finally(() => setReady(true));
    return onSessionChange(() => bump((n) => n + 1));
  }, []);

  const signedIn = currentHuman() !== null;
  const open = SIGNED_OUT_ONLY.has(path) || EITHER.has(path);

  useEffect(() => {
    if (!ready) return;
    if (!signedIn && !open) navigate(`/login?next=${encodeURIComponent(path + search)}`, true);
    else if (signedIn && SIGNED_OUT_ONLY.has(path)) navigate(safeNext(params.get("next")), true);
  }, [ready, signedIn, open, path, search]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!ready) return null;
  if (path === "/v1/auth/oauth/github/callback") return <OAuthCallback search={search} />;
  if (path === "/verify-email") return <VerifyEmail token={params.get("token")} />;
  if (path === "/reset-password") return <ResetPassword token={params.get("token")} />;
  if (path === "/login") return <Login next={params.get("next")} />;
  if (path === "/signup") return <Signup next={params.get("next")} />;
  if (path === "/forgot-password") return <ForgotPassword />;
  if (!signedIn) return null;
  return <SignedIn path={path} params={params} />;
}

/** Everything behind sign-in. A new account confirms its email first. */
function SignedIn({ path, params }: { path: string; params: URLSearchParams }) {
  const { me, error } = useMe();
  if (error) return <p className="boot-error">{error}</p>;
  if (!me) return null;
  if (me.email_verification_required && !me.email_verified_at) return <CheckEmail />;
  if (path === "/cli") return <CliApprove code={params.get("code")} />;
  if (path === "/setup" || !currentOrg()) return <Onboarding />;
  const Page = { "/": Overview, "/emails": Emails, "/domains": Domains, "/api-keys": ApiKeys, "/billing": Billing }[path] ?? Overview;
  return <Shell><Page /></Shell>;
}
