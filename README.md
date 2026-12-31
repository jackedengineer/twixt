# Twixt

**One API for phone verification and transactional email.**

[![CI](https://github.com/jackedengineer/twixt/actions/workflows/ci.yml/badge.svg)](https://github.com/jackedengineer/twixt/actions/workflows/ci.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/jackedengineer/twixt)](go.mod)
[![Status](https://img.shields.io/badge/status-early%20development-orange)](CHANGELOG.md)

Twixt sits between your app and your users. Send a one-time code over SMS,
WhatsApp or email with automatic fallback, or send a transactional email,
through one small API with one key and one bill.

> **Status:** early development. The foundation (API keys, authentication,
> the error contract) is in place; verification and email are being built
> next. See the [roadmap](#roadmap) and the [changelog](CHANGELOG.md).

## Why

Adding phone login or a password-reset email should take minutes. In
practice it means choosing between providers with sprawling product
catalogues, registration paperwork before the first message, and delivery
reports that only say "failed".

Twixt is built around three ideas:

- **Verification is the product, not SMS.** You ask Twixt to verify a phone
  number. It generates the code, picks the channel, falls back if the first
  one does not deliver, enforces attempt limits and tells you the result.
- **Every message explains itself.** Each one has a timeline of what
  happened, what it cost and, if it failed, why and what to do about it.
- **Built for developers and their coding agents.** A small, consistent API;
  a test mode that never sends or charges; and errors that say what to do
  next.

## A quick look

```bash
curl https://api.twixt.jacked.dev/v1/whoami \
  -H "Authorization: Bearer sk_test_..."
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

Verify a phone number in two calls. In test mode nothing is sent and the
code is always `123456`:

```bash
curl https://api.twixt.jacked.dev/v1/verifications \
  -H "Authorization: Bearer sk_test_..." \
  -d '{"to": {"phone_number": "+919876543210"}}'
```

```bash
curl https://api.twixt.jacked.dev/v1/verifications/ver_.../check \
  -H "Authorization: Bearer sk_test_..." \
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
    "status": "verified",
    "verified_to": { "phone_number": "+919876543210" },
    "verified_channel": "sms"
  }
}
```

A wrong code is not an error: it is a `200` with `valid: false`, a `reason`
and `attempts_remaining`. The verification stays readable after it ends, and
its `attempts` list shows every message tried, on which channel, and why any
was skipped or failed.

Every failure, on every endpoint, has the same shape:

```json
{
  "error": {
    "type": "authentication_error",
    "code": "missing_api_key",
    "message": "No API key was provided.",
    "suggestion": "Send your key in the Authorization header: 'Authorization: Bearer sk_test_...'.",
    "doc_url": "https://twixt.jacked.dev/docs/errors/missing_api_key",
    "request_id": "req_xg3k82w5rmf5jr1f941n4svf"
  }
}
```

`code` is stable and safe to branch on. `suggestion` is written for whoever
is reading the response, person or agent. `request_id` also arrives as the
`Twixt-Request-Id` header on every response.

To be told when something happens, register a webhook endpoint:

```bash
curl localhost:8080/v1/webhook_endpoints \
  -H "Authorization: Bearer sk_test_..." \
  -d '{"url": "https://acme.example/webhooks/twixt", "events": ["verification.verified", "email.bounced"]}'
```

Each event is a `POST` carrying the object exactly as the API returned it at
that moment. Deliveries are signed as
[Standard Webhooks](https://www.standardwebhooks.com) describes, so any of
its libraries can verify them, and are retried for about three days. Every
event is also kept at `GET /v1/events`, with the outcome of each delivery,
whether or not an endpoint was listening.

The full contract is in [`api/openapi.yaml`](api/openapi.yaml).

## Roadmap

| | |
|---|---|
| ✅ | Secret keys in test and live modes, stored only as hashes |
| ✅ | Authentication and tenant isolation |
| ✅ | One error format with stable codes and suggestions |
| ✅ | Idempotency keys on every write |
| ✅ | Rate limits per project, with `RateLimit-*` headers on every response |
| ✅ | Fraud limits on verification: per recipient, and per end-user address when you send it |
| ✅ | Prepaid wallet on a double-entry ledger, with its rules enforced by the database |
| ✅ | An event for every state change, readable at `GET /v1/events` |
| ✅ | Verification API in test mode: codes, fallback, limits, full attempt history |
| ✅ | Test mode with fixed codes and magic recipients |
| ✅ | Live verifications by email: a random code, never stored, charged when sent |
| ⏳ | Live verifications over SMS and WhatsApp |
| ✅ | Email API in test mode: send, per-recipient events, bounce explanations |
| 🚧 | Live email: queued sending through Amazon SES, charged on acceptance, daily spend limit |
| ✅ | Sending domains: DNS records to publish, verified automatically; live email must come from one |
| ✅ | Delivery, bounce and complaint reports for live email, per recipient, and for emailed codes |
| ✅ | Suppression list: hard bounces and complaints are added automatically and refused afterwards |
| ✅ | Adding money in the dashboard through Razorpay, credited once and only when Razorpay confirms it; refunds |
| ✅ | Signed webhooks, retried for three days, with delivery status per event |
| ⏳ | Webhook replay, secret rotation and failure alerts |
| 🚧 | Dashboard: quickstart, messages with timelines, API keys, domains, suppressions, webhooks, wallet |
| ⏳ | CLI and SDKs |

✅ done · 🚧 in progress · ⏳ planned

## Run it locally

You need Go 1.27+ and Docker.

```bash
git clone https://github.com/jackedengineer/twixt.git && cd twixt
cp .env.example .env
make up        # start Postgres
make migrate   # create tables
make seed      # prints a test API key, once
make run       # API on :8080
make worker    # in a second terminal: sends queued email and codes, delivers webhooks
```

```bash
curl localhost:8080/v1/whoami -H "Authorization: Bearer sk_test_..."
```

To use the dashboard as well, with Node 24 and pnpm:

```bash
cd web && pnpm install && pnpm dev   # http://localhost:5173
```

Sign in with the development button. It opens the project `make seed`
created.

To try Google or GitHub sign-in locally, create an OAuth app with each
provider, register `http://localhost:8080/dashboard/auth/<provider>/callback`
as its callback URL, and put the client ID and secret in `.env` (see
[`.env.example`](.env.example)). A provider with no client ID is hidden.

To rehearse live sending locally, including the money, without sending
anything, set `TWIXT_EMAIL_PROVIDER=dev`, `TWIXT_EMAIL_PRICE=0.05` and
`TWIXT_VERIFY_EMAIL_PRICE=0.05` in `.env`, then fund the project's wallet:

```bash
go run ./cmd/twixt admin top-up <project_id> 100 first-payment
```

A new project may send live at once, within a small daily spend limit.
Setting `TWIXT_SIGNUP_CREDIT` and `TWIXT_SIGNUP_CREDIT_SLOTS` starts the
first accounts to sign up with money in the wallet.

Create a live key in the dashboard, add the domain you will send from
with `POST /v1/domains` and verify it (with the `dev` provider every
domain verifies at once), then send with the key. `make worker` hands
queued emails and verification codes to the provider. Because nothing is
really sent, and a live code is never logged or returned, a live
verification rehearsed this way cannot be completed; use test mode to
rehearse checking a code.

## How it is built

- **Go**, one static binary: `twixt api`, `twixt worker`, `twixt migrate`,
  `twixt seed`.
- **PostgreSQL** as the single source of truth. Queries are plain SQL in
  [`db/queries`](db/queries), compiled to typed Go by
  [sqlc](https://sqlc.dev). Migrations are embedded, so the binary migrates
  its own database.
- **Events are written with the change they describe**, in one transaction.
  A worker delivers them afterwards, so a webhook can never announce
  something that did not happen, or miss something that did.
- **OpenAPI first.** The contract is written before the handler.
- **Tested against a real database.** SQL, constraints and handlers are
  exercised together; there are no database mocks.

| Path | What lives there |
|---|---|
| [`api/openapi.yaml`](api/openapi.yaml) | The API contract |
| [`api/dashboard.yaml`](api/dashboard.yaml) | The private routes behind the web app |
| [`cmd/twixt`](cmd/twixt) | The binary and its subcommands |
| [`db/migrations`](db/migrations) | Schema, applied in order |
| [`db/queries`](db/queries) | SQL that becomes typed Go |
| [`internal/api`](internal/api) | Routes and handlers |
| [`web`](web) | The dashboard: React, TypeScript, Tailwind |
| [`site`](site) | The public site: landing page, guides and API reference |
| [`internal/auth`](internal/auth) | API-key authentication |
| [`internal/apikey`](internal/apikey) | Key format, generation and hashing |
| [`internal/billing`](internal/billing) | The checks before a live message may spend (suspension, daily limit, wallet hold), and suspending a project |
| [`internal/guard`](internal/guard) | The sending checks: suspends a project whose email bounces, is marked as spam, or carries codes nobody enters |
| [`internal/domain`](internal/domain) | Sending domains: registering, verifying and releasing them |
| [`internal/email`](internal/email) | Transactional email: send, validate, events, and the worker that delivers live email |
| [`internal/email/ses`](internal/email/ses) | Amazon SES: sending, registering domains, and reading delivery reports from a queue |
| [`internal/event`](internal/event) | Recording what happened, in the same transaction |
| [`internal/httpx`](internal/httpx) | Error shape, request IDs, shared middleware |
| [`internal/idempotency`](internal/idempotency) | Safe retries for write requests |
| [`internal/job`](internal/job) | Runs each of the worker's background jobs in a loop of its own |
| [`internal/ratelimit`](internal/ratelimit) | Token-bucket rate limits, held in memory |
| [`internal/sealed`](internal/sealed) | Encryption for the few secrets that must be read back |
| [`internal/ipaddr`](internal/ipaddr) | How an IP address is counted by limits |
| [`internal/ledger`](internal/ledger) | Wallet money movements: top up, reserve, settle, release, refund |
| [`internal/payment`](internal/payment) | Adding money through the payment provider, and refunding it |
| [`internal/razorpay`](internal/razorpay) | The few Razorpay API calls Twixt makes, and its webhook signatures |
| [`internal/verify`](internal/verify) | Verifications: create, check, resend, cancel, limits |
| [`internal/webhook`](internal/webhook) | Webhook endpoints, signing, delivery and retries |
| [`internal/session`](internal/session) | Dashboard sign-in: users and browser sessions |
| [`internal/oauth`](internal/oauth) | Google and GitHub sign-in: authorization code with PKCE |
| [`internal/store`](internal/store) | Generated database code |

## Develop

```bash
make check   # vet, lint and all tests
make e2e     # browser tests for the dashboard, against the real API
make gen     # regenerate internal/store after editing db/queries
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for conventions and the pull-request
process.

## Deploy

[DEPLOY.md](DEPLOY.md) is the runbook: what runs where, every setting, the
order to release in, how to check a release and how to roll one back.
[deploy/](deploy/README.md) is a complete deployment on one small AWS
server: the infrastructure as a template, and a workflow that deploys a
commit of `main` without dropping a request.

## Security

Please report vulnerabilities privately; see [SECURITY.md](SECURITY.md).

## License

A license has not been chosen yet. Until one is added, the code is published
for reading and feedback, and all rights are reserved.
