---
title: Webhooks
description: How to receive signed events on your server, verify them, and handle retries.
---

Register an HTTPS URL and Twixt sends it a signed `POST` each time something happens, such as a code being verified or an email bouncing.

## Create an endpoint

```bash
curl https://api.twixt.jacked.dev/v1/webhook_endpoints \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "url": "https://acme.example/webhooks/twixt",
    "events": ["verification.verified", "email.bounced"],
    "description": "Production signup service"
  }'
```

```json
{
  "id": "whe_3n7q1t5w9y2b6d0f4h8k2m6p",
  "object": "webhook_endpoint",
  "mode": "test",
  "url": "https://acme.example/webhooks/twixt",
  "events": ["verification.verified", "email.bounced"],
  "description": "Production signup service",
  "status": "enabled",
  "disabled_reason": null,
  "secret": "whsec_...",
  "created_at": "2026-12-24T09:30:00.120Z",
  "updated_at": "2026-12-24T09:30:00.120Z"
}
```

**Store `secret` now.** It is returned only by this request, and you need it to verify deliveries.

- `events` is a list of [event types](#event-types). Leave it out, or send `["*"]`, to receive all of them.
- The URL must use HTTPS and be publicly reachable, with no credentials or fragment. To receive events on your own machine, expose it through a tunnel.
- An endpoint belongs to the mode of the key that created it. A project can have up to 10 in each mode.
- An endpoint cannot be edited. Create a new one and delete the old one.

You can also create and delete endpoints in the dashboard.

## What you receive

```http
POST /webhooks/twixt HTTP/1.1
Content-Type: application/json
Webhook-Id: evt_8m3p7s1v5x9z2c6f0h4k8n2q
Webhook-Timestamp: 1798104670
Webhook-Signature: v1,g0hM9SsE+OTPJTGt/tmIKtSyZlE3uFJELVlNIOLJ1OE=
```

```json
{
  "id": "evt_8m3p7s1v5x9z2c6f0h4k8n2q",
  "object": "event",
  "type": "verification.verified",
  "mode": "test",
  "sequence": 2,
  "created_at": "2026-12-24T09:31:10.400Z",
  "data": {
    "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
    "object": "verification",
    "status": "verified",
    "verified_to": { "phone_number": "+919876543210" }
  }
}
```

`data` is the verification, email or domain exactly as the API returned it when the event occurred (shortened here). A verification code is never included.

| Header | Meaning |
|---|---|
| `Webhook-Id` | The event's `id`. The same on every retry. |
| `Webhook-Timestamp` | When this attempt was sent, in seconds since the Unix epoch. |
| `Webhook-Signature` | `v1,` followed by the signature in base64. |

Header names are case-insensitive.

## Verify the signature

Anyone can send a request to your URL, so verify every delivery before you trust it. Twixt follows the [Standard Webhooks](https://www.standardwebhooks.com) specification, so any of its libraries works with your endpoint's secret. To do it yourself:

1. Remove `whsec_` from the secret and decode the rest from base64. That is the key.
2. Join the `Webhook-Id`, the `Webhook-Timestamp` and the raw request body with a `.` between them.
3. Compute the HMAC-SHA256 of that with the key, and encode it in base64.
4. Compare it, in constant time, with the part of `Webhook-Signature` after `v1,`. The specification allows several signatures separated by spaces; accept a match with any.
5. Reject a timestamp more than five minutes from now.

Use the raw bytes you received. Parsing the JSON and encoding it again changes them, and the signature will not match.

### Node.js

```js
import { createHmac, timingSafeEqual } from "node:crypto";

// rawBody is a Buffer. headers is req.headers, whose names are lower case.
export function verifyWebhook(rawBody, headers, secret) {
  const id = headers["webhook-id"];
  const timestamp = headers["webhook-timestamp"];
  const signatures = headers["webhook-signature"];
  if (!id || !timestamp || !signatures) return false;

  const age = Math.abs(Date.now() / 1000 - Number(timestamp));
  if (!(age <= 300)) return false;

  const key = Buffer.from(secret.replace(/^whsec_/, ""), "base64");
  const expected = createHmac("sha256", key)
    .update(`${id}.${timestamp}.`)
    .update(rawBody)
    .digest();

  return signatures.split(" ").some((entry) => {
    const [version, value] = entry.split(",");
    if (version !== "v1" || !value) return false;
    const given = Buffer.from(value, "base64");
    return given.length === expected.length && timingSafeEqual(given, expected);
  });
}
```

### Python

```python
import base64
import hashlib
import hmac
import time


def verify_webhook(raw_body: bytes, headers, secret: str) -> bool:
    """headers must look names up without regard to case, as most frameworks do."""
    webhook_id = headers.get("Webhook-Id")
    timestamp = headers.get("Webhook-Timestamp")
    signatures = headers.get("Webhook-Signature")
    if not webhook_id or not timestamp or not signatures:
        return False

    try:
        age = abs(time.time() - int(timestamp))
    except ValueError:
        return False
    if age > 300:
        return False

    key = base64.b64decode(secret.removeprefix("whsec_"))
    signed = f"{webhook_id}.{timestamp}.".encode() + raw_body
    expected = base64.b64encode(hmac.new(key, signed, hashlib.sha256).digest())

    for entry in signatures.split(" "):
        version, _, value = entry.partition(",")
        if version == "v1" and hmac.compare_digest(value.encode(), expected):
            return True
    return False
```

### Go

```go
package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Verify reports whether a delivery was signed with secret in the last
// five minutes.
func Verify(rawBody []byte, h http.Header, secret string) bool {
	id, timestamp := h.Get("Webhook-Id"), h.Get("Webhook-Timestamp")
	sent, err := strconv.ParseInt(timestamp, 10, 64)
	if id == "" || err != nil || time.Since(time.Unix(sent, 0)).Abs() > 5*time.Minute {
		return false
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil || len(key) == 0 {
		return false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + timestamp + "."))
	mac.Write(rawBody)
	expected := mac.Sum(nil)

	for _, entry := range strings.Fields(h.Get("Webhook-Signature")) {
		version, value, _ := strings.Cut(entry, ",")
		given, err := base64.StdEncoding.DecodeString(value)
		if version == "v1" && err == nil && hmac.Equal(given, expected) {
			return true
		}
	}
	return false
}
```

Read the secret from your server's environment or secret store, not from code.

## Respond

- **Answer with any `2xx` within 10 seconds.** Do slow work after responding.
- **Ignore repeats.** The same event can arrive more than once. Remember each `Webhook-Id` you have handled.
- **Do not rely on order.** `sequence` counts up for each object. Ignore an event whose `sequence` is lower than one you have already handled for the same object.
- **Ignore types you do not know.** New ones may be added.

## Retries

Any other answer, a redirect, a timeout or a failed connection is retried, up to 10 attempts over about three days. Each delay gets up to 10% added at random.

| After attempt | Wait |
|---|---|
| 1 | 5 seconds |
| 2 | 5 minutes |
| 3 | 30 minutes |
| 4 | 2 hours |
| 5 | 5 hours |
| 6 | 10 hours |
| 7 | 14 hours |
| 8 | 20 hours |
| 9 | 24 hours |

After the tenth failure the delivery is `failed` and is not tried again. The endpoint stays enabled and keeps receiving other events.

Two things can make a delivery arrive later than the table says:

- **At most two requests are open to one endpoint at a time.** The rest wait their turn, so answer quickly if you receive many events.
- **An endpoint that times out or cannot be reached is sent nothing for 30 seconds.** Everything waiting for it is sent after that.

### What disables an endpoint

Only answering `410 Gone`. The endpoint becomes `disabled` with the `disabled_reason` `endpoint_returned_410`, and receives nothing more. It cannot be enabled again; create a new one.

## Find missed events

Every event is kept, whether or not an endpoint was listening. List them, or filter by `type` or by the `object_id` of one verification, email or domain:

```bash
curl "https://api.twixt.jacked.dev/v1/events?object_id=ver_7k2m9q4x8r1t5w3y6z0b2c4d" \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

```json
{
  "object": "list",
  "data": [
    {
      "id": "evt_8m3p7s1v5x9z2c6f0h4k8n2q",
      "object": "event",
      "type": "verification.canceled",
      "mode": "test",
      "sequence": 2,
      "created_at": "2026-12-24T09:31:10.400Z",
      "data": {
        "id": "ver_7k2m9q4x8r1t5w3y6z0b2c4d",
        "object": "verification",
        "status": "canceled",
        "reason": "canceled_by_customer"
      },
      "deliveries": [
        {
          "id": "whd_6r0t4w8y1b5d9f3h7k1m5p9s",
          "object": "webhook_delivery",
          "endpoint_id": "whe_3n7q1t5w9y2b6d0f4h8k2m6p",
          "status": "pending",
          "attempts": 1,
          "last_response_status": 503,
          "last_error": "http_503",
          "next_attempt_at": "2026-12-24T09:31:15.900Z",
          "completed_at": null,
          "created_at": "2026-12-24T09:31:10.900Z"
        }
      ]
    }
  ],
  "has_more": false
}
```

Each delivery is `pending`, `succeeded` or `failed`. When the latest attempt failed, `last_error` says why:

| `last_error` | Meaning |
|---|---|
| `http_<status>` | Your server answered with this status. |
| `timeout` | No answer within 10 seconds. |
| `connection_failed` | Twixt could not connect. |
| `blocked_address` | The host resolved to an address that is not public. |
| `endpoint_removed_or_disabled` | The endpoint was deleted or disabled before the delivery. |

Three things are not available yet: replaying a delivery, rotating a secret, and alerts about failing endpoints. To catch up after an outage, read `GET /v1/events`. To change a secret, create a second endpoint with the same URL, accept both secrets while you switch, then delete the first.

## Event types

| Type | Sent when |
|---|---|
| `verification.created` | A verification started. |
| `verification.verified` | The right code was entered. |
| `verification.failed` | Five wrong codes were entered, or no message could be delivered. |
| `verification.expired` | The code ran out of time. |
| `verification.canceled` | You canceled the verification. |
| `verification.blocked` | The verification was refused and nothing was sent. Sent instead of `verification.created`. |
| `verification.bounced` | A code sent by email bounced. The attempt's `reason` says whether for good. Live mode only. |
| `verification.complained` | A recipient marked an emailed code as spam. Live mode only. |
| `email.sent` | The mail provider accepted the email. |
| `email.delivered` | A recipient's mail server accepted the email. |
| `email.bounced` | A recipient's mail server refused the email. |
| `email.complained` | A recipient marked the email as spam. |
| `email.failed` | The email could not be sent. You were not charged. |
| `domain.verified` | A sending domain's DNS records were found. |
| `domain.failed` | A sending domain's records were not found in time, or were removed. |
| `balance.topped_up` | Money was added to the wallet online. Live mode only. |
| `balance.refunded` | Money left the wallet to be returned to you. Live mode only. |
| `balance.refund_reversed` | A refund did not go through, so its money is back in the wallet. Live mode only. |
| `balance.credited` | Twixt added credit to the wallet. Live mode only. |
| `project.suspended` | Live sending was stopped for the project. `data` is the balance, whose `suspension` says why. Live mode only. |
| `project.resumed` | Live sending was switched back on. Live mode only. |

With several recipients, `email.delivered`, `email.bounced` and `email.complained` are sent once for each. Match the event's `id` to an entry in `data.events` to see which recipient it is about.

An email's `events` list also contains `email.queued`. It is part of the timeline only and is not sent as a webhook.
