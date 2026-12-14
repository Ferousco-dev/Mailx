# MailX vision

MailX is email delivery for developers that is built on trust.

## The promise

We deliver your email and then delete it. MailX keeps a message's content only while it is on its way. Once it is delivered, or fails for good, the body, attachments, subject and From header are gone. What stays is a short receipt: who it went to, each attempt, the receiving server's reply and the final status. Receipts are deleted too, after 30 days by default.

The code is open, so anyone can read how this works.

## Who it is for

Solo developers and small SaaS teams sending email from their own app: sign-in codes, password resets, receipts. People who would rather work in a terminal than a dashboard.

## What we are building toward

1. **Deliver and forget.** Content is deleted the moment delivery ends. (v0.48, built.)
2. **A developer CLI.** `mailx login`, `mailx domains add`, `mailx keys create`, `mailx send`, `mailx logs --follow`. The browser is used once, to sign in.
3. **A full-screen terminal app and agent access.** An MCP server so AI agents can send mail, check delivery and set up domains.

## Roadmap

Kept current with every change. Detail lives in `.ilana/milestones.md`.

Done
- Deliver and forget: content deleted once delivery ends.
- Developer CLI stage 1 & 2: `mailx login` (browser device flow), `mailx logout` (server key revocation), `mailx send` (`--attach`, `--header`, `--tag`), `logs --follow`, `domains`, `balance`, one-line installer, and `mailx update`.
- Free plan and pay as you go: 500 free emails a day, then $1 per 1,000 from a prepaid balance.
- Web app sign in, sign up, GitHub sign-in, CLI approval, onboarding, Settings (including 30-day self-service account deletion), Metrics, and dashboard Emails view with tag filter and attachment metadata.
- Public landing page at `/`, Privacy/Terms, pre-rendered docs at `/guide/<page>` (`llms.txt`), and developer API reference at `/docs`.
- Deep bug audit fixes across delivery, worker lease heartbeats, queue resilience, broadcasts, webhooks, GDPR, auth/MFA, migrations, and error redaction.
- Core email sending features: RFC 8058 one-click unsubscribe headers, working unsubscribe page + `email.unsubscribed` webhook, base64 attachments (up to 10 files / 10 MB, dangerous types blocked, deleted after delivery), inline `cid:` images, custom headers (`In-Reply-To`/`References` allowed), tags (API, filtering, webhooks, dashboard), `@test.mailx.dev` local test mode, and subscription topics (`/v1/topics`).
- Dashboard Webhooks (add, event picker, signing secret shown once, new secret, recent deliveries, delete), Topics (create, delete, unsubscribe list, resubscribe) pages, and Team inside Settings (blurred with "Upgrade to pay as you go" on Free, which allows one member); owners change things, members see them. Landing "send from your code" section with the same request in 8 languages (standard library only, no SDK), and a blog at `/blog`.
- Two-step setup shows a QR code (drawn in the page) with the key to copy below it; backup codes download as a text file once the first code is accepted.
- Automatic top-up (optional, off by default) on Plan and billing, shown once a card is saved.
- Empty pages (Emails, Domains, API keys, Webhooks, Topics) show the lifelike MailX logo with one object per page, drawn in the same materials.

Now
- Test month: free plan only; paid plans show "Coming soon". A trust section comes after the test month, from real results.
- Animating the logo (the founder's design is in; it is drawn so its parts can move).

Next
1. Serve `web/dist` from the Go server, so production needs one process.
2. One-click DNS setup at common providers (Cloudflare first).
3. `mailx keys` commands.
4. New-account warm-up, so new senders can't burn shared IPs.
5. Deferred developer platform items (`docs/roadmap-next-and-competitor-notes.md`): inbound email webhooks, official SDKs, DMARC aggregate report (`RUA`) reading, and pre-send spam checks.
6. Stress test (v0.49), then deploy, with Cloudflare in front of the API (see "Deployment plan").
7. Full-screen terminal app and an MCP server for agents.

## Plans

You pay for what you send, nothing more. Every account gets the same promise.

Everyone gets 500 free emails a day. Past that, each email costs from a prepaid balance: $1 buys 1,000. An email to three people counts as three. Top up from $10. The balance never expires, and when it runs out you fall back to the free 500 a day, so your mail never just stops.

| | Free | Pay as you go |
|---|---|---|
| Free emails | 500 a day | 500 a day |
| More emails | no | $1 per 1,000 |
| Daily limit | 500 | 20,000 |
| Domains | 2 | no limit |
| Team | just you | 10 people |
| Log kept | 7 days | 30 days |
| API, SMTP, CLI | yes | yes |
| Webhooks | 1 endpoint | no limit |
| Broadcasts | no | yes |

Your first top-up unlocks pay as you go, and you keep it even when the balance is empty. Free has no broadcasts because bulk mail is where spam comes from. Automatic top-up is optional and off until you turn it on: pick a low balance, how much to add, and the most to spend in 30 days. We email you after every charge and turn it off if a card is declined.

## Deployment plan

The Go server (API, queue workers, SMTP) runs on a server we control that allows outbound port 25, with PostgreSQL and Redis. It cannot run on Cloudflare Workers: Workers block port 25, can't listen for SMTP, and don't run background workers.

Cloudflare sits in front of it for DNS and protection:

- **DNS on Cloudflare.** Our own domain's records live there. This is also the first provider for one-click DNS setup.
- **Proxy the API and dashboard** (orange cloud) for DDoS protection, TLS at the edge and caching of the static web app. TLS mode "Full (strict)" with a Cloudflare origin certificate on our server.
- **Mail hostnames stay DNS only** (grey cloud): the MX host and the SMTP submission host. Cloudflare's proxy only carries web traffic, and mail servers must reach ours directly.
- **Real visitor IPs:** set `MAILX_TRUSTED_PROXY_CIDRS` to Cloudflare's published IP ranges, so sign-in and tracking rate limits see each visitor, not Cloudflare. Keep the list current when Cloudflare changes it.
- **No way around it:** the server's firewall accepts web traffic (443) only from Cloudflare's ranges, so nobody can skip the protection by hitting the server's IP.
- **Later:** the web app can move to Cloudflare Pages, with the API behind it.

## What we will not claim

- That we store nothing. Account settings, domains, API keys, suppression lists, saved templates and contacts stay until you delete them. That is your configuration, not your mail.
- That open source alone proves what our hosted server runs. Publishing which exact build is live is planned.

## The hard part

A generous free plan attracts spammers, and spam gets a provider blocked. Verified domains, limits that grow with trust, and automatic pauses for senders who bounce or get reported protect delivery for everyone.
