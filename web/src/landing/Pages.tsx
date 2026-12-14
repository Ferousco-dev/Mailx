import { useEffect, type ReactNode } from "react";
import Link from "../components/Link";
import { CtaFooter, Header, REPO } from "./Landing";
import "../styles/landing.css";

/**
 * The public pages linked from the footer: a quickstart guide, the privacy
 * policy and the terms. Same header and footer as the landing page.
 * Every statement here must match the code (Ilana: architecture.md).
 */

const UPDATED = "14 December 2026";

export function Page({ title, kicker, intro, children }: { title: string; kicker: string; intro: ReactNode; children: ReactNode }) {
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
        What stays is a receipt: who it went to, each delivery attempt, the receiving server's reply, the final status
        and any tags you added. Receipts are deleted after 7 days on the Free plan and 30 days on pay as you go.
      </p>

      <h2>People you send to</h2>
      <ul>
        <li>
          Opens and clicks are recorded only if you turn tracking on for an email. We note which recipient opened it or
          which link they clicked. We don't record their IP address or device. These records are deleted with the
          receipt.
        </li>
        <li>
          When someone unsubscribes, we keep their address so you stop mailing them: on your suppression list, or on a
          topic's list if they left just that topic. It stays until you remove it.
        </li>
        <li>Addresses that bounce for good or report spam also go on your suppression list.</li>
      </ul>

      <h2>Your account</h2>
      <ul>
        <li>Your name and email address.</li>
        <li>Your password, stored only as a one-way hash. We can't read it.</li>
        <li>Your picture, if you upload one, or the link to your picture if you sign in with GitHub or Google.</li>
        <li>
          Two-step sign-in, if you turn it on. The authenticator key is stored encrypted and backup codes are stored
          hashed. The QR code is drawn in your browser and your backup codes are saved to your device, not sent anywhere
          else.
        </li>
      </ul>

      <h2>Your workspace</h2>
      <p>These stay until you delete them. They're your setup, not your mail.</p>
      <ul>
        <li>Domains and their DNS records.</li>
        <li>API keys, stored hashed. We show a key once, when you create it.</li>
        <li>Webhooks and their signing secrets (stored encrypted), templates, contacts, topics and suppression lists.</li>
        <li>The people in your workspace and pending invites. Everyone in a workspace can see its emails and settings.</li>
      </ul>
      <p>
        Webhooks send event details, like recipient addresses and delivery status, to the address you choose. What
        happens there is up to you.
      </p>

      <h2>Payments</h2>
      <p>
        Top-ups are paid through Paystack. You enter your card on Paystack's page, never ours, so we never see your
        card number. Paystack gives us a card token that can be charged again. We store it encrypted, along with the
        email you paid with, and use it only if you turn on automatic top-up.
      </p>
      <p>We keep a record of each payment and each automatic charge: the amount, the date and the reference.</p>

      <h2>Emails we send you</h2>
      <p>
        We email you to confirm your address, reset your password, invite you to a workspace, and tell you about
        payments, including every automatic top-up. We don't send marketing email.
      </p>

      <h2>In your browser</h2>
      <p>
        We don't use cookies, ads or tracking scripts. The app keeps your sign-in in this tab's session storage, and a
        few settings (like a folded sidebar and which workspace is open) in local storage. Signing out ends your session
        on our side at once.
      </p>

      <h2>Keeping MailX safe</h2>
      <p>
        We use your IP address to limit how often anyone can try to sign in, sign up or reset a password. We don't store
        it with your account. We don't sell or share your data with anyone for marketing.
      </p>

      <h2>Deleting your account</h2>
      <p>
        You can delete your account in Settings. You have 30 days to change your mind. After that we delete your
        account, and any workspace only you were in, with everything in it. We keep a one-way hash of your email
        address so it can't be used to sign up again. The hash can't be turned back into the address.
      </p>

      <h2>Services we use</h2>
      <ul>
        <li>Paystack, for payments.</li>
        <li>GitHub or Google, only if you choose to sign in with them.</li>
      </ul>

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

      <h2>Your team</h2>
      <p>
        Owners invite people, remove them, and manage keys and billing. Members can send and see everything in the
        workspace. Owners are responsible for who they let in.
      </p>

      <h2>What you can send</h2>
      <p>Send email people expect from you: sign-in codes, receipts, password resets, updates they signed up for.</p>
      <ul>
        <li>Only send from domains you own and have verified.</li>
        <li>Only email people you have a right to email.</li>
        <li>No spam, phishing, malware or mail that pretends to be someone else.</li>
        <li>
          Respect unsubscribes. Don't add someone back to a list they left unless they ask. MailX stops mail to
          addresses that bounced, reported you or unsubscribed.
        </li>
        <li>Turn on open and click tracking only where you're allowed to.</li>
        <li>Point webhooks only at servers you control.</li>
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
        <li>During our first month, paid top-ups aren't open yet and every account is on Free.</li>
      </ul>

      <h2>Automatic top-up</h2>
      <p>
        Automatic top-up is optional and off until an owner turns it on. When it's on, you let us charge your saved card
        the amount you chose whenever your balance falls below the level you set, up to your limit for any 30 days.
      </p>
      <ul>
        <li>We email the owners after every charge.</li>
        <li>If a charge fails, we turn automatic top-up off and tell you.</li>
        <li>You can change it or turn it off at any time in Plan and billing.</li>
      </ul>

      <h2>Your data</h2>
      <p>
        What we keep, and for how long, is in the <Link to="/privacy">privacy policy</Link>. Email content is deleted once
        delivery ends, so we can't send you a copy of a message later.
      </p>

      <h2>Closing your account</h2>
      <p>
        You can delete your account in Settings and undo it within 30 days. After that it's gone for good, and the same
        email address can't be used to sign up again. If you own a workspace that has other people in it, remove them first.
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
