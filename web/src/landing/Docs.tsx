import { useEffect, useState, type ReactNode } from "react";
import { ArrowLeft01Icon, ArrowRight01Icon, Menu01Icon } from "@hugeicons/core-free-icons";
import Icon from "../components/Icon";
import Link from "../components/Link";
import { CopyButton } from "../app/parts";
import { CtaFooter, Header, REPO } from "./Landing";
import "../styles/landing.css";

/**
 * The docs at /guide and /guide/<page>: a side menu grouped into sections,
 * one topic per page, and next/previous links at the bottom.
 * Every statement here must match the code (Ilana: architecture.md).
 */

// The install scripts are served from this site (web/public/install.sh and
// install.ps1), so the commands show whatever address the docs are open on.
// At build time (prerender) there is no window: scripts/prerender.mjs swaps
// the placeholder for MAILX_SITE_URL.
const SITE = typeof window === "undefined" ? "__MAILX_SITE__" : window.location.origin;

function Code({ children, label }: { children: string; label?: string }) {
  return (
    <div className="lp-code">
      {label && <p className="lp-code-label">{label}</p>}
      <pre><code>{children}</code></pre>
      <CopyButton text={children.replace(/^\$ /gm, "")} what="command" />
    </div>
  );
}

function Note({ children }: { children: ReactNode }) {
  return <div className="lp-note">{children}</div>;
}

type Doc = { slug: string; title: string; lead: string; body: () => ReactNode };
type Group = { name: string; docs: Doc[] };

