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
- Developer CLI stage 1: `mailx send`, `logs --follow`, `domains`, `balance`.
- Free plan and pay as you go: 500 free emails a day, then $1 per 1,000 from a prepaid balance.
- CLI stage 2: `mailx login` opens the browser; nobody copies a key.
- Web app sign in, sign up, GitHub sign-in and the CLI approval page (`web/`). Logout ends the session at once.
- Forgot password, required email confirmation, three-step onboarding (workspace, domain, test key and test email) and the dashboard: overview, emails, domains, API keys, plan and billing.

Now
- The MailX logo (from the founder, made to animate).

Next
1. Serve `web/dist` from the Go server, so production needs one process.
2. One-click DNS setup at common providers (Cloudflare first).
3. Auto top-up, replacing the old monthly renewal code.
4. Dashboard webhooks and team pages; `mailx keys` commands.
5. New-account warm-up, so new senders can't burn shared IPs.
6. Stress test (v0.49), then deploy.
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

Your first top-up unlocks pay as you go, and you keep it even when the balance is empty. Free has no broadcasts because bulk mail is where spam comes from. Automatic top-up is coming next.

## What we will not claim

- That we store nothing. Account settings, domains, API keys, suppression lists, saved templates and contacts stay until you delete them. That is your configuration, not your mail.
- That open source alone proves what our hosted server runs. Publishing which exact build is live is planned.

## The hard part

A generous free plan attracts spammers, and spam gets a provider blocked. Verified domains, limits that grow with trust, and automatic pauses for senders who bounce or get reported protect delivery for everyone.
