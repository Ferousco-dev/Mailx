# v0.48 design: deliver and forget

Status: implemented 2026-12-12. Vision: `docs/vision.md`. Decisions: DEC-251..254.

## Goal

A message's content exists only while it is in flight. When its outcome is terminal (delivered, failed, bounced, suppressed) MailX deletes the content and keeps only a receipt.

## What is content, what is the receipt

| Kept until terminal, then deleted | Kept as the receipt (retention window) |
| --- | --- |
| Raw MIME and attachments on disk (`storage.FileStore`) | Message id, status, timestamps, envelope sender, Message-ID header |
| `messages.subject`, `messages.from_header` | Recipients and their status |
| | Delivery attempts: SMTP codes, enhanced status, bounded server reply |
| | Events |

## Flow

1. The worker commits the terminal outcome to PostgreSQL (unchanged).
2. `Pool.finishTerminal` acks the queue job, then calls `forget.Forgetter.Forget`. Every terminal path goes through it: success, permanent failure, retries exhausted, all recipients suppressed, and the reclaim/already-terminal paths.
3. `Forget` checks `database.MessageIsTerminal` and refuses anything still in flight. Then it deletes the disk content, then `MarkContentForgotten` clears subject and From header and sets `messages.content_purged_at`.
4. The `content-forget-sweep` component runs at startup and every 5 minutes. It forgets every terminal message with `content_purged_at IS NULL`, using the partial index `idx_messages_content_unforgotten` (migration 000036). This covers a crash between steps 1 and 3, a failed delete, and messages finished before v0.48 (forgotten on first boot).
5. Receipts are deleted by the existing hourly `retention-purge`. The self-hosted default window is now 30 days (was 90). Plan windows are unchanged (Free 7, Plus 30, Pro 90).

## Ordering and safety

- Terminal outcomes never revert, so the terminal check followed by the delete cannot race with delivery.
- Disk before database: a crash between them leaves a row the sweep finds again. The reverse order could mark content as gone while it is still on disk.
- A failed forget is reported and left to the sweep; it never undoes the ack.

## API

`GET /v1/emails/{id}` returns `html`/`text` only while the message is in flight. Every email resource has `content_deleted`; when true, `subject` is empty and `from` is the bare envelope sender address.

## Not in scope

- Broadcast, template and contact content (saved on purpose by the customer).
- Retry window length (5 attempts over about 2h35m). Content lives at most that long after queueing, plus queue wait.
- Proving which build a hosted server runs (RSK-051).