const GROUPS: Group[] = [
  {
    name: "Get started",
    docs: [
      {
        slug: "",
        title: "Introduction",
        lead: "MailX sends email for your app, then deletes it once it's delivered. You keep a short receipt of what happened.",
        body: () => (
          <>
            <p>You can send three ways, and they all go through the same checks and the same delivery:</p>
            <ul>
              <li>the <code>mailx</code> command line tool, good for trying things and for scripts,</li>
              <li>the HTTP API, for your app's code,</li>
              <li>SMTP, if your framework already sends mail that way.</li>
            </ul>
            <h2 id="path">Where to start</h2>
            <p>
              Most people go <Link to="/guide/install">install the CLI</Link>, then follow the{" "}
              <Link to="/guide/quickstart">quickstart</Link>. It takes a few minutes, and you need a domain you can add
              DNS records to.
            </p>
            <h2 id="words">A few words we use</h2>
            <ul>
              <li><b>Workspace:</b> your team's space. Domains, keys, emails and balance belong to it.</li>
              <li><b>Verified domain:</b> a domain you've proved is yours. You can only send from these.</li>
              <li><b>Receipt:</b> what's left after delivery: who it went to, each attempt and what the server said.</li>
            </ul>
          </>
        ),
      },
      {
        slug: "install",
        title: "Install the CLI",
        lead: "One command installs mailx. It's a single file, so you don't need Go, Node or anything else.",
        body: () => (
          <>
            <h2 id="mac-linux">macOS and Linux</h2>
            <Code>{`$ curl -fsSL ${SITE}/install.sh | sh`}</Code>
            <p>
              This finds the right build for your computer, checks it against the published checksum, and puts{" "}
              <code>mailx</code> in <code>~/.local/bin</code>. If that folder isn't on your <code>PATH</code> yet, the
              script tells you the line to add.
            </p>

            <h2 id="windows">Windows</h2>
            <p>In PowerShell:</p>
            <Code>{`$ irm ${SITE}/install.ps1 | iex`}</Code>
            <p>
              This puts <code>mailx.exe</code> in your user folder and adds it to your <code>PATH</code>. Open a new
              terminal afterwards.
            </p>

            <h2 id="check">Check it works</h2>
            <Code>{"$ mailx version"}</Code>
            <p>Next, <Link to="/guide/quickstart">send your first email</Link>.</p>

            <h2 id="update">Update</h2>
            <Code>{"$ mailx update"}</Code>
            <p>
              mailx checks for a newer version, downloads it, checks it against the checksum and swaps it in. If the
              download doesn't match, nothing changes. Running the install command again also updates it.
            </p>

            <h2 id="version">Install a set version</h2>
            <Code label="macOS and Linux">{`$ curl -fsSL ${SITE}/install.sh | MAILX_VERSION=v0.50.0 sh`}</Code>
            <p>
              Set <code>MAILX_INSTALL_DIR</code> the same way to install somewhere else. Every version and its notes are
              on the <a href={`${REPO}/releases`} target="_blank" rel="noopener noreferrer">releases page</a>, where you
              can also download a build by hand.
            </p>

            <h2 id="uninstall">Uninstall</h2>
            <p>
              Run <code>mailx logout</code> to remove your saved key, then delete the <code>mailx</code> file
              (<code>~/.local/bin/mailx</code>, or <code>mailx.exe</code> in{" "}
              <code>%LOCALAPPDATA%\Programs\mailx</code> on Windows).
            </p>
          </>
        ),
      },
      {
        slug: "quickstart",
        title: "Send your first email",
        lead: "From nothing to a delivered email. You need the CLI installed and a domain you can add DNS records to.",
        body: () => (
          <>
            <h2 id="login">1. Sign in</h2>
            <Code>{"$ mailx login"}</Code>
            <p>
              Your browser opens with a short code. Check it matches the one in your terminal, then approve. The CLI
              gets its own key and saves it in a file only you can read. No account yet?{" "}
              <Link to="/signup">Sign up</Link> first, it's free.
            </p>
            <p>
              On a server with no browser, run <code>mailx login --no-browser</code> and open the link on any device.
            </p>

            <h2 id="domain">2. Add your domain</h2>
            <Code>{"$ mailx domains add yourapp.com"}</Code>
            <p>Add the TXT record it prints at your DNS host. Give it a few minutes, then:</p>
            <Code>{"$ mailx domains verify yourapp.com"}</Code>
            <p>
              Then add DKIM and SPF in the dashboard so your mail is signed. <Link to="/guide/domains">Domains and DNS</Link>{" "}
              explains each record.
            </p>

            <h2 id="send">3. Send</h2>
            <Code>{`$ mailx send --from hi@yourapp.com --to you@example.com \\
    --subject "Hello" --text "It works."`}</Code>

            <h2 id="watch">4. Watch it land</h2>
            <Code>{"$ mailx logs --follow"}</Code>
            <p>
              Each email shows as queued, then delivered or bounced. Once delivery ends, MailX deletes the email itself
              and keeps the receipt.
            </p>
          </>
        ),
      },
    ],
  },
  {
    name: "Sending",
    docs: [
      {
        slug: "domains",
        title: "Domains and DNS",
        lead: "You can only send from a domain you've verified. It takes three DNS records.",
        body: () => (
          <>
            <h2 id="ownership">1. Ownership</h2>
            <p>
              <code>mailx domains add yourapp.com</code>, or Add domain in the dashboard, gives you a TXT record named{" "}
              <code>_mailx-verification.yourapp.com</code>. Add it at your DNS host, then run{" "}
              <code>mailx domains verify yourapp.com</code>. Some DNS hosts take a while to publish records; just
              verify again later.
            </p>
            <h2 id="dkim">2. DKIM</h2>
            <p>
              Once ownership is verified, open the domain in the <Link to="/domains">dashboard</Link>. MailX makes a
              signing key for it and shows a TXT record to add. With it in place, inboxes can tell your mail really
              came from you.
            </p>
            <h2 id="spf">3. SPF</h2>
            <p>The same page shows an SPF record that lists MailX as allowed to send for your domain.</p>
            <Note>
              <p>The dashboard checks DKIM and SPF for you, and shows each record as verified once it's found.</p>
            </Note>
          </>
        ),
      },
      {
        slug: "api",
        title: "Send from your code",
        lead: "One HTTP request sends an email. Use any language.",
        body: () => (
          <>
            <h2 id="key">Get a key</h2>
            <p>
              Create a key in the dashboard under <Link to="/api-keys">API keys</Link>. A key that only sends is enough.
              Keep it in an environment variable, not in your code.
            </p>
            <h2 id="request">Send an email</h2>
            <Code>{`$ curl "$MAILX_API_URL/v1/emails" \\
    -H "Authorization: Bearer $MAILX_API_KEY" \\
    -H "Content-Type: application/json" \\
    -H "Idempotency-Key: signup-ada-001" \\
    -d '{"from":"hi@yourapp.com","to":["ada@example.com"],"subject":"Your code","text":"482913"}'`}</Code>
            <p>
              A <code>202</code> means MailX has the email and will deliver it. Add <code>html</code> for an HTML body,
              and <code>cc</code>, <code>bcc</code> or <code>reply_to</code> when you need them.
            </p>
            <h2 id="fields">Attachments, headers, tags and unsubscribe</h2>
            <ul>
              <li>
                <b>Attachments (<code>attachments</code>):</b> up to 10 base64-encoded files (10 MB total decoded).
                Upload bytes directly; remote URLs are never fetched. Executable and script extensions are blocked.
                Add <code>content_id</code> to embed an inline image with <code>&lt;img src="cid:..."&gt;</code>.
                Attachments are deleted after delivery along with the body.
              </li>
              <li>
                <b>Custom headers (<code>headers</code>):</b> pass a JSON object of extra headers (for example{" "}
                <code>In-Reply-To</code> and <code>References</code> for threading). Headers MailX controls (such as{" "}
                <code>From</code>, <code>To</code>, <code>Subject</code>, <code>Date</code>, <code>Message-ID</code>,{" "}
                <code>DKIM-Signature</code> and <code>Content-Type</code>) are rejected.
              </li>
              <li>
                <b>Tags (<code>tags</code>):</b> attach up to 10 <code>{"{\"name\":\"env\",\"value\":\"prod\"}"}</code>{" "}
                labels. Tags appear on <code>GET /v1/emails/{"{id}"}</code>, in webhook payloads, and filter{" "}
                <code>GET /v1/emails?tag=env:prod</code>.
              </li>
              <li>
                <b>One-click unsubscribe (<code>unsubscribe</code>, <code>topic_id</code>):</b> broadcasts include
                RFC 8058 <code>List-Unsubscribe</code> and <code>List-Unsubscribe-Post</code> headers automatically.
                Transactional sends to a single recipient can opt in with <code>unsubscribe: true</code> (and an optional{" "}
                <code>unsubscribe_mailto</code> address you read yourself). Pass a <code>topic_id</code> from <code>/v1/topics</code> so contacts
                can opt out of one category (like newsletters) while still receiving others (like receipts).
              </li>
            </ul>
            <h2 id="test-mode">Test mode</h2>
            <p>
              Send to <code>delivered@test.mailx.dev</code>, <code>bounced@test.mailx.dev</code> or{" "}
              <code>complained@test.mailx.dev</code> to test your integration and webhooks without sending external
              mail. MailX records the matching event locally and never dials SMTP or suppresses test addresses.
            </p>
            <h2 id="retries">Safe retries</h2>
            <p>
              Send an <code>Idempotency-Key</code> header that's unique to the email. If your request times out and you
              retry with the same key, MailX won't send it twice.
            </p>
            <h2 id="rules">Rules to know</h2>
            <ul>
              <li>The From address must be on one of your verified domains.</li>
              <li>Everyone on one email must share a domain. Send separate emails otherwise.</li>
              <li>Addresses that bounced or reported spam are skipped.</li>
            </ul>
            <p>Every endpoint and field is in the <a href="/docs">API reference</a>.</p>
          </>
        ),
      },
      {
        slug: "smtp",
        title: "Send with SMTP",
        lead: "If your app or framework already sends mail over SMTP, point it at MailX.",
        body: () => (
          <>
            <ul>
              <li><b>Security:</b> TLS from the first byte (implicit TLS, sometimes called SSL).</li>
              <li><b>Username:</b> anything.</li>
              <li><b>Password:</b> an API key that can send.</li>
            </ul>
            <p>
              Mail sent this way goes through the same checks and the same delivery as the API, and shows up in your
              logs the same way.
            </p>
          </>
        ),
      },
    ],
  },
  {
    name: "After sending",
    docs: [
      {
        slug: "logs",
        title: "Logs and receipts",
        lead: "See what happened to every email, even after MailX deleted it.",
        body: () => (
          <>
            <Code>{"$ mailx logs\n$ mailx logs --follow"}</Code>
            <p>
              The first shows recent emails and their status. The second keeps watching and prints results as they
              come in. The same list is in the dashboard.
            </p>
            <h2 id="receipt">What a receipt keeps</h2>
            <p>
              Who it went to, each delivery attempt, and what the receiving server said. The subject, body,
              attachments and From line are deleted once delivery ends.
            </p>
            <p>Receipts are kept for 7 days.</p>
          </>
        ),
      },
      {
        slug: "webhooks",
        title: "Webhooks",
        lead: "MailX can call your server when something happens to an email.",
        body: () => (
          <>
            <h2 id="events">Events</h2>
            <ul>
              <li><code>email.queued</code>, <code>email.delivered</code>, <code>email.delivery_delayed</code></li>
              <li><code>email.bounced</code>, <code>email.complained</code>, <code>email.failed</code>, <code>email.suppressed</code>, <code>email.unsubscribed</code></li>
            </ul>
            <p>If an email was sent with <code>tags</code>, webhook payloads include them under <code>data.tags</code>.</p>
            <h2 id="verify">Check it's really MailX</h2>
            <p>
              Each request carries <code>MailX-Webhook-Timestamp</code> and <code>MailX-Webhook-Signature</code>. The
              signature is <code>v1=</code> followed by an HMAC-SHA256 of the timestamp, a dot and the raw body, keyed
              with your signing secret. Reject requests older than 5 minutes.
            </p>
            <Code label="Node.js">{`import crypto from "node:crypto";

function fromMailX(rawBody, headers, secret) {
  const ts = headers["mailx-webhook-timestamp"];
  const want = "v1=" + crypto.createHmac("sha256", secret)
    .update(ts + "." + rawBody).digest("hex");
  const got = headers["mailx-webhook-signature"] || "";
  const fresh = Math.abs(Date.now() / 1000 - Number(ts)) < 300;
  return fresh && got.length === want.length &&
    crypto.timingSafeEqual(Buffer.from(got), Buffer.from(want));
}`}</Code>
            <h2 id="retries">Retries</h2>
            <p>
              Answer with any <code>2xx</code>. If your server is down or answers <code>5xx</code>, <code>408</code> or{" "}
              <code>429</code>, MailX tries again, waiting longer each time, up to 8 attempts. Use{" "}
              <code>MailX-Event-Id</code> to skip events you've already handled.
            </p>
          </>
        ),
      },
    ],
  },
  {
    name: "Reference",
    docs: [
      {
        slug: "cli",
        title: "CLI commands",
        lead: "Everything mailx can do. Add --help to any command for its options.",
        body: () => (
          <>
            <table className="lp-table">
              <tbody>
                {[
                  ["mailx login", "Sign in with your browser. --no-browser prints the link; --with-key pastes a key."],
                  ["mailx logout", "Revoke the CLI key on the server and remove the saved file."],
                  ["mailx whoami", "Show where you're signed in."],
                  ["mailx balance", "Your balance and today's free emails."],
                  ["mailx send", "--from, --to (repeat for more), --cc, --bcc, --reply-to, --subject, --text, --html, --html-file, --attach (repeat), --header 'Name: Value', --tag 'name=value'."],
                  ["mailx logs", "Recent emails. --limit N, --follow."],
                  ["mailx domains list", "Your domains and their state."],
                  ["mailx domains add NAME", "Add a domain and print its TXT record."],
                  ["mailx domains verify NAME", "Check the domain's DNS now."],
                  ["mailx update", "Update to the latest version."],
                  ["mailx version", "Show the installed version."],
                ].map(([cmd, what]) => (
                  <tr key={cmd}><th scope="row"><code>{cmd}</code></th><td>{what}</td></tr>
                ))}
              </tbody>
            </table>
            <h2 id="env">Settings</h2>
            <p>
              <code>MAILX_API_KEY</code> and <code>MAILX_API_URL</code> override the saved key and server. Use them in CI,
              where there's no one to sign in.
            </p>
          </>
        ),
      },
    ],
  },
];

