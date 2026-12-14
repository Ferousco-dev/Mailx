import { useEffect, useRef, useState, type ReactNode } from "react";
import {
  ArrowRight01Icon,
  Cancel01Icon,
  CommandLineIcon,
  GithubIcon,
  Menu01Icon,
} from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import Wordmark from "../components/Wordmark";
import { CopyButton } from "../app/parts";
import LogoScene from "./LogoScene";
import { SNIPPETS } from "./snippets";
import "../styles/landing.css";
import ComingSoon from "../components/ComingSoon";

export const REPO = "https://github.com/Ferousco-dev/Mailx";

// Footer columns. Every link goes somewhere real.
const FOOTER: { title: string; links: { label: string; to: string; external?: boolean }[] }[] = [
  { title: "Product", links: [
    { label: "Pricing", to: "/#pricing" },
    { label: "FAQ", to: "/#faq" },
    { label: "Sign up", to: "/signup" },
    { label: "Log in", to: "/login" },
  ] },
  { title: "Developers", links: [
    { label: "Docs", to: "/guide" },
    { label: "API reference", to: "/docs", external: true },
    { label: "Blog", to: "/blog" },
    { label: "Source code", to: REPO, external: true },
    { label: "Report a bug", to: `${REPO}/issues`, external: true },
  ] },
  { title: "Company", links: [
    { label: "Privacy", to: "/privacy" },
    { label: "Terms", to: "/terms" },
    { label: "Security", to: `${REPO}/security/policy`, external: true },
    { label: "MIT License", to: `${REPO}/blob/main/LICENSE`, external: true },
  ] },
];

// Same order as the sections, top to bottom.
const NAV = [
  { label: "How it works", href: "/#how" },
  { label: "API", href: "/#api" },
  { label: "Features", href: "/#features" },
  { label: "Pricing", href: "/#pricing" },
  { label: "FAQ", href: "/#faq" },
];

/** The public home page, shown at / to people who aren't signed in. */
export default function Landing() {
  useEffect(() => {
    document.title = "MailX: email for developers, delivered then forgotten";
    // Coming from another page with /#section: scroll once the section exists.
    if (window.location.hash) document.querySelector(window.location.hash)?.scrollIntoView();
  }, []);
  return (
    <div className="landing">
      <Header />
      <main>
        <Hero />
        <Promise />
        <How />
        <Terminal />
        <Languages />
        <Features />
        <Pricing />
        <OpenSource />
        <Faq />
      </main>
      <CtaFooter />
    </div>
  );
}

export function Header() {
  const [scrolled, setScrolled] = useState(false);
  const [menu, setMenu] = useState(false);
  const menuBtn = useRef<HTMLButtonElement>(null);
  const closeBtn = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const on = () => setScrolled(window.scrollY > 12);
    on();
    window.addEventListener("scroll", on, { passive: true });
    return () => window.removeEventListener("scroll", on);
  }, []);

  useEffect(() => {
    if (!menu) return;
    document.body.style.overflow = "hidden";
    closeBtn.current?.focus();
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && close();
    window.addEventListener("keydown", onKey);
    return () => {
      document.body.style.overflow = "";
      window.removeEventListener("keydown", onKey);
    };
  }, [menu]); // eslint-disable-line react-hooks/exhaustive-deps

  function close() {
    setMenu(false);
    menuBtn.current?.focus();
  }

  return (
    <>
      <header className={`lp-nav${scrolled ? " is-scrolled" : ""}`}>
        <Wordmark />
        <nav className="lp-links" aria-label="Main">
          {NAV.map((l) => (
            <a key={l.href} className="lp-link" href={l.href}>{l.label}</a>
          ))}
        </nav>
        <div className="lp-actions">
          <a className="lp-link lp-github" href={REPO} target="_blank" rel="noopener noreferrer" aria-label="MailX on GitHub">
            <Icon icon={GithubIcon} size={19} />
            <span>GitHub</span>
          </a>
          <Link className="lp-link lp-login" to="/login">Log in</Link>
          <Link className="btn btn-primary lp-start" to="/signup">
            <span>Start free</span>
            <Icon icon={ArrowRight01Icon} size={16} strokeWidth={2} />
          </Link>
          <button ref={menuBtn} type="button" className="lp-menu" aria-label="Open menu" aria-expanded={menu} aria-controls="lp-sheet" onClick={() => setMenu(true)}>
            <Icon icon={Menu01Icon} size={20} />
          </button>
        </div>
      </header>

      {menu && (
        <div className="lp-sheet" id="lp-sheet" role="dialog" aria-modal="true" aria-label="Menu">
          <div className="lp-sheet-head">
            <Wordmark />
            <button ref={closeBtn} type="button" className="lp-menu" aria-label="Close menu" onClick={close}>
              <Icon icon={Cancel01Icon} size={20} />
            </button>
          </div>
          <nav className="lp-sheet-links" aria-label="Mobile">
            {NAV.map((l) => (
              <a key={l.href} href={l.href} onClick={() => setMenu(false)}>{l.label}</a>
            ))}
            <a href={REPO} target="_blank" rel="noopener noreferrer" onClick={() => setMenu(false)}>GitHub</a>
          </nav>
          <div className="lp-sheet-actions">
            <Link className="btn btn-ghost" to="/login">Log in</Link>
            <Link className="btn btn-primary" to="/signup">Start free <Icon icon={ArrowRight01Icon} size={16} strokeWidth={2} /></Link>
          </div>
        </div>
      )}
    </>
  );
}

