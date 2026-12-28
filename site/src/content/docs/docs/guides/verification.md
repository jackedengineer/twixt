---
title: Verification
description: How to prove that someone controls a phone number or an email address, and what every status means.
---

A verification sends a one-time code to a person and checks what they type. You need two calls: [create a verification](#start-a-verification), then [check the code](#check-a-code). Twixt generates the code, picks the channel, falls back if a channel does not deliver, and limits guesses.

:::note
Live verifications send by email only. SMS and WhatsApp are simulated in test mode and cannot be sent in live mode yet. See [Going live](/docs/guides/going-live/).
:::

## Start a verification

```bash
curl https://api.twixt.jacked.dev/v1/verifications \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 6f1c2a9e-3b7d-4e0a-9c55-0d8e2b1f7a43" \
  -d '{
    "to": { "phone_number": "+919876543210", "email": "asha@example.com" },
    "channels": ["whatsapp", "sms", "email"],
    "ip_address": "203.0.113.24",
    "metadata": { "signup_id": "su_481" }
  }'
```

The response is `201` with the verification (shortened here; the [quickstart](/docs/quickstart/) shows a full one):

```json
{
  "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
  "object": "verification",
  "mode": "test",
  "status": "pending",
  "reason": null,
  "to": { "phone_number": "+919876543210", "email": "asha@example.com" },
  "channels": ["whatsapp", "sms", "email"],
  "checks": { "failed": 0, "remaining": 5 },
  "metadata": { "signup_id": "su_481" },
  "resend_available_at": "2026-12-24T09:30:31.204Z",
  "expires_at": "2026-12-24T09:40:00.911Z"
}
```

| Field | Required | Meaning |
|---|---|---|
| `to` | Yes | `phone_number` in E.164 format, `email`, or both. |
| `channels` | No | `sms`, `whatsapp` and `email`, in the order to try them. |
| `code_length` | No | 4 to 8 digits. Default 6. |
| `expires_in` | No | Seconds the code stays valid, 60 to 600. Default 600. |
| `ip_address` | No | The end user's IP address. Turns on the [per-address limit](#limits). |
| `metadata` | No | Up to 20 of your own key-value pairs, returned unchanged. |

A `201` does not always mean a code was sent. Read `status`: it can already be `blocked` or `failed`.

## Channels and fallback

Twixt tries `channels` in order and stops at the first one that takes the message. If you leave `channels` out, the order is `sms` for a phone number, then `email` if you gave one.

- `sms` and `whatsapp` need `to.phone_number`. `email` needs `to.email`.
- List each channel once. Every address in `to` must be used by at least one channel.

Every message tried, and every channel skipped, is listed in `attempts`, oldest first.

| Attempt status | Meaning |
|---|---|
| `queued` | Waiting to be sent. Live mode only. |
| `sent` | Accepted for delivery. |
| `delivered` | Delivered. |
| `undelivered` | Not delivered. `reason` says why. |
| `skipped` | The channel was passed over without sending. `reason` says why. |

| Attempt reason | Meaning |
|---|---|
| `undeliverable` | The message could not be delivered. |
| `bounced` | The email bounced for good. In live mode the address is now [suppressed](/docs/guides/email/#suppressions). |
| `bounced_temporarily` | The email bounced for now, for example because the mailbox is full. Live mode only. |
| `complained` | The email was delivered, then marked as spam. The address is now suppressed. Live mode only. |
| `recipient_suppressed` | The address is on your suppression list, so no code was sent and nothing was charged. Live mode only. |
| `recipient_not_on_channel` | The number is not on this channel, for example not on WhatsApp. |
| `channel_unavailable` | The channel cannot send in this mode. SMS and WhatsApp in live mode. |
| `verification_ended` | The verification ended before the message was sent. |
| `sender_not_verified` | The sending address was refused. |
| `rejected_by_provider` | The mail provider refused the message. |
| `provider_unavailable` | The mail provider could not be reached after several tries. |

New reasons may be added, so handle ones you do not know.

### What the email says

The code comes first in the subject, so people can read it from a notification. Your project's name follows it: `482917 is your Acme verification code`. The email comes from Twixt's own address and says it was sent for you.

Name the project after your app: select the pencil beside it in the dashboard. A new project is called "My first project" until you do, and its codes name no app. People report codes they don't recognize as spam, so do this before you go live. A name can be up to 40 characters and cannot contain a web address, an email address or a phone number.

### After a code is emailed

In live mode an emailed code starts as `queued`, then `sent`. When the recipient's mail server answers, the attempt changes again:

- **Delivered.** The attempt becomes `delivered`.
- **Bounced for good.** The attempt becomes `undelivered` with `bounced`, and the address is added to your suppression list. If no other message can still arrive, the verification becomes `failed` with `undeliverable`, so ask the user to check the address.
- **Bounced for now.** The attempt becomes `undelivered` with `bounced_temporarily`. The verification stays `pending` and the code still works, because an out-of-office reply is reported this way too.
- **Marked as spam.** The attempt stays `delivered` with the reason `complained`, and the address is suppressed. The code still works.

A bounce sends the `verification.bounced` webhook and a complaint sends `verification.complained`. A code that was sent is charged, whatever happens to it next.

### Suppressed addresses

In live mode Twixt does not send a code to an address on your [suppression list](/docs/guides/email/#suppressions). The request succeeds, and the email attempt is `skipped` with `recipient_suppressed`. If there is no other channel to use, the verification is `failed` with `undeliverable` straight away. Nothing is charged.

Someone who cannot receive a code may be unable to sign in. If they say the address works, find it with `GET /v1/suppressions?email=`, remove it, and start again. Test verifications ignore the list.

### Phone and email together

If you supply both, the code may reach the user by email. Then only the email is proven.

- After a successful check, read `verified_to`. It holds the one address that was proven. Never assume it was the phone number.
- To require proof of the phone number, leave `email` out.

## Check a code

```bash
curl https://api.twixt.jacked.dev/v1/verifications/ver_7k2m9q4x8r1t5w3y6z0b2c4d/check \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"code": "123456"}'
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
    "verified_to": { "phone_number": "+919876543210" },
    "verified_channel": "sms"
  }
}
```

Send the code as a string so leading zeros survive. Right or wrong, the response is `200`; branch on `valid`. When it is `false`, `reason` says why:

| Check reason | Meaning | What to do |
|---|---|---|
| `incorrect_code` | Wrong code. `attempts_remaining` guesses are left. | Let the user try again. |
| `attempts_exhausted` | Five wrong codes. The verification has failed. | Start a new verification. |
| `expired` | The code ran out of time. | Start a new verification. |
| `already_verified` | This verification already succeeded. | See below. |
| `canceled` | You canceled it. | Start a new verification. |
| `blocked` | Nothing was ever sent. | Read the verification's `reason`. |
| `failed` | No message could be delivered. | Read `attempts`, then try another address or channel. |

New reasons may be added. Treat any `valid: false` as not verified.

A correct code works once. If you may have lost the response to a check, retry it with the same `Idempotency-Key` to get the original answer instead of `already_verified`.

## Lifecycle

A verification starts as `pending` and ends once. Every other status is final.

| Status | `reason` | Meaning |
|---|---|---|
| `pending` | `null` | Waiting for the right code. |
| `verified` | `null` | The right code was entered. |
| `failed` | `attempts_exhausted` | Five wrong codes were entered. |
| `failed` | `undeliverable` | No channel could deliver a message. |
| `expired` | `ttl_elapsed` | `expires_in` passed without the right code. |
| `canceled` | `canceled_by_customer` | You canceled it. |
| `blocked` | `suspected_fraud` | Refused as suspected fraud. Nothing was sent. |
| `blocked` | `country_not_allowed` | The number's country is not on the project's allow-list. Nothing was sent. |

New reasons may be added.

A project sends only to the countries on its allow-list, which starts as India only. This applies in test mode too, and there is no API or dashboard setting for the list today.

Verifications are never deleted. Read one at any time with `GET /v1/verifications/{id}`, or list them with `GET /v1/verifications?status=failed`. Each ending also sends a [webhook event](/docs/guides/webhooks/#event-types).

## Resend a code

There are two ways to send the code again. Both send the same code, and neither extends `expires_at` or resets the guesses.

**Repeat the create request.** If the recipient already has a pending verification, Twixt returns that one with `200` instead of creating another. It sends the code again if `resend_available_at` has passed and the limits allow; otherwise it returns the verification without sending. This makes a "Send code" button safe to press twice.

- The recipient is matched by phone number, or by email when there is no phone number.
- The existing verification keeps its original addresses, channels and settings. To change them, cancel it first.
- If you use idempotency keys, send a new one. Reusing the old key replays the first response and sends nothing.

**Call resend.** Use this to choose a channel, or to get an error when a resend is not allowed:

```bash
curl https://api.twixt.jacked.dev/v1/verifications/ver_7k2m9q4x8r1t5w3y6z0b2c4d/resend \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"channel": "sms"}'
```

The response is `200` with the verification, including the new attempt (shortened here). Read that attempt: it is `skipped` if the channel could not be used.

```json
{
  "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
  "object": "verification",
  "status": "pending",
  "resend_available_at": "2026-12-24T09:31:05.310Z"
}
```

`channel` must be one of the verification's own `channels`. Leave it out to try them all in order. `resend_available_at` is when the next send is allowed, or `null` when no more are.

## Cancel

```bash
curl -X POST https://api.twixt.jacked.dev/v1/verifications/ver_7k2m9q4x8r1t5w3y6z0b2c4d/cancel \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

```json
{
  "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
  "object": "verification",
  "status": "canceled",
  "reason": "canceled_by_customer"
}
```

The response is the full verification, shortened here. The code stops working. Canceling twice succeeds; canceling a verification that ended another way returns `409 verification_not_pending`.

## Limits

These limits apply in test mode and live mode, counted separately.

| Limit | Value | What happens |
|---|---|---|
| Wrong codes | 5 per verification | The verification becomes `failed`. |
| Messages | 5 per verification | [`max_sends_reached`](/docs/errors/max_sends_reached/) |
| Time between messages | 30 seconds | [`resend_too_soon`](/docs/errors/resend_too_soon/), with `Retry-After` |
| Messages to one recipient | 10 an hour across the project | [`recipient_rate_limited`](/docs/errors/recipient_rate_limited/) |
| Verifications from one `ip_address` | 30 an hour in the project | [`ip_rate_limited`](/docs/errors/ip_rate_limited/) |

Messages that are not delivered count. Skipped channels do not. The errors in this table are returned with status `429`. When you repeat the create request for a pending verification, the message limits return the verification without sending instead of an error.

### Send the end user's IP address

Without `ip_address`, a script on one machine can request codes for number after number at your expense. With it, one address can start at most 30 verifications an hour.

- Send the address your server saw for the person asking, not your own server's or proxy's.
- Private, loopback and link-local addresses are accepted but not counted.
- An IPv6 address is counted by its /64.
- Twixt keeps only a hash of the address and never returns it.

## Metadata

Use `metadata` to tie a verification to your own records, for example `{"signup_id": "su_481"}`. It holds up to 20 pairs. Keys are 1 to 40 characters and values are strings of up to 500. It is returned on the verification and in its webhook events.
