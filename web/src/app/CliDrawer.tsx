import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from "react";
import { ArrowLeft01Icon, MailSend01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import { CopyButton } from "./parts";
import { useLocation } from "../lib/router";

type Doc = { title: string; intro: string; items: { cmd: string; what: string }[] };

// Only commands the CLI really has (cmd/mailxcli). Keep in step with it.
const DOCS: Record<string, Doc> = {
  "": {
    title: "Overview",
    intro: "Everything here works from your terminal too.",
    items: [
      { cmd: "mailx login", what: "Sign in with your browser. The CLI makes its own key." },
      { cmd: "mailx whoami", what: "Where you are signed in." },
      { cmd: 'mailx send --from you@yourdomain.com --to ada@example.com --subject "Hi" --text "It works"', what: "Send an email." },
      { cmd: "mailx logs --follow", what: "Watch delivery results as they happen." },
    ],
  },
  emails: {
    title: "Emails",
    intro: "Send and watch emails from your terminal.",
    items: [
      { cmd: "mailx logs", what: "Recent emails and their status." },
      { cmd: "mailx logs --limit 50", what: "Show more (1 to 100)." },
      { cmd: "mailx logs --follow", what: "Keep watching. Short form: -f." },
      { cmd: 'mailx send --from you@yourdomain.com --to ada@example.com --subject "Hi" --text "It works"', what: "Send a plain text email." },
      { cmd: "mailx send --from you@yourdomain.com --to ada@example.com --subject \"Hi\" --html-file email.html", what: "Send HTML from a file. Also: --cc, --bcc, --reply-to. Repeat --to for more people." },
    ],
  },
  domains: {
    title: "Domains",
    intro: "Add and check your sending domains.",
    items: [
      { cmd: "mailx domains list", what: "Your domains and their status." },
      { cmd: "mailx domains add yourdomain.com", what: "Add a domain and print its DNS records." },
      { cmd: "mailx domains verify yourdomain.com", what: "Check the domain's DNS now." },
    ],
  },
  "api-keys": {
    title: "API keys",
    intro: "The CLI doesn't need a key from this page. Signing in makes one for it.",
    items: [
      { cmd: "mailx login", what: "Sign in with your browser." },
      { cmd: "mailx login --with-key", what: "Paste a key from this page instead, for servers with no browser." },
      { cmd: "MAILX_API_KEY=your_key mailx send ...", what: "Use a key for one command without saving it." },
      { cmd: "mailx logout", what: "Remove the saved key from this computer." },
    ],
  },
  billing: {
    title: "Plan and billing",
    intro: "Check what's left without opening the dashboard.",
    items: [{ cmd: "mailx balance", what: "Your balance and today's free emails." }],
  },
  settings: {
    title: "Settings",
    intro: "Your sign-in on this computer.",
    items: [
      { cmd: "mailx whoami", what: "Who you are signed in as, and where." },
      { cmd: "mailx login --no-browser", what: "Print the sign-in link instead of opening it." },
      { cmd: "mailx logout", what: "Sign the CLI out." },
    ],
  },
};

const WIDTH = 400;

/** A tab on the right edge. Drag it left (or tap it) to pull out the CLI commands for this page. */
export default function CliDrawer() {
  const { path } = useLocation();
  const doc = DOCS[path.split("/")[1] ?? ""] ?? DOCS[""];
  const [shown, setShown] = useState(0); // how far it is pulled out, in px
  const [dragging, setDragging] = useState(false);
  const start = useRef<{ x: number; shown: number; moved: boolean; width: number } | null>(null);
  const body = useRef<HTMLDivElement>(null);
  const width = () => Math.min(WIDTH, window.innerWidth - 24);
  const open = shown > 0;

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setShown(0);
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open]);

  useEffect(() => {
    if (body.current) body.current.inert = !open;
  }, [open]);

  function down(e: ReactPointerEvent<HTMLButtonElement>) {
    e.currentTarget.setPointerCapture(e.pointerId);
    start.current = { x: e.clientX, shown, moved: false, width: width() };
    setDragging(true);
  }
  function move(e: ReactPointerEvent<HTMLButtonElement>) {
    const s = start.current;
    if (!s) return;
    const dx = s.x - e.clientX;
    if (Math.abs(dx) > 4) s.moved = true;
    if (s.moved) setShown(Math.max(0, Math.min(s.width, s.shown + dx)));
  }
  function up() {
    const s = start.current;
    start.current = null;
    setDragging(false);
    if (!s) return;
    if (!s.moved) return setShown(s.shown > 0 ? 0 : s.width); // a tap toggles
    setShown((v) => (v > s.width / 3 ? s.width : 0));
  }

  return (
    <>
      {open && !dragging && <div className="cli-scrim" onClick={() => setShown(0)} aria-hidden="true" />}
      <aside
        className={`cli-drawer${dragging ? " is-dragging" : ""}`}
        style={{ width: Math.min(WIDTH, typeof window === "undefined" ? WIDTH : window.innerWidth - 24), transform: `translateX(calc(100% - ${shown}px))` }}
        aria-label="CLI commands for this page"
      >
        <button
          type="button"
          className="cli-tab"
          onPointerDown={down}
          onPointerMove={move}
          onPointerUp={up}
          onPointerCancel={up}
          onKeyDown={(e) => {
            if (e.key === "Enter" || e.key === " ") {
              e.preventDefault();
              setShown(open ? 0 : width());
            }
          }}
          aria-expanded={open}
          aria-label={open ? "Hide CLI commands" : "Show CLI commands for this page"}
          title="Drag or tap for CLI commands"
        >
          <Icon icon={ArrowLeft01Icon} size={14} className={open ? "flip" : undefined} />
          <Icon icon={MailSend01Icon} size={18} />
        </button>
        <div className="cli-body" ref={body}>
          <p className="cli-kicker">In your terminal</p>
          <h2>{doc.title}</h2>
          <p className="cli-intro">{doc.intro}</p>
          <ul className="cli-list">
            {doc.items.map((it) => (
              <li key={it.cmd}>
                <div className="cli-cmd">
                  <code>
                    <span aria-hidden="true">$ </span>
                    {it.cmd}
                  </code>
                  <CopyButton text={it.cmd} what="command" />
                </div>
                <p>{it.what}</p>
              </li>
            ))}
          </ul>
          <p className="cli-foot">
            Run <code>mailx help</code> for every command.
          </p>
        </div>
      </aside>
    </>
  );
}