function LoginCommand() {
  return (
    <span className="lp-cmd">
      <code><span aria-hidden="true">$ </span>mailx login</code>
      <CopyButton text="mailx login" what="command" />
    </span>
  );
}

function Hero() {
  return (
    <section className="lp-hero" aria-labelledby="hero-title">
      <div className="lp-hero-copy">
        <h1 id="hero-title">We deliver your email.<br />Then we forget it.</h1>
        <p>Email for developers. Send from your terminal, your code or SMTP. 500 emails a day are free.</p>
        <div className="lp-hero-actions">
          <Link className="btn btn-primary lp-big" to="/signup">Start free <Icon icon={ArrowRight01Icon} size={16} strokeWidth={2} /></Link>
          <LoginCommand />
        </div>
      </div>
      <div className="lp-hero-art">
        <LogoScene id="hero" variant="ready" />
      </div>
    </section>
  );
}

function Promise() {
  return (
    <section className="lp-section lp-split" id="promise" aria-labelledby="promise-title">
      <div className="lp-copy">
        <p className="lp-kicker">Deliver and forget</p>
        <h2 id="promise-title">Once it's delivered, the email is gone.</h2>
        <p>
          MailX keeps a message only while it's on its way. When it's delivered, or fails for good, we delete the
          subject, the body, the attachments and the From line.
        </p>
        <p>
          What stays is a short receipt, so you can still see what happened. Receipts are deleted too, after 7 days.
        </p>
      </div>
      <div className="lp-receipt" aria-label="Example receipt">
        <div className="lp-receipt-gone">
          <p className="lp-receipt-label">Deleted after delivery</p>
          <ul>
            <li>Subject</li>
            <li>Body</li>
            <li>Attachments</li>
            <li>From</li>
          </ul>
        </div>
        <div className="lp-receipt-card">
          <div className="lp-receipt-head">
            <b>Receipt</b>
            <span className="lp-pill is-ok">Delivered</span>
          </div>
          <dl>
            <div><dt>To</dt><dd>ada@example.com</dd></div>
            <div><dt>Attempts</dt><dd>1</dd></div>
            <div><dt>Server said</dt><dd><code>250 2.0.0 OK</code></dd></div>
            <div><dt>Kept for</dt><dd>7 or 30 days, then deleted</dd></div>
          </dl>
        </div>
      </div>
    </section>
  );
}

