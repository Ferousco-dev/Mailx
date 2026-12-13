import { useState, type ReactNode } from "react";
import { Cancel01Icon, DashboardSquare01Icon, Globe02Icon, Key01Icon, Logout01Icon, Mail01Icon, Menu01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import Wordmark from "../components/Wordmark";
import UsageCard from "./UsageCard";
import { currentOrg, useMe } from "../lib/account";
import { logOut } from "../lib/session";
import { navigate, useLocation } from "../lib/router";

const NAV = [
  { to: "/", label: "Overview", icon: DashboardSquare01Icon },
  { to: "/emails", label: "Emails", icon: Mail01Icon },
  { to: "/domains", label: "Domains", icon: Globe02Icon },
  { to: "/api-keys", label: "API keys", icon: Key01Icon },
];

/** Flat sidebar on the canvas; the page is a raised panel above it. */
export default function Shell({ children }: { children: ReactNode }) {
  const { path } = useLocation();
  const { me } = useMe();
  const org = currentOrg();
  const [open, setOpen] = useState(false);
  const close = () => setOpen(false);
  const active = (to: string) => (to === "/" ? path === "/" : path === to || path.startsWith(to + "/"));

  const side = (
    <div className="side-inner">
      <div className="side-head">
        <Wordmark />
        <button type="button" className="side-close" aria-label="Close menu" onClick={close}><Icon icon={Cancel01Icon} /></button>
      </div>
      <div className="side-org">
        <span className="side-org-name">{org?.name ?? "Workspace"}</span>
        <span className="side-org-sub">{me?.email}</span>
      </div>
      <nav aria-label="Primary" className="side-nav">
        {NAV.map((n) => (
          <Link key={n.to} to={n.to} onClick={close} className={`side-link${active(n.to) ? " is-active" : ""}`} aria-current={active(n.to) ? "page" : undefined}>
            <Icon icon={n.icon} size={18} /> {n.label}
          </Link>
        ))}
      </nav>
      <div className="side-foot">
        {org && <UsageCard org={org.id} onNavigate={close} />}
        <button
          type="button"
          className="side-link side-signout"
          onClick={async () => {
            const ended = await logOut();
            navigate(ended ? "/login" : "/login?signout=incomplete", true);
          }}
        >
          <Icon icon={Logout01Icon} size={18} /> Sign out
        </button>
      </div>
    </div>
  );

  return (
    <div className="app">
      <a className="skip" href="#main">Skip to content</a>
      <header className="app-top">
        <Wordmark />
        <button type="button" className="icon-btn" aria-label="Open menu" aria-expanded={open} onClick={() => setOpen(true)}><Icon icon={Menu01Icon} /></button>
      </header>
      <aside className={`side${open ? " is-open" : ""}`}>{side}</aside>
      {open && <div className="side-scrim" onClick={close} aria-hidden="true" />}
      <main id="main" className="panel">
        <div className="panel-inner">{children}</div>
      </main>
    </div>
  );
}

export function PageHead({ title, intro, action }: { title: string; intro?: ReactNode; action?: ReactNode }) {
  return (
    <header className="page-head">
      <div>
        <h1>{title}</h1>
        {intro && <p>{intro}</p>}
      </div>
      {action}
    </header>
  );
}
