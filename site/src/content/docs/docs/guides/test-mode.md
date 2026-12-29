---
title: Test mode
description: How test keys behave, and the numbers, addresses and domains that rehearse each outcome.
---

Build and test your whole integration with a `sk_test_` key. Nothing is sent, nothing is charged, and the code is always the same, so an automated test or a coding agent can finish the flow without reading a message.

## Test and live

The key decides the mode. The endpoints, fields and base URL are the same.

| | Test (`sk_test_`) | Live (`sk_live_`) |
|---|---|---|
| Messages | Simulated, never sent | Real |
| Cost | Always zero | Charged to the wallet |
| Verification channels | SMS, WhatsApp and email | Email only, for now |
| Codes | Fixed, see below | Random, never returned by the API |
| Sending an email from | Any address | A verified domain |
| Needs money in the wallet | No | [Yes](/docs/guides/going-live/) |

Verifications, emails, domains, suppressions, webhook endpoints, events and idempotency keys are separate in each mode. A live key cannot read what a test key created. The wallet is one for the whole project, and test mode never touches it.

## Test codes

| Sent to | Code (6 digits) | For another `code_length` |
|---|---|---|
| Phone, by SMS or WhatsApp | `123456` | The first `code_length` digits of `12345678` |
| Email | `876543` | The first `code_length` digits of `87654321` |

The code belongs to the address a message was sent to. If a verification has a phone number and an email and the SMS was delivered, only `123456` works, because no email was sent.

## Test recipients

Any other valid number or address is treated as delivered on the first channel.

| Recipient | What happens |
|---|---|
| `+910000000001` | SMS is undeliverable; the next channel is tried. |
| `+910000000002` | Not on WhatsApp; that channel is skipped. |
| `+910000000003` | Blocked as suspected fraud; nothing is sent. |
| `undeliverable@twixt.test` | Email bounces. |
| `complaint@twixt.test` | Email is delivered, then marked as spam. |

The two addresses work as recipients of `POST /v1/emails` too, and there the complaint shows as `email.complained`. Neither is added to your suppression list in test mode; [add one by hand](/docs/guides/email/#suppressions) to rehearse a refusal of `POST /v1/emails`. Test verifications ignore the list.

A phone number outside India is `blocked` with `country_not_allowed`, unless its country is on your project's allow-list.

## Test domains

A test key has its own domains, with placeholder DNS records. You do not need to publish anything.

| Domain | What happens on `POST /v1/domains/{id}/verify` |
|---|---|
| `fails.twixt.test` | Becomes `failed`. |
| Any other | Becomes `verified`. |

You do not need a domain to send test email.

## Rehearse a fallback

Send to a number whose SMS fails, with an email as the second channel:

```bash
curl https://api.twixt.jacked.dev/v1/verifications \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"to": {"phone_number": "+910000000001", "email": "asha@example.com"}}'
```

The response, shortened, shows the failed SMS and then the email:

```json
{
  "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
  "object": "verification",
  "status": "pending",
  "channels": ["sms", "email"],
  "attempts": [
    { "object": "verification_attempt", "channel": "sms", "status": "undelivered", "reason": "undeliverable" },
    { "object": "verification_attempt", "channel": "email", "status": "delivered", "reason": null }
  ]
}
```

The code went by email, so check `876543`:

```bash
curl https://api.twixt.jacked.dev/v1/verifications/ver_7k2m9q4x8r1t5w3y6z0b2c4d/check \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"code": "876543"}'
```

```json
{
  "object": "verification_check",
  "valid": true,
  "reason": null,
  "attempts_remaining": 0,
  "verification": {
    "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
    "object": "verification",
    "status": "verified",
    "verified_to": { "email": "asha@example.com" },
    "verified_channel": "email"
  }
}
```

Only the email is proven. The phone number is not in `verified_to`.

## More to rehearse

| To see | Do this |
|---|---|
| `failed` with `undeliverable` | Send to `+910000000001` with no email. |
| `failed` with `attempts_exhausted` | Check a wrong code five times. |
| `expired` | Create with `"expires_in": 60` and wait a minute. |
| `country_not_allowed` | Send to a valid number outside India. |

## Limits still apply

The [verification limits](/docs/guides/verification/#limits) and [rate limits](/docs/reference/limits/) are the same in test mode. One recipient gets at most 10 messages an hour, so a test suite that keeps using one number will start to get [`recipient_rate_limited`](/docs/errors/recipient_rate_limited/). Use several different valid numbers or addresses.

If a verification from an earlier test is still pending for the same recipient, creating another returns that one with `200`. Finish or cancel it at the end of each test.