function How() {
  return (
    <section className="lp-section" id="how" aria-labelledby="how-title">
      <div className="lp-head">
        <p className="lp-kicker">How it works</p>
        <h2 id="how-title">From sign-up to sent in three steps.</h2>
      </div>
      <ol className="lp-steps">
        <li>
          <span className="lp-step-n">1</span>
          <h3>Sign in from your terminal</h3>
          <p>Run <code>mailx login</code>. Your browser opens once, you check the code, and the CLI gets its own key. Nobody copies a key around.</p>
          <div className="lp-mini">
            <code>$ mailx login</code>
            <code className="muted">Your code: KQ7M-2XPD</code>
          </div>
        </li>
        <li>
          <span className="lp-step-n">2</span>
          <h3>Add your domain</h3>
          <p>MailX gives you the DNS records to paste at your DNS host, then checks them for you.</p>
          <div className="lp-mini">
            <code>$ mailx domains add yourapp.com</code>
            <code className="muted">TXT  _mailx-verification.yourapp.com</code>
          </div>
        </li>
        <li>
          <span className="lp-step-n">3</span>
          <h3>Send and watch it land</h3>
          <p>Send with the CLI, the API or SMTP. Then watch each email get delivered as it happens.</p>
          <div className="lp-mini">
            <code>$ mailx logs --follow</code>
            <code className="muted">14:02:12  delivered</code>
          </div>
        </li>
      </ol>
    </section>
  );
}

const SESSION: { cmd?: string; out?: string }[] = [
  { cmd: 'mailx send --from hi@yourapp.com \\\n    --to ada@example.com \\\n    --subject "Your sign-in code" \\\n    --text "482913"' },
  { out: "Queued 3f9c1e0a7b2d4c8e9a1f6b3d5e7c2a40 to ada@example.com. Watch it with `mailx logs --follow`." },
  { cmd: "mailx logs --follow" },
  { out: "14:02:11  queued      3f9c1e0a7b2d4c8e9a1f6b3d5e7c2a40" },
  { out: "14:02:12  delivered   3f9c1e0a7b2d4c8e9a1f6b3d5e7c2a40" },
  { cmd: "mailx balance" },
  { out: "Free today:  499 of 500 left" },
];

function Terminal() {
  return (
    <section className="lp-section lp-split is-flip" id="cli" aria-labelledby="cli-title">
      <div className="lp-copy">
        <p className="lp-kicker">Made for the terminal</p>
        <h2 id="cli-title">Do it all without leaving your terminal.</h2>
        <ul className="lp-cmds">
          <li><code>mailx send</code><span>Send an email</span></li>
          <li><code>mailx logs --follow</code><span>Watch delivery as it happens</span></li>
          <li><code>mailx domains add</code><span>Add a domain and get its records</span></li>
          <li><code>mailx balance</code><span>Free emails and balance left</span></li>
          <li><code>mailx whoami</code><span>Where you're signed in</span></li>
        </ul>
        <p className="muted">Prefer clicking? The dashboard does all of it too.</p>
      </div>
      <div className="lp-term" role="img" aria-label="A terminal sending an email with mailx and watching it get delivered">
        <div className="lp-term-bar"><span /><span /><span /><b>~/yourapp</b></div>
        <pre>
          {SESSION.map((l, i) =>
            l.cmd ? (
              <span key={i} className="lp-term-cmd"><span className="lp-term-ps">$ </span>{l.cmd}{"\n"}</span>
            ) : (
              <span key={i} className={l.out?.includes("delivered") ? "lp-term-ok" : "lp-term-out"}>{l.out}{"\n"}</span>
            ),
          )}
        </pre>
      </div>
    </section>
  );
}