const ALL = GROUPS.flatMap((g) => g.docs);
const href = (slug: string) => (slug ? `/guide/${slug}` : "/guide");

/** Every docs page, in menu order, for build-time rendering and llms.txt. */
export const DOC_PAGES = ALL.map((d) => ({ path: href(d.slug), title: d.title, lead: d.lead }));

export function Docs({ path }: { path: string }) {
  const slug = path.replace(/^\/guide\/?/, "").replace(/\/$/, "");
  const i = Math.max(0, ALL.findIndex((d) => d.slug === slug));
  const doc = ALL[i];
  const prev = ALL[i - 1];
  const next = ALL[i + 1];
  const [menu, setMenu] = useState(false);

  useEffect(() => {
    document.title = `${doc.title} · MailX docs`;
    setMenu(false);
    if (!window.location.hash) window.scrollTo(0, 0);
  }, [doc]);

  return (
    <div className="landing">
      <Header />
      <div className="dx">
        <aside className="dx-side">
          <button className="dx-menu-btn" type="button" aria-expanded={menu} aria-controls="dx-nav" onClick={() => setMenu((m) => !m)}>
            <Icon icon={Menu01Icon} size={18} />
            <span>{doc.title}</span>
          </button>
          <nav id="dx-nav" className={menu ? "dx-nav is-open" : "dx-nav"} aria-label="Docs">
            {GROUPS.map((g) => (
              <div className="dx-group" key={g.name}>
                <p className="dx-group-name">{g.name}</p>
                <ul>
                  {g.docs.map((d) => (
                    <li key={d.slug}>
                      <Link to={href(d.slug)} className={d === doc ? "is-current" : undefined} aria-current={d === doc ? "page" : undefined}>
                        {d.title}
                      </Link>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
            <div className="dx-group">
              <p className="dx-group-name">More</p>
              <ul>
                <li><a href="/docs">API reference</a></li>
                <li><a href={`${REPO}/releases`} target="_blank" rel="noopener noreferrer">Releases</a></li>
              </ul>
            </div>
          </nav>
        </aside>

        <main className="dx-main">
          <article className="lp-prose dx-article">
            <h1>{doc.title}</h1>
            <p className="dx-lead">{doc.lead}</p>
            {doc.body()}
          </article>

          <nav className="dx-pager" aria-label="Next and previous pages">
            {prev ? (
              <Link to={href(prev.slug)} className="dx-pager-link">
                <small><Icon icon={ArrowLeft01Icon} size={14} /> Previous</small>
                <b>{prev.title}</b>
              </Link>
            ) : <span />}
            {next && (
              <Link to={href(next.slug)} className="dx-pager-link is-next">
                <small>Next <Icon icon={ArrowRight01Icon} size={14} /></small>
                <b>{next.title}</b>
              </Link>
            )}
          </nav>

          <p className="dx-help">
            Stuck, or found a mistake? <a href={`${REPO}/issues`} target="_blank" rel="noopener noreferrer">Open an issue on GitHub</a>.
          </p>
        </main>
      </div>
      <CtaFooter />
    </div>
  );
}
