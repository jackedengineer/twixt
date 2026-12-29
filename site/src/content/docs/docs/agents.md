---
title: For coding agents
description: What an AI coding agent needs to integrate Twixt correctly, with a prompt to copy.
---

You are integrating Twixt, an HTTP API for one-time codes and transactional email. You can build and test the whole integration with a test key, without reading a message or spending money.

## Read the contract

| File | What it is |
|---|---|
| [`/openapi.yaml`](/openapi.yaml) | The OpenAPI 3.1 contract: every endpoint, field and example. It is the authority. |
| [`/llms.txt`](/llms.txt) | An index of these docs for language models. |
| [`/llms-full.txt`](/llms-full.txt) | Every page of these docs in one file. |
| Any page, with `.md` added | The page as Markdown: [`/docs/quickstart.md`](/docs/quickstart.md), [`/docs/errors/invalid_api_key.md`](/docs/errors/invalid_api_key.md). |

There is no official SDK or CLI. Call the API over HTTPS with the project's existing HTTP client. Do not install a package that claims to be a Twixt SDK.

## Prompt to copy

```text
Integrate Twixt for one-time code verification.

API: https://api.twixt.jacked.dev, JSON over HTTPS. There is no SDK; use the HTTP client this project already has.
Auth: "Authorization: Bearer <key>". Read the key from the TWIXT_API_KEY environment variable, on the server only. Never log it, hard-code it or send it to a browser.
Use a test key (sk_test_...). If the key starts with sk_live_, stop and ask me.

Flow:
1. POST /v1/verifications with {"to": {"phone_number": "+919876543210"}, "ip_address": "<the end user's IP>"}. Store the returned id on the server, tied to this user's session.
2. Read status in the response. "pending" means a code was sent. "blocked" and "failed" mean it was not; read reason.
3. POST /v1/verifications/{id}/check with {"code": "<digits the user typed>"} as a string.
4. The user is verified only if valid is true. A wrong code is HTTP 200 with valid false, a reason and attempts_remaining.
5. Take the proven address from verification.verified_to, never from the client.
6. To resend, repeat step 1 with a new Idempotency-Key. Do not offer it before resend_available_at.

Rules:
- Send an Idempotency-Key header (a UUID) on every POST. Reuse it for every retry of the same operation; an error response does not use it up.
- On an error, branch on error.code and do what error.suggestion says. Wait for Retry-After when it is present. Log error.request_id.
- Do not send fields that are not in the contract; unknown fields are rejected.

Test values: nothing is sent in test mode. The code is 123456 for a phone and 876543 for an email.
+910000000001: SMS is undeliverable. +910000000002: not on WhatsApp. +910000000003: blocked as suspected fraud.
undeliverable@twixt.test: bounces. complaint@twixt.test: marked as spam.
One recipient gets at most 10 messages an hour, in test mode too, so vary the numbers in automated tests.

Write tests for: the right code, a wrong code, five wrong codes, a blocked number, and a resend.
SMS and WhatsApp work in test mode only for now. Tell me this before suggesting we go live.
```

## Essential rules

1. **Use a test key.** `sk_test_` keys never send and never charge. Ask the user for one; keys are created in the dashboard, which needs a person to sign in. Confirm it with `GET /v1/whoami`: `mode` must be `test`.
2. **Check `valid`, not the HTTP status.** A wrong code is a `200`.
3. **Check `status` after creating.** A refused verification is a `201` with `status: "blocked"`.
4. **Trust `verified_to`.** With a phone number and an email, only one of them is proven.
5. **Follow `suggestion`.** Every error says what to do next. Branch on `code`; do not match on `message`.
6. **Use idempotency keys.** Use one key for each operation, reused only for retries. An error does not use up the key, so after fixing the cause retry with the same one. See [Idempotency](/docs/reference/limits/#idempotency).
7. **Verify webhook signatures** against the raw body, before parsing it. Copy a function from [Webhooks](/docs/guides/webhooks/#verify-the-signature).
8. **Do not promise live SMS or WhatsApp.** They do not exist yet. A project can send live email and emailed codes as soon as its wallet has money, within a small daily spend limit. Read `GET /v1/balance` before promising live sending: `live` must be `true` and `available` above zero. See [Going live](/docs/guides/going-live/).

## Test values

| Value | What happens |
|---|---|
| Code `123456` | Correct for a code sent to a phone |
| Code `876543` | Correct for a code sent to an email |
| `+910000000001` | SMS is undeliverable; the next channel is tried |
| `+910000000002` | Not on WhatsApp; that channel is skipped |
| `+910000000003` | Blocked as suspected fraud |
| `undeliverable@twixt.test` | Bounces |
| `complaint@twixt.test` | Delivered, then marked as spam |
| `fails.twixt.test` | A sending domain that fails verification |

These codes are for the default length of 6. [Test mode](/docs/guides/test-mode/) covers the rest.

## Confirm your work

```bash
curl https://api.twixt.jacked.dev/v1/whoami \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

```json
{
  "object": "identity",
  "project_id": "proj_xtgmmtcavmksxcszjthg3n24",
  "organization_id": "org_a5584rgq2gjc5q9hzw7g42s4",
  "key_id": "key_kh1n67jh4d65zax2ccg6v7es",
  "mode": "test"
}
```

To see everything your integration did, list the events: `GET /v1/events`. Filter by `object_id` for one verification or email.

## Pages

- [Quickstart](/docs/quickstart/)
- [Verification](/docs/guides/verification/)
- [Email](/docs/guides/email/)
- [Webhooks](/docs/guides/webhooks/)
- [Test mode](/docs/guides/test-mode/)
- [Errors](/docs/reference/errors/) and [every error code](/docs/errors/)
- [Limits and conventions](/docs/reference/limits/)
- [API reference](/docs/api/)