/** One API call, shown in the languages people write most. All built-ins. */
function Languages() {
  const [tab, setTab] = useState(SNIPPETS[0].id);
  const tabs = useRef<(HTMLButtonElement | null)[]>([]);
  const current = SNIPPETS.find((s) => s.id === tab) ?? SNIPPETS[0];

  function onKey(e: React.KeyboardEvent, i: number) {
    const step = e.key === "ArrowRight" ? 1 : e.key === "ArrowLeft" ? -1 : 0;
    if (!step) return;
    e.preventDefault();
    const next = (i + step + SNIPPETS.length) % SNIPPETS.length;
    setTab(SNIPPETS[next].id);
    tabs.current[next]?.focus();
  }

  return (
    <section className="lp-section lp-split" id="api" aria-labelledby="api-title">
      <div className="lp-copy">
        <p className="lp-kicker">Any language</p>
        <h2 id="api-title">Or send from your code.</h2>
        <p>It's one HTTPS request with JSON. Every language can make it with what's built in, so there's no SDK to install.</p>
        <ul className="lp-cmds">
          <li><code>POST /v1/emails</code><span>Send one email</span></li>
          <li><code>POST /v1/emails/batch</code><span>Send up to 100 at once</span></li>
          <li><code>GET /v1/emails/{"{id}"}</code><span>See what happened to it</span></li>
          <li><code>POST /v1/webhooks</code><span>Get told when it lands</span></li>
        </ul>
        <a className="text-link" href="/docs" target="_blank" rel="noopener noreferrer">Read the API reference</a>
      </div>
      <div className="lp-term lp-code">
        <div className="lp-code-tabs" role="tablist" aria-label="Language">
          {SNIPPETS.map((s, i) => (
            <button
              key={s.id}
              ref={(el) => { tabs.current[i] = el; }}
              type="button"
              role="tab"
              id={`code-tab-${s.id}`}
              aria-selected={s.id === tab}
              aria-controls="code-panel"
              tabIndex={s.id === tab ? 0 : -1}
              className={s.id === tab ? "is-on" : undefined}
              onClick={() => setTab(s.id)}
              onKeyDown={(e) => onKey(e, i)}
            >
              {s.label}
            </button>
          ))}
        </div>
        <div className="lp-code-body" role="tabpanel" id="code-panel" aria-labelledby={`code-tab-${current.id}`}>
          <CopyButton text={current.code} what={`${current.label} example`} />
          <pre tabIndex={0}><code>{current.code}</code></pre>
        </div>
      </div>
    </section>
  );
}

// Soft rocket smoke behind each feature panel. One cloud bank, framed
// differently per card ("at" picks the slice), so no two cards match.
const SMOKE: [number, number, number][] = [
  [60, 250, 90], [190, 230, 110], [330, 260, 100], [470, 225, 120], [610, 255, 105], [760, 235, 125], [900, 260, 100], [1040, 240, 115],
  [130, 300, 80], [400, 305, 90], [690, 300, 95], [980, 305, 85],
  [260, 150, 46], [560, 140, 40], [850, 150, 50], [1120, 160, 44],
];

function Smoke({ at }: { at: number }) {
  return (
    <svg className="ft-smoke" viewBox={`${at} 0 480 300`} preserveAspectRatio="xMidYMax slice" aria-hidden="true">
      <defs>
        <radialGradient id={`puff-${at}`} cx=".42" cy=".36" r=".7">
          <stop offset="0" stopColor="#ffffff" />
          <stop offset=".6" stopColor="#fafaf9" />
          <stop offset="1" stopColor="#e4e4e1" />
        </radialGradient>
        <filter id={`haze-${at}`} x="-40%" y="-40%" width="180%" height="180%">
          <feGaussianBlur stdDeviation="14" />
        </filter>
      </defs>
      {SMOKE.map(([cx, cy, r], i) => (
        <g key={i}>
          <circle cx={cx + 6} cy={cy + 10} r={r} fill="#c9c9c5" opacity=".4" filter={`url(#haze-${at})`} />
          <circle cx={cx} cy={cy} r={r} fill={`url(#puff-${at})`} />
        </g>
      ))}
    </svg>
  );
}

function FeatureCard({ span, at, title, line, children }: { span: number; at: number; title: string; line: string; children: ReactNode }) {
  return (
    <li className={`ft-card ft-span-${span}`}>
      <div className="ft-art">
        <Smoke at={at} />
        <div className="ft-panel">{children}</div>
      </div>
      <div className="ft-copy">
        <h3>{title}</h3>
        <p>{line}</p>
      </div>
    </li>
  );
}

