---
title: Limits and conventions
description: Rate limits, idempotency keys, pagination, timestamps, money and IDs.
---

These rules are the same on every `/v1` endpoint.

## Rate limits

A project may make 20 requests a second in each mode, with bursts of up to 40. Test and live are counted separately, and all of a project's keys share the limit.

Every authenticated response says where you stand:

| Header | Meaning |
|---|---|
| `RateLimit-Limit` | The most requests that can be made at once. |
| `RateLimit-Remaining` | How many can be made right now. |
| `RateLimit-Reset` | Seconds until the full allowance is back. |

Over the limit, the response is `429` [`rate_limit_exceeded`](/docs/errors/rate_limit_exceeded/) with a `Retry-After` header in seconds. Nothing was done, and the request's `Idempotency-Key` is not used up. Wait, then retry with the same key.

An IP address that sends many requests with a missing or invalid key is refused for a short while with the same error. A key that is already working from that address keeps working.

Other limits have their own errors:

| Limit | Value |
|---|---|
| Request body | 1 MB |
| Verification messages, codes and starts | See [verification limits](/docs/guides/verification/#limits) |
| Recipients of one email | 50 |
| Sending domains | 10 in each mode |
| Webhook endpoints | 10 in each mode |
| Active API keys | 20 in each mode |
| Live spend | `daily_spend_limit` in `GET /v1/balance` |

## Idempotency

A network failure can leave you unsure whether a request ran. Send an `Idempotency-Key` header with a `POST`, and you can retry it without doing the work twice.

```bash
curl https://api.twixt.jacked.dev/v1/verifications \
  -H "Authorization: Bearer $TWIXT_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: 6f1c2a9e-3b7d-4e0a-9c55-0d8e2b1f7a43" \
  -d '{"to": {"phone_number": "+919876543210"}}'
```

If you send that again with the same key, you get the first response back, marked as a replay:

```http
HTTP/1.1 201 Created
Idempotent-Replayed: true
```

Generate one key for each operation and send the same key on every retry of it. A key is 1 to 255 printable ASCII characters, without spaces. A UUID is ideal. Every `POST` accepts one.

| Situation | Response |
|---|---|
| First request | Runs. If it succeeds, its response is stored for 24 hours. |
| Same key, same request | The stored response, with the header `Idempotent-Replayed: true`. Nothing runs twice. |
| Same key while the first is still running | `409` [`idempotency_request_in_progress`](/docs/errors/idempotency_request_in_progress/), with `Retry-After` |
| Same key, different request, after a success | `422` [`idempotency_key_reused`](/docs/errors/idempotency_key_reused/) |
| Same key after an error | Runs again. Error responses, `4xx` and `5xx`, are not stored. |

- "Same request" means the same path and exactly the same body, byte for byte. Keep the encoded body and resend it, rather than building it again.
- Keys are scoped to a project and to test or live mode.

### What a 409 means

`409` has more than one cause, so read the `code`:

| Code | Meaning | What to do |
|---|---|---|
| `idempotency_request_in_progress` | Your first request is still running. | Wait for `Retry-After`, then retry with the same key. |
| `verification_not_pending` | The verification has already ended. | Read it, or start a new one. |
| `domain_taken` | Another project has the domain. | Use a subdomain, or delete it from the other project. |
| `domain_limit_reached` | The project has 10 domains in this mode. | Delete one. |
| `webhook_endpoint_limit_reached` | The project has 10 webhook endpoints in this mode. | Delete one. |

### When to use a new key

Use a new key for a new operation, and only then. The usual case is a user asking for their code again: that is a new request, not a retry of the first.

An error never uses up a key. An error means nothing was done, so after any `4xx` or `5xx` you can put right whatever it named, or wait, and send the request again with the same key. For example:

- after `insufficient_balance`, once money has been added
- after `resend_too_soon`, `recipient_rate_limited` or `daily_spend_limit_reached`, once you have waited
- after a `400`, with the body corrected

A job queue that retries with its original key therefore does the right thing without special handling.

## Pagination

Lists are newest first.

| Parameter | Meaning |
|---|---|
| `limit` | How many to return, 1 to 100. Default 20. |
| `starting_after` | The `id` of the last item on the previous page. |

```bash
curl "https://api.twixt.jacked.dev/v1/verifications?limit=2&starting_after=ver_7k2m9q4x8r1t5w3y6z0b2c4d" \
  -H "Authorization: Bearer $TWIXT_API_KEY"
```

```json
{
  "object": "list",
  "data": [],
  "has_more": false
}
```

While `has_more` is `true`, pass the last item's `id` as `starting_after` to get the next page.

`GET /v1/domains` and `GET /v1/webhook_endpoints` return everything at once and take neither parameter.

## Requests

- Send your key as `Authorization: Bearer sk_test_...`.
- Bodies are JSON, with `Content-Type: application/json` and names in snake_case.
- A field the endpoint does not know is refused with [`parameter_unknown`](/docs/errors/parameter_unknown/), so a typo never passes silently.

## Responses

- Every resource has an `object` field that names its type.
- Every response has a `Twixt-Request-Id` header.
- New event types, `reason` values and error codes may be added. Do not fail on one you do not know.

## Timestamps

Timestamps are RFC 3339 strings in UTC, ending in `Z`, such as `2026-12-24T09:30:01.204Z`. The number of fractional digits varies, so use a date parser. Fields that end in `_at` are `null` when the thing has not happened.

`Webhook-Timestamp` is different: it is seconds since the Unix epoch.

The daily spend limit resets at midnight India time, not UTC.

## Money

```json
{ "amount": "125.00", "currency": "INR" }
```

`amount` is a decimal string of rupees with at least two decimal places. It can have more, because amounts can be fractions of a paisa. Use a decimal type, never a float. `currency` is always `INR`.

## IDs

An ID is a prefix that names the kind of object, an underscore, and random letters and digits. Store it as a string and do not parse it.

| Prefix | Object |
|---|---|
| `ver_` | Verification |
| `att_` | Verification attempt |
| `em_` | Email |
| `evt_` | Event |
| `dom_` | Sending domain |
| `sup_` | Suppression |
| `whe_` | Webhook endpoint |
| `whd_` | Webhook delivery |
| `ltxn_` | Wallet transaction |
| `tup_` | Money added to the wallet online |
| `rfd_` | Refund of money added online |
| `proj_` | Project |
| `org_` | Organization |
| `key_` | API key |
| `req_` | Request |

An object can be read only with a key for the project and mode that created it. Any other key gets a `404`.
