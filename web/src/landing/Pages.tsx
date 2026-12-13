import { useEffect, type ReactNode } from "react";
import Link from "../components/Link";
import { CtaFooter, Header, REPO } from "./Landing";
import "../styles/landing.css";

/**
 * The public pages linked from the footer: a quickstart guide, the privacy
 * policy and the terms. Same header and footer as the landing page.
 * Every statement here must match the code (Ilana: architecture.md).
 */

const UPDATED = "13 December 2026";

function Page({ title, kicker, intro, children }: { title: string; kicker: string; intro: ReactNode; children: ReactNode }) {
  useEffect(() => {
    document.title = `${title} · MailX`;
    window.scrollTo(0, 0);
  }, [title]);
  return (
    <div className="landing">
      <Header />
      <main className="lp-page">
        <header className="lp-page-head">
          <p className="lp-kicker">{kicker}</p>
          <h1>{title}</h1>
          <div className="lp-page-intro">{intro}</div>
        </header>
        <div className="lp-prose">{children}</div>
      </main>
      <CtaFooter />
    </div>
  );
}

export function Privacy() {
  return (
    <Page
      kicker="Privacy"
      title="Privacy policy"
      intro={
        <>
          <p>MailX is built to keep as little as it can. This page says what we keep, why, and for how long.</p>
          <p className="lp-updated">Last updated {UPDATED}</p>
        </>
      }
    >
      <h2>The emails you send</h2>
      <p>
        We keep an email's content only while it's on its way. Once it's delivered, or fails for good, we delete the
        subject, the body, the attachments and the From line.
      </p>
      <p>
        What stays is a receipt: who it went to, each delivery attempt, the receiving server's reply and the final
        status. Receipts are deleted after 7 days on the Free plan and 30 days on pay as you go.
      </p>

      <h2>Your account</h2>
      <ul>
        <li>Your name and email address.</li>
        <li>Your password, stored only as a one-way hash. We can't read it.</li>
        <li>Your picture, if you upload one, or the link to your GitHub picture if you sign in with GitHub.</li>
        <li>Two-step sign-in settings, if you turn them on.</li>
      </ul>

      <h2>Your workspace</h2>
      <p>These stay until you delete them. They're your setup, not your mail.</p>
      <ul>
        <li>Domains and their DNS records.</li>
        <li>API keys, stored hashed. We show a key once, when you create it.</li>
        <li>Webhooks, templates, contacts and suppression lists (addresses that bounced or reported spam, so you stop mailing them).</li>
        <li>The people in your workspace and pending invites.</li>
      </ul>

      <h2>Payments</h2>
      <p>
        Top-ups are paid through Paystack. You enter your card on Paystack's page, never ours, so we don't see or store
        card numbers. We keep a record of each payment: the amount and the reference.
      </p>

      <h2>In your browser</h2>
      <p>
        We don't use cookies, ads or tracking scripts. The app keeps your sign-in in this tab's session storage, and a
        few settings (like a folded sidebar and which workspace is open) in local storage. Signing out ends your session
        on our side at once.
      </p>

      <h2>Keeping MailX safe</h2>
      <p>
        We use your IP address to limit how often anyone can try to sign in, sign up or reset a password. We don't sell
        or share your data with anyone for marketing.
      </p>

      <h2>Open source</h2>
      <p>
        The code is public, so you can read how deletion works for yourself on{" "}
        <a href={REPO} target="_blank" rel="noopener noreferrer">GitHub</a>.
      </p>

      <h2>Questions</h2>
      <p>
        For questions about this policy, <a href={`${REPO}/issues`} target="_blank" rel="noopener noreferrer">open an issue on GitHub</a>.
        Please don't include private details there.
      </p>
    </Page>
  );
}

export function Terms() {
  return (
    <Page
      kicker="Terms"
      title="Terms of service"
      intro={
        <>
          <p>The rules for using MailX, kept short. By creating an account, you agree to them.</p>
          <p className="lp-updated">Last updated {UPDATED}</p>
        </>
      }
    >
      <h2>Your account</h2>
      <p>
        Keep your password and API keys safe. You're responsible for what's sent with them. If a key leaks, revoke it
        in the dashboard; it stops working at once.
      </p>

      <h2>What you can send</h2>
      <p>Send email people expect from you: sign-in codes, receipts, password resets, updates they signed up for.</p>
      <ul>
        <li>Only send from domains you own and have verified.</li>
        <li>No spam, phishing, malware or mail that pretends to be someone else.</li>
        <li>Don't keep mailing addresses that bounced or reported you. MailX stops this for you with suppression lists.</li>
      </ul>
      <p>
        To protect delivery for everyone, we can pause sending on an account that bounces a lot, gets reported, or
        breaks these rules.
      </p>

      <h2>Plans and payment</h2>
      <ul>
        <li>Every account gets 500 free emails a day.</li>
        <li>Past that, emails come from a prepaid balance: $1 buys 1,000. Each recipient counts as one email.</li>
        <li>Top-ups start at $10. Your balance doesn't expire. When it runs out, you go back to 500 free a day.</li>
        <li>Daily limits apply: 500 a day on Free and up to 20,000 a day on pay as you go.</li>
      </ul>

      <h2>Your data</h2>
      <p>
        What we keep, and for how long, is in the <Link to="/privacy">privacy policy</Link>. Email content is deleted once
        delivery ends, so we can't send you a copy of a message later.
      </p>

      <h2>The software</h2>
      <p>
        MailX's code is open source under the{" "}
        <a href={`${REPO}/blob/main/LICENSE`} target="_blank" rel="noopener noreferrer">MIT License</a>. MailX is still
        being built and is provided as it is, without guarantees. We work to keep it running and your mail moving, but
        we can't promise it will never go down or that every email will arrive.
      </p>

      <h2>Changes</h2>
      <p>If we change these terms, we'll update this page and the date at the top.</p>
    </Page>
  );
}
