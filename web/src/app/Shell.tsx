import { useEffect, useState, type ReactNode } from "react";
import { Analytics01Icon, Cancel01Icon, DashboardSquare01Icon, Globe02Icon, Key01Icon, Logout01Icon, Mail01Icon, Menu01Icon, SidebarLeft01Icon, Tag01Icon, WebhookIcon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import Wordmark from "../components/Wordmark";
import UsageCard from "./UsageCard";
import { ConfirmHost, confirm } from "./Confirm";
import CliDrawer from "./CliDrawer";
import { Avatar } from "./Avatar";
import { currentOrg, useMe } from "../lib/account";
import { logOut } from "../lib/session";
import { navigate, useLocation } from "../lib/router";

const NAV = [
  { to: "/", label: "Overview", icon: DashboardSquare01Icon },
  { to: "/emails", label: "Emails", icon: Mail01Icon },
  { to: "/metrics", label: "Metrics", icon: Analytics01Icon },
  { to: "/domains", label: "Domains", icon: Globe02Icon },
  { to: "/api-keys", label: "API keys", icon: Key01Icon },
  { to: "/webhooks", label: "Webhooks", icon: WebhookIcon },
  { to: "/topics", label: "Topics", icon: Tag01Icon },
];

const KEY = "mailx.sidebar";
function readCollapsed() {
  try {
    return localStorage.getItem(KEY) === "folded";
  } catch {
    return false;
  }
}

/**
 * Flat sidebar on a sunken canvas; the page is a raised panel above it.
 * On desktop the sidebar folds down to icons and remembers it. On phones it
 * slides in from the left.
 */
export default function Shell({ children }: { children: ReactNode }) {
  const { path } = useLocation();
  const { me } = useMe();
  const org = currentOrg();
  const [open, setOpen] = useState(false);
  const [folded, setFolded] = useState(readCollapsed);
  const close = () => setOpen(false);
  const active = (to: string) => (to === "/" ? path === "/" : path === to || path.startsWith(to + "/"));

  useEffect(() => {
    try {
      localStorage.setItem(KEY, folded ? "folded" : "open");
    } catch {
      /* storage blocked: the choice lasts until reload */
    }
  }, [folded]);

  async function signOut() {
    if (!(await confirm({ title: "Sign out?", text: "You'll need to sign in again to use the dashboard on this device.", yes: "Sign out" }))) return;
    const ended = await logOut();
    navigate(ended ? "/login" : "/login?signout=incomplete", true);
  }

  const row = (to: string, label: string, lead: ReactNode) => (
    <Link
      key={to}
      to={to}
      onClick={close}
      className={`side-link${active(to) ? " is-active" : ""}`}
      aria-current={active(to) ? "page" : undefined}
      title={folded ? label : undefined}
    >
      {lead}
      <span className="side-label">{label}</span>
    </Link>
  );

  return (
    <div className={`app${folded ? " is-folded" : ""}`}>
      <a className="skip" href="#main">Skip to content</a>
      <header className="app-top">
        <Wordmark />
        <button type="button" className="icon-btn" aria-label="Open menu" aria-expanded={open} onClick={() => setOpen(true)}><Icon icon={Menu01Icon} /></button>
      </header>
      <aside className={`side${open ? " is-open" : ""}`} aria-label="Sidebar">
        <div className="side-head">
          <Wordmark compact={folded} />
          <button
            type="button"
            className="icon-btn side-fold"
            onClick={() => setFolded((v) => !v)}
            aria-label={folded ? "Expand sidebar" : "Collapse sidebar"}
            aria-expanded={!folded}
            title={folded ? "Expand sidebar" : "Collapse sidebar"}
          >
            <Icon icon={SidebarLeft01Icon} size={18} className={folded ? "flip" : undefined} />
          </button>
          <button type="button" className="icon-btn side-close" aria-label="Close menu" onClick={close}><Icon icon={Cancel01Icon} /></button>
        </div>
        <nav aria-label="Primary" className="side-nav">
          {NAV.map((n) => row(n.to, n.label, <Icon icon={n.icon} size={19} />))}
        </nav>
        <div className="side-foot">
          {org && !folded && <UsageCard org={org.id} onNavigate={close} />}
          <div className="side-foot-row">
            {row("/settings", "Settings", <Avatar name={me?.name ?? ""} url={me?.avatar_url} size={24} />)}
            <button type="button" className="icon-btn is-danger" onClick={signOut} aria-label="Sign out" title="Sign out">
              <Icon icon={Logout01Icon} size={18} />
            </button>
          </div>
        </div>
      </aside>
      {open && <div className="side-scrim" onClick={close} aria-hidden="true" />}
      <main id="main" className="panel">
        <div className="panel-inner">{children}</div>
      </main>
      <CliDrawer />
      <ConfirmHost />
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