function Features() {
  return (
    <section className="lp-section" id="features" aria-labelledby="features-title">
      <div className="lp-head">
        <p className="lp-kicker">Features</p>
        <h2 id="features-title">What you need to send well. Nothing you don't.</h2>
      </div>
      <ul className="ft-grid">
        <FeatureCard span={7} at={0} title="Signed and verified" line="Prove you own your domain, then add the DKIM and SPF records the dashboard gives you. MailX checks them for you.">
          <p className="ft-panel-title">yourapp.com</p>
          {[
            ["TXT", "_mailx-verification", "Verified"],
            ["TXT", "DKIM key", "Verified"],
            ["TXT", "SPF", "Verified"],
          ].map(([type, name, state]) => (
            <div className="ft-row" key={name}>
              <span className="ft-type">{type}</span>
              <code>{name}</code>
              <span className="lp-pill is-ok">{state}</span>
            </div>
          ))}
        </FeatureCard>

        <FeatureCard span={5} at={560} title="A receipt for every email" line="Who it went to, each attempt and what the server said. Kept for 7 days.">
          <div className="ft-row is-head"><b>Receipt</b><span className="lp-pill is-ok">Delivered</span></div>
          <div className="ft-row"><span className="muted">To</span><span>ada@example.com</span></div>
          <div className="ft-row"><span className="muted">Server said</span><code>250 2.0.0 OK</code></div>
        </FeatureCard>

        <FeatureCard span={4} at={240} title="Webhooks" line="Hear about delivered, bounced, complained and failed emails as they happen.">
          {[
            ["email.delivered", "200"],
            ["email.bounced", "200"],
            ["email.complained", "200"],
          ].map(([ev, code]) => (
            <div className="ft-row" key={ev}>
              <code>{ev}</code>
              <span className="ft-code">{code}</span>
            </div>
          ))}
        </FeatureCard>

        <FeatureCard span={4} at={700} title="Keys that only send" line="Give a server a key that can send and nothing else. Each key is shown once.">
          <div className="ft-row is-head"><b>Production server</b></div>
          <div className="ft-row"><code>mx_••••••••••••</code></div>
          <div className="ft-row"><span className="lp-pill">emails:send</span></div>
        </FeatureCard>

        <FeatureCard span={4} at={420} title="Your team, signed in safely" line="Invite people by email. Turn on two-step sign-in with an authenticator app.">
          {[
            ["Ada", "Owner"],
            ["Tunde", "Member"],
          ].map(([name, role]) => (
            <div className="ft-row" key={name}>
              <span className="ft-avatar" aria-hidden="true">
                <svg viewBox="0 0 32 32"><circle cx="16" cy="12.5" r="5.5" /><path d="M5 30c0-6.1 4.9-11 11-11s11 4.9 11 11z" /></svg>
              </span>
              <span className="ft-name">{name}</span>
              <span className="muted">{role}</span>
            </div>
          ))}
          <div className="ft-row"><span className="lp-pill is-ok">Two-step on</span></div>
        </FeatureCard>
      </ul>
    </section>
  );
}

// The paid plan's column goes back here when payments launch.
const ROWS: [string, string][] = [
  ["Free emails", "500 a day"],
  ["Daily limit", "500"],
  ["Domains", "2"],
  ["Team", "Just you"],
  ["Receipts kept", "7 days"],
  ["API, SMTP, CLI", "Yes"],
  ["Webhooks", "1 endpoint"],
];

function Pricing() {
  return (
    <section className="lp-section" id="pricing" aria-labelledby="pricing-title">
      <div className="lp-head">
        <p className="lp-kicker">Pricing</p>
        <h2 id="pricing-title">Free while we test.</h2>
        <p>Every account gets 500 free emails a day. An email to three people counts as three. Paid plans are coming soon.</p>
      </div>
      <div className="lp-plans">
        <article className="lp-plan">
          <h3>Free</h3>
          <p className="lp-price"><b>$0</b><span>forever</span></p>
          <p className="lp-plan-note">500 emails a day to build and test with.</p>
          <ul>
            {ROWS.map(([k, free]) => (
              <li key={k}><span>{k}</span><b>{free}</b></li>
            ))}
          </ul>
          <Link className="btn btn-ghost lp-plan-btn" to="/signup">Start free</Link>
        </article>
        <article className="lp-plan is-dark">
          <h3>Pay as you go</h3>
          <ComingSoon rows={6} dark />
        </article>
      </div>
    </section>
  );
}

