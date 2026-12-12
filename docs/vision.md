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

## Plans

Two plans: Free and Pro. Free is generous on a verified domain. Pro raises limits, adds more domains, team members and longer receipt history. Every plan gets the same promise.

## What we will not claim

- That we store nothing. Account settings, domains, API keys, suppression lists, saved templates and contacts stay until you delete them. That is your configuration, not your mail.
- That open source alone proves what our hosted server runs. Publishing which exact build is live is planned.

## The hard part

A generous free plan attracts spammers, and spam gets a provider blocked. Verified domains, limits that grow with trust, and automatic pauses for senders who bounce or get reported protect delivery for everyone.
