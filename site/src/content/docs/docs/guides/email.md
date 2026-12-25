---
title: Email
description: How to send transactional email, set up a sending domain, and handle bounces and complaints.
---

Send one transactional email with `POST /v1/emails` and follow what happened to each recipient. Twixt is for messages a person triggers and expects, such as a sign-in link or a receipt. Marketing email is not accepted.

## Send an email

```bash
curl https://api.twixt.jacked.dev/v1/emails \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 0b8f6a52-94c1-4f0e-8a37-2f6d1c9e7b10" \
  -d '{
    "from": "Acme <login@acme.example>",
    "to": "asha@example.com",
    "subject": "Your sign-in link",
    "text": "Open https://acme.example/in/abc to sign in.",
    "tags": ["sign_in"],
    "metadata": { "user_id": "u_92" }
  }'
```

The response is `201`. In test mode delivery is simulated at once:

```json
{
  "id": "em_5t8v2x6z9b3d7f1h4k8m2p6r",
  "object": "email",
  "mode": "test",
  "status": "delivered",
  "from": "\"Acme\" <login@acme.example>",
  "to": ["asha@example.com"],
  "cc": [],
  "bcc": [],
  "reply_to": [],
  "subject": "Your sign-in link",
  "cost": { "amount": "0.00", "currency": "INR" },
  "tags": ["sign_in"],
  "metadata": { "user_id": "u_92" },
  "events": [
    { "id": "evt_1a2b3c4d5e6f7g8h9j0k1m2n", "object": "email_event", "type": "email.queued", "recipient": null, "occurred_at": "2026-12-24T09:30:00.120Z" },
    { "id": "evt_2b3c4d5e6f7g8h9j0k1m2n3p", "object": "email_event", "type": "email.sent", "recipient": null, "occurred_at": "2026-12-24T09:30:00.121Z" },
    { "id": "evt_3c4d5e6f7g8h9j0k1m2n3p4q", "object": "email_event", "type": "email.delivered", "recipient": "asha@example.com", "occurred_at": "2026-12-24T09:30:00.122Z" }
  ],
  "created_at": "2026-12-24T09:30:00.120Z",
  "updated_at": "2026-12-24T09:30:00.120Z"
}
```

In live mode sending is asynchronous. The response has status `queued`; follow the email with [webhooks](/docs/guides/webhooks/) or `GET /v1/emails/{id}`. A temporary failure at the mail provider is retried for about twenty minutes before the email becomes `failed`.

### Fields

