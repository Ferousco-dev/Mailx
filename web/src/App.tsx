import { useEffect, useState } from "react";
import Login from "./auth/Login";
import Signup from "./auth/Signup";
import CliApprove from "./auth/CliApprove";
import OAuthCallback from "./auth/OAuthCallback";
import ForgotPassword from "./auth/ForgotPassword";
import ResetPassword from "./auth/ResetPassword";
import VerifyEmail from "./auth/VerifyEmail";
import RestoreAccount from "./auth/RestoreAccount";
import CheckEmail from "./auth/CheckEmail";
import Onboarding from "./app/Onboarding";
import Shell from "./app/Shell";
import Overview from "./app/Overview";
import Emails from "./app/Emails";
import Domains from "./app/Domains";
import ApiKeys from "./app/ApiKeys";
import Billing from "./app/Billing";
import Metrics from "./app/Metrics";
import Settings from "./app/Settings";
import Webhooks from "./app/Webhooks";
import Topics from "./app/Topics";
import { currentHuman, onSessionChange, restore } from "./lib/session";
import { currentOrg, useMe } from "./lib/account";
import Landing from "./landing/Landing";
import { Privacy, Terms } from "./landing/Pages";
import { Blog } from "./landing/Blog";
import { Docs } from "./landing/Docs";
import { navigate, safeNext, useLocation } from "./lib/router";

// Pages anyone can open. The two email-link pages work signed in or out.
const SIGNED_OUT_ONLY = new Set(["/login", "/signup", "/forgot-password"]);
const EITHER = new Set(["/reset-password", "/verify-email", "/restore-account", "/v1/auth/oauth/github/callback", "/guide", "/privacy", "/terms", "/blog"]);

export default function App() {
  const loc = useLocation();
  // Static hosts may serve the pre-rendered pages as /privacy/; treat that as /privacy.
  const path = loc.path.length > 1 ? loc.path.replace(/\/+$/, "") : loc.path;
  const { search } = loc;
  const params = new URLSearchParams(search);
  const [ready, setReady] = useState(false);
  const [, bump] = useState(0);

  useEffect(() => {
    restore().finally(() => setReady(true));
    return onSessionChange(() => bump((n) => n + 1));
  }, []);

  const signedIn = currentHuman() !== null;
  const open = SIGNED_OUT_ONLY.has(path) || EITHER.has(path) || path.startsWith("/guide/") || path.startsWith("/blog/");

  useEffect(() => {
    if (!ready) return;
    if (!signedIn && !open && path !== "/") navigate(`/login?next=${encodeURIComponent(path + search)}`, true);
    else if (signedIn && SIGNED_OUT_ONLY.has(path)) navigate(safeNext(params.get("next")), true);
  }, [ready, signedIn, open, path, search]); // eslint-disable-line react-hooks/exhaustive-deps

  // Public pages need no session, so they show at once (no blank flash over the pre-rendered HTML).
  if (path === "/guide" || path.startsWith("/guide/")) return <Docs path={path} />;
  if (path === "/blog" || path.startsWith("/blog/")) return <Blog path={path} />;
  if (path === "/privacy") return <Privacy />;
  if (path === "/terms") return <Terms />;
  if (!ready) return null;
  if (path === "/v1/auth/oauth/github/callback") return <OAuthCallback search={search} />;
  if (path === "/verify-email") return <VerifyEmail token={params.get("token")} />;
  if (path === "/restore-account") return <RestoreAccount token={params.get("token")} />;
  if (path === "/reset-password") return <ResetPassword token={params.get("token")} />;
  if (path === "/login") return <Login next={params.get("next")} />;
  if (path === "/signup") return <Signup next={params.get("next")} />;
  if (path === "/forgot-password") return <ForgotPassword />;
  if (!signedIn && path === "/") return <Landing />; // the public home page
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
  const Page = { "/": Overview, "/emails": Emails, "/metrics": Metrics, "/domains": Domains, "/api-keys": ApiKeys, "/webhooks": Webhooks, "/topics": Topics, "/team": Settings, "/billing": Billing, "/settings": Settings }[path] ?? Overview;
  return <Shell><Page /></Shell>;
}