function OpenSource() {
  return (
    <section className="lp-section lp-split" id="open" aria-labelledby="open-title">
      <div className="lp-copy">
        <p className="lp-kicker">Open source</p>
        <h2 id="open-title">Don't take our word for it. Read the code.</h2>
        <p>The code that deletes your email is open. Anyone can check how it works.</p>
        <a className="btn btn-ghost" href={REPO} target="_blank" rel="noopener noreferrer">
          <Icon icon={GithubIcon} size={18} /> View on GitHub
        </a>
      </div>
      <div className="lp-keep">
        <h3>What we do keep</h3>
        <p>Your setup stays until you delete it. That's your configuration, not your mail.</p>
        <ul>
          <li>Account and workspace settings</li>
          <li>Domains and their DNS records</li>
          <li>API keys (stored hashed)</li>
          <li>Suppression lists, templates and contacts</li>
          <li>Receipts, for 7 or 30 days</li>
        </ul>
      </div>
    </section>
  );
}

const FAQ: [string, string][] = [
  ["Is my email really deleted?", "Yes. Once an email is delivered, or fails for good, MailX deletes its subject, body, attachments and From line. Only the receipt stays, and that's deleted after 7 days."],
  ["Then how do I know what happened to an email?", "The receipt. It shows who the email went to, each delivery attempt, the receiving server's reply and the final status."],
  ["Does an email to three people count as three?", "Yes. Each recipient counts as one email."],
  ["Do I have to use the CLI?", "No. Everything the CLI does, the dashboard and the API do too. Use whichever you like."],
  ["Can I send with SMTP?", "Yes. API, SMTP and the CLI all work on the free plan."],
  ["Why can't I send from any address?", "You can only send from a domain you've verified. It keeps mail on MailX trusted, so everyone's lands in the inbox."],
];

function Faq() {
  return (
    <section className="lp-section lp-faq" id="faq" aria-labelledby="faq-title">
      <div className="lp-head">
        <p className="lp-kicker">FAQ</p>
        <h2 id="faq-title">Questions, answered.</h2>
      </div>
      <div className="lp-faq-list">
        {FAQ.map(([q, a]) => (
          <details key={q}>
            <summary>{q}</summary>
            <p>{a}</p>
          </details>
        ))}
      </div>
    </section>
  );
}

export function CtaFooter() {
  const year = new Date().getFullYear();
  return (
    <footer className="lp-end" aria-labelledby="end-title">
      <div className="lp-end-cta">
        <div className="lp-end-art">
          <LogoScene id="end" variant="mark" />
        </div>
        <div className="lp-end-copy">
          <h2 id="end-title">Your first email is one command away.</h2>
          <p>500 free emails a day. No card needed.</p>
          <div className="lp-hero-actions">
            <Link className="btn btn-primary lp-big" to="/signup">Start free <Icon icon={ArrowRight01Icon} size={16} strokeWidth={2} /></Link>
            <LoginCommand />
          </div>
        </div>
      </div>
      <div className="lp-foot">
        <div className="lp-foot-brand">
          <Wordmark />
          <p>Email for developers. Delivered, then forgotten.</p>
        </div>
        <nav className="lp-foot-cols" aria-label="Footer">
          {FOOTER.map((col) => (
            <div key={col.title}>
              <h3>{col.title}</h3>
              <ul>
                {col.links.map((l) => (
                  <li key={l.label}>
                    {l.external ? (
                      <a href={l.to} {...(l.to.startsWith("http") ? { target: "_blank", rel: "noopener noreferrer" } : {})}>{l.label}</a>
                    ) : l.to.includes("#") ? (
                      <a href={l.to}>{l.label}</a>
                    ) : (
                      <Link to={l.to}>{l.label}</Link>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          ))}
        </nav>
        <p className="lp-copyright">
          <Icon icon={CommandLineIcon} size={15} /> Open source under the MIT License. © {year} MailX
        </p>
      </div>
    </footer>
  );
}
