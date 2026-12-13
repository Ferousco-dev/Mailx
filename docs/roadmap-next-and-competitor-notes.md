# Next Roadmap Items & Email Service Problem Study

This note documents four deferred capabilities (intentionally not built yet) and a concise study of recurring operational and product problems faced by developer email services (such as Resend, Postmark, and SendGrid) alongside how MailX handles each.

---

## 1. Deferred Features (Design Notes Only)

### 1.1 Receiving Emails into Customer Apps (Inbound Webhooks)
- **What:** Allow a customer to point an MX record for a subdomain (for example `inbound.app.com`) at MailX, receive SMTP mail, parse MIME headers/body/attachments, verify SPF/DKIM/DMARC on the incoming message, and deliver a signed webhook payload to the customer's app.
- **Why deferred:** Inbound mail introduces a distinct threat surface (unauthenticated public port-25 intake, MIME/zip bombs, malware scanning, large attachment storage/TTL, and backscatter loops). It needs its own isolated ingress worker and storage retention contract before shipping.
- **Planned MailX shape:** Separate inbound SMTP listener on a dedicated subdomain, strict size and MIME depth caps, short-lived encrypted object storage for raw/attachment bytes (matching MailX's privacy-by-deletion principle), and delivery through the existing signed webhook pipeline with SSRF protection.

### 1.2 Official SDKs (TypeScript/Node, Python, Go)
- **What:** Thin, zero-bloat client libraries generated or hand-maintained from `internal/api/docs/openapi.json` with built-in idempotency key helpers, webhook signature verification (`MailX-Webhook-Timestamp` + `MailX-Webhook-Signature`), and typed send/batch/broadcast/topic helpers.
- **Why deferred:** Wait for the v1 send/broadcast/topic schema to settle so SDK major versions do not churn immediately.
- **Planned MailX shape:** Start with TypeScript/Node (matching the largest developer audience), Python, and Go; keep dependencies minimal (standard `fetch` / `net/http`) and verify against the OpenAPI spec in CI.

### 1.3 DMARC Aggregate Report (`RUA`) Reading
- **What:** Provide a tenant-scoped `rua=mailto:...` address so inbox providers (Gmail, Yahoo, Microsoft) send daily gzipped/zipped XML DMARC aggregate reports to MailX; parse pass/fail alignment rates by source IP and surface spoofing or misconfigured third-party senders in the dashboard.
- **Why deferred:** Depends on the inbound mail intake pipeline (1.1) plus safe XML/archive parsing (defending against XML entity expansion and zip bombs).
- **Planned MailX shape:** Bounded decompression (strict output byte cap), `encoding/xml` parsing with external entities disabled, daily rollup table per domain, and alerts when SPF/DKIM alignment drops.

### 1.4 Pre-Send Spam & Deliverability Checks
- **What:** Optional API/dashboard dry-run check before sending a broadcast or template: checks DNS readiness (SPF/DKIM/DMARC), HTML-to-text ratio, broken links, missing unsubscribe link on broadcasts, suspicious URL shorteners, and optional local Rspamd/SpamAssassin scoring.
- **Why deferred:** Content scoring heuristics create false positives unless clearly separated from hard policy rejections; needs careful UX so transactional mail is never silently blocked.
- **Planned MailX shape:** Advisory endpoint (`POST /v1/emails/check` or broadcast preflight) returning structured warnings rather than silently altering or blocking messages, keeping fast-path `POST /v1/emails` latency low.

---

## 2. Problems Email Services Face & How MailX Handles Each

| Problem at Resend / similar services | Why it happens | How MailX handles it today | Remaining gap / next step |
|---|---|---|---|
| **Shared IP reputation poisoned by free-tier abuse** | Spammers sign up on free tiers, blast cold mail, and drag down deliverability for legitimate customers sharing the IP pool. | Strict verified-domain-only `From`, exact-match domain authorization, per-tenant queue caps, recipient rate limits, prepaid credits + daily cap (`429 daily_send_limit_reached`), email verification required for workspace/checkout, and automatic hard-bounce/complaint suppression. | Separate IP pools / warm-up tiers for high-volume vs new accounts (operational deployment). |
| **Broken or silent DKIM/SPF/DMARC setup** | Customers send before DNS propagates or keys rotate, causing silent spam-folder placement. | MailX never sends unsigned when an active DKIM key is expected (`503 dkim_signing_unavailable`), enforces exact-domain verification, verifies SPF/DMARC/BIMI records via API and dashboard, and signs `List-Unsubscribe`, `List-Unsubscribe-Post`, `In-Reply-To`, and `References`. | DMARC `RUA` report ingestion (1.3) to detect third-party misalignment continuously. |
| **Gmail/Yahoo bulk-sender rejections (RFC 8058)** | Since 2024, Gmail and Yahoo require one-click `List-Unsubscribe` + `List-Unsubscribe-Post` headers and fast opt-out honors for bulk mail. | Broadcasts automatically emit signed `List-Unsubscribe` + `List-Unsubscribe-Post: List-Unsubscribe=One-Click` headers; transactional sends can opt in. Clicking or one-click POST records `reason=unsubscribe` suppression (or per-topic opt-out) and emits `email.unsubscribed`. | Dashboard UI for managing subscription topics and viewing per-topic opt-out counts. |
| **Bulk campaigns starving transactional mail (OTPs, password resets)** | A 50k-recipient broadcast floods the same queue as login codes, delaying time-sensitive emails by minutes or hours. | Broadcast expansion runs asynchronously in bounded pages via a separate expander handing off to the same durable queue with per-tenant in-flight caps and fair per-domain delivery permits. | Dedicated priority lane / separate worker pool for transactional vs broadcast traffic at high scale. |
| **Webhook storms, duplicates, timeouts, and SSRF** | Slow customer endpoints exhaust worker threads; retries double-process orders; attackers point webhooks at cloud metadata IPs. | Durable outbox with exponential backoff (8 attempts), `MailX-Event-Id` for consumer deduplication, HMAC-SHA256 timestamped signatures, per-attempt cancellation safety on shutdown, and DNS-pinning SSRF protection blocking private/link-local IPs. | Automated webhook circuit-breaking + customer notification email when an endpoint fails continuously for days. |
| **Race conditions in retries, bounces, and suppressions** | Client retries double-send; async DSN hard bounces arrive after soft bounces; suppression created mid-flight gets ignored on retry. | `Idempotency-Key` with DB-backed claim/poll and fingerprint re-check; suppression re-checked immediately before every delivery attempt; async hard bounces evaluate suppression even after prior non-qualifying bounce events; advisory locks on schema migrations. | Keep concurrency tests on every single-use and billing path. |
| **Privacy / breach blast radius of stored email bodies** | Storing years of customer email bodies (OTPs, invoices, medical notices) makes the email provider a high-value breach target. | MailX deletes subject, body, attachments, and `From` header once a message reaches a terminal state, keeping only the delivery receipt (7-day retention). | Envelope/receipt redaction controls for regulated tenants and customer-managed encryption keys. |
| **Developer testing friction (accidentally emailing real users or spamming staging)** | Developers either skip webhook testing or send fake bounces to real domains, hurting sender reputation. | Local test mode (`delivered@test.mailx.dev`, `bounced@test.mailx.dev`, `complained@test.mailx.dev`) intercepts before SMTP/DNS and generates real durable events and webhook deliveries without leaving the server or suppressing test addresses. | Official SDK test helpers (1.2). |
| **Opaque limits and silent drops on batch sends** | Providers drop malformed batch items silently or mismatch rate-limit burst to batch size. | `POST /v1/emails/batch` returns per-item results in request order (one failure never blocks siblings), supports per-item `idempotency_key`, and aligns default key burst (100) with the 100-item batch cap. | SDK batch pagination helper (1.2). |
