import { useEffect, useState } from "react";
import Login from "./auth/Login";
import Signup from "./auth/Signup";
import CliApprove from "./auth/CliApprove";
import Home from "./Home";
import OAuthCallback from "./auth/OAuthCallback";
import { currentHuman, onSessionChange, restore } from "./lib/session";
import { navigate, safeNext, useLocation } from "./lib/router";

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
  const isCallback = path === "/v1/auth/oauth/github/callback";
  const isPublic = path === "/login" || path === "/signup" || isCallback;

  useEffect(() => {
    if (!ready) return;
    if (!signedIn && !isPublic) navigate(`/login?next=${encodeURIComponent(path + search)}`, true);
    else if (signedIn && isPublic && !isCallback) navigate(safeNext(params.get("next")), true);
  }, [ready, signedIn, isPublic, path, search]); // eslint-disable-line react-hooks/exhaustive-deps

  if (!ready) return null;
  if (isCallback) return <OAuthCallback search={search} />;
  if (path === "/login") return <Login next={params.get("next")} />;
  if (path === "/signup") return <Signup next={params.get("next")} />;
  if (!signedIn) return null;
  if (path === "/cli") return <CliApprove code={params.get("code")} />;
  return <Home />;
}