| Field | Required | Meaning |
|---|---|---|
| `from` | Yes | The sender, optionally with a display name. In live mode it must be on a [verified domain](#sending-domains). |
| `to` | Yes | One address or an array. Each may have a display name. |
| `cc`, `bcc` | No | One address or an array. |
| `reply_to` | No | One address or an array. |
| `subject` | Yes | One line, up to 998 characters. |
| `html`, `text` | At least one | The body. |
| `headers` | No | Up to 20 custom headers, each value up to 998 characters. Headers that Twixt sets or that have their own field are rejected. |
| `tags` | No | Up to 10 labels. Each is 1 to 50 letters, digits, hyphens or underscores. |
| `metadata` | No | Up to 20 of your own key-value pairs, returned unchanged. |

An email can have at most 50 recipients across `to`, `cc` and `bcc`. The whole request can be at most 1 MB. There is no field for attachments.

The body is not part of the email object. Read it with `GET /v1/emails/{id}/content`.

## Statuses

`status` is a summary. With several recipients it is the most severe outcome among them, in the order below. `events` holds what happened to each recipient.

| Status | Meaning |
|---|---|
| `queued` | Accepted by Twixt and waiting to be sent. |
| `sent` | Accepted by the mail provider. |
| `delivered` | Accepted by the recipient's mail server. |
| `bounced` | The recipient's mail server refused it. |
| `complained` | The recipient marked it as spam. |
| `failed` | It was never sent, and you were not charged. |

A `failed` email has an `email.failed` event with a `failure` object. Its `reason` is `sender_not_verified`, `rejected_by_provider` or `provider_unavailable`, and its `suggestion` says what to do. New reasons may be added.

## Sending domains

A live email must come from a domain you have verified, or a subdomain of one. With `acme.example` verified you can send from `login@acme.example` and `login@mail.acme.example`. Otherwise the request is refused with [`domain_not_verified`](/docs/errors/domain_not_verified/).

In test mode you can send from any address, and you can rehearse the steps below.

### 1. Add the domain

```bash
curl https://api.twixt.jacked.dev/v1/domains \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"name": "acme.example"}'
```

The response is `201` with the DNS records to publish. A test key returns placeholder records like these:

```json
{
  "id": "dom_5c9f2k7m1q4t8w3y6b0d2g5j",
  "object": "domain",
  "mode": "test",
  "name": "acme.example",
  "status": "pending",
  "dns_records": [
    { "type": "CNAME", "name": "twixttest1._domainkey.acme.example", "value": "twixttest1.dkim.twixt.test" },
    { "type": "CNAME", "name": "twixttest2._domainkey.acme.example", "value": "twixttest2.dkim.twixt.test" },
    { "type": "CNAME", "name": "twixttest3._domainkey.acme.example", "value": "twixttest3.dkim.twixt.test" }
  ],
  "verified_at": null,
  "created_at": "2026-12-24T10:00:00Z",
  "updated_at": "2026-12-24T10:00:00Z"
}
```

### 2. Publish the records

With a live key, add every record in `dns_records` at your DNS host, exactly as given. `name` is the full host name; some DNS hosts add your domain to the end themselves, so check the result.

### 3. Verify

Twixt checks pending domains about once a minute and records a `domain.verified` event when it finds the records. To check now:

```bash
curl -X POST https://api.twixt.jacked.dev/v1/domains/dom_5c9f2k7m1q4t8w3y6b0d2g5j/verify \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

The response is the domain with its current status (shortened here):

```json
{
  "id": "dom_5c9f2k7m1q4t8w3y6b0d2g5j",
  "object": "domain",
  "name": "acme.example",
  "status": "verified",
  "verified_at": "2026-12-24T10:12:00Z"
}
```

| Domain status | Meaning | What to do |
|---|---|---|
| `pending` | The records have not been found yet. | DNS changes can take minutes to hours. Wait and check again. |
| `verified` | Live email can be sent from it. | Keep the records published. |
| `failed` | The records were not found in time, or were removed. | Add the domain again. It restarts as `pending` with new records. |

A project can have up to 10 domains in each mode. A domain can belong to one project; if another has it, adding it returns [`domain_taken`](/docs/errors/domain_taken/).

## Bounces and complaints

A bounce adds an `email.bounced` event for that recipient:

```json
{
  "id": "evt_3c4d5e6f7g8h9j0k1m2n3p4q",
  "object": "email_event",
  "type": "email.bounced",
  "recipient": "undeliverable@twixt.test",
  "bounce": {
    "type": "permanent",
    "reason": "mailbox_not_found",
    "smtp_response": "550 5.1.1 user unknown",
    "suggestion": "The address does not exist. Ask the user to correct it, and do not send to it again."
  },
  "occurred_at": "2026-12-24T09:30:00.122Z"
}
```

| Bounce type | Reasons | What happens |
|---|---|---|
| `permanent` | `mailbox_not_found`, `rejected_by_recipient`, `suppressed_by_provider` | In live mode the address is added to your suppression list. |
| `transient` | `mailbox_full`, `message_too_large`, `content_rejected`, `temporary_failure` | Nothing is suppressed. Follow the `suggestion` before sending again. |

New reasons may be added.

When a recipient marks an email as spam, the email gains an `email.complained` event with a `complaint` object. In live mode the address is suppressed. Stop sending to it.

A live email is charged whether or not it bounces.

## Suppressions

A suppressed address cannot be emailed by the project. If any recipient is suppressed, the whole email is refused with [`recipient_suppressed`](/docs/errors/recipient_suppressed/): nothing is stored, sent or charged. In live mode [verification codes](/docs/guides/verification/#suppressed-addresses) are not sent to it either.

In live mode Twixt adds addresses by itself after a permanent bounce or a complaint, whether about an email or a verification code. Test mode does not, so add one by hand to rehearse the refusal:

```bash
curl https://api.twixt.jacked.dev/v1/suppressions \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{"email": "asha@example.com"}'
```

```json
{
  "id": "sup_8d2g5j9m3q7t1w4y6b0c2f5h",
  "object": "suppression",
  "mode": "test",
  "email": "asha@example.com",
  "reason": "manual",
  "email_id": null,
  "verification_id": null,
  "created_at": "2026-12-24T10:00:00Z"
}
```

`reason` is `hard_bounce`, `complaint` or `manual`. `email_id` or `verification_id` is what caused it; both are `null` when you added it.

- Find one address: `GET /v1/suppressions?email=asha@example.com`
- Remove one: `DELETE /v1/suppressions/{id}`

Remove a suppression only when you know the address works or its owner wants your email. Sending to addresses that bounce or complain harms delivery for all your mail.
