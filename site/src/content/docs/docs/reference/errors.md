---
title: Errors
description: The one error shape every endpoint returns, its fields and types, and the HTTP statuses.
---

Every response that is not `2xx` from the API has the same body. Branch on `code`, and follow `suggestion`.

```json
{
  "error": {
    "type": "invalid_request_error",
    "code": "invalid_phone_number",
    "message": "The phone number is not a valid number.",
    "param": "to.phone_number",
    "suggestion": "Send the number in E.164 format: a plus sign, the country code, then the number, for example +919876543210.",
    "doc_url": "https://twixt.jacked.dev/docs/errors/invalid_phone_number",
    "request_id": "req_xg3k82w5rmf5jr1f941n4svf"
  }
}
```

Every code has its own page under [/docs/errors/](/docs/errors/), with what it means and what to do. `doc_url` links to it.

The one exception to the shape is `GET /readyz`, a health check, which answers `503` with `{"status": "unavailable"}`.

## Fields

| Field | Always present | Meaning |
|---|---|---|
| `type` | Yes | The broad category. Use it for coarse handling. |
| `code` | Yes | The specific error. It is stable and never renamed, so branch on this. |
| `message` | Yes | What happened, for a person to read. The wording may change. |
| `param` | No | The request field at fault, such as `to.phone_number` or `to[0]`. For idempotency errors it is `Idempotency-Key`. |
| `suggestion` | No | What to do next, written for a person or a coding agent. |
| `doc_url` | Yes | The page about this code. |
| `request_id` | Yes | Identifies this request. Quote it when you contact support. |

`request_id` is also in the `Twixt-Request-Id` header of every response, including successful ones. Log it.

New codes may be added. When you meet one you do not know, fall back on `type` or the HTTP status.

## Types

| Type | Meaning |
|---|---|
| `invalid_request_error` | The request has something wrong in it. Fix it before sending again. |
| `authentication_error` | The API key is missing, invalid or revoked. |
| `permission_error` | The key is fine, but the project may not do this. |
| `payment_error` | The wallet does not cover the message. |
| `not_found_error` | No such object in this project and mode, or no such route. |
| `conflict_error` | The object's current state does not allow it, or a limit on how many you can have was reached. |
| `rate_limit_error` | Too many requests or messages, or today's spend limit was reached. |
| `idempotency_error` | A problem with how an `Idempotency-Key` was used. |
| `api_error` | Something went wrong on Twixt's side. |

## HTTP statuses

| Status | Meaning | Retry? |
|---|---|---|
| `400` | The request is not valid. | No. Fix it first. |
| `401` | The API key is missing, invalid or revoked. | No. Fix the key. |
| `402` | The wallet does not cover the message. | After money is added, with the same key. |
| `403` | Not allowed for this project or mode. | No. |
| `404` | No such object or route. | No. |
| `405` | The path does not support this method. | No. |
| `409` | A conflict. See the `code`. | Only for `idempotency_request_in_progress`. |
| `413` | The body is larger than 1 MB. | No. Send less. |
| `422` | The `Idempotency-Key` was used with a different request. | With a new key. |
| `429` | A rate or sending limit. | After `Retry-After`, when the header is present. |
| `500` | Something went wrong on Twixt's side. | Yes, with the same `Idempotency-Key`. |

An error never uses up an `Idempotency-Key`: once the cause is fixed, retry with the same one. See [when to use a new key](/docs/reference/limits/#when-to-use-a-new-key).

## Not errors

Two outcomes that look like failures are ordinary `2xx` responses, so check the body:

- **A wrong code** is `200` with `valid: false` and a `reason`. See [Check a code](/docs/guides/verification/#check-a-code).
- **A blocked verification** is `201` with `status: "blocked"` and a `reason`. See [Lifecycle](/docs/guides/verification/#lifecycle).

A bounced email is not an API error either. It appears in the email's `events` and as a [webhook](/docs/guides/webhooks/).
