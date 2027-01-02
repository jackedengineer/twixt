# Changelog

Notable changes to Twixt, written for people who use the API. The format
follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions
follow [Semantic Versioning](https://semver.org/spec/v2.0.0.html). Until
1.0.0 the API may change between minor versions.

## [Unreleased]

### Changed

- A project no longer needs approval to send live. It can send email and
  emailed codes from the moment it is created, as soon as its wallet has
  money. A new project may spend ₹5 a day; write to Twixt to have that
  raised. `project_not_live` is no longer returned.
- `twixt admin go-live` is replaced by `twixt admin resume`, and
  `twixt admin spend-limit <project_id> <rupees>` sets a project's daily
  limit.

### Fixed

- A request sent with the key left as `sk_test_...` or `sk_live_...`, as
  the examples print it, is told that the key is a placeholder and where
  to get a real one. The code is still `invalid_api_key`.
- The dashboard's quickstart says which parts of each command to replace.
- Live verifications requested at the same moment in one project are all
  accepted. Some of them used to fail with a 500 after a delay.
- Sending live no longer gets slower as a project's history grows.
- A list filtered to something rare, such as `status=failed` on
  verifications or emails, or one `type` of event, no longer reads the
  project's whole history to answer. On a large project it took seconds.
- A burst of live messages is handed to the mail provider at the rate it
  accepts. Sent faster, some were refused and only tried again seconds
  later.
- A webhook endpoint that does not answer no longer delays verification
  codes, emails or other customers' webhooks. Twixt opens at most two
  requests to one endpoint at a time, and sends nothing for 30 seconds to
  one that timed out or could not be reached.
- A request that gets stuck in the database is stopped after a few seconds
  and answered with `internal_error`, which is safe to retry. It used to
  wait without limit, and a few of them could hold up every other request.
- An update to Twixt no longer sends a code, an email or a webhook a
  second time. The worker now finishes what it is in the middle of sending
  before it stops. It used to drop it, and the worker that took over sent
  it again. A webhook can still arrive twice after a crash, so keep
  ignoring repeats.
- Queued codes, emails, webhooks and delivery reports are worked through
  without a pause between batches, so a burst no longer waits its turn at
  50 a second.
- The quickstart in the dashboard works in live mode: it offers a live key
  and shows how to send a real code by email. It used to say that live
  sending was not available.
- A live verification with only a phone number is still refused with
  `live_mode_unavailable`, but the message now says to include `to.email`.

### Added

- Twixt suspends a project whose live email keeps reaching addresses that
  do not exist, is marked as spam, or carries codes almost nobody enters.
  Its live requests are refused with the new error `project_suspended`,
  `GET /v1/balance` has a `suspension` field that says why, and the new
  events `project.suspended` and `project.resumed` are sent to live
  endpoints. See "Suspension" in the going-live guide.
- Credit from Twixt, such as for a new account, appears in wallet
  transactions with the new type `credit` and sends the new event
  `balance.credited`.
- Add money to the wallet in the dashboard, by UPI, card or net banking.
  It is credited once Razorpay confirms the payment, even if you close the
  page.
- `twixt admin refund <top_up_id> <rupees>` returns unspent money to the way
  it was paid.
- Wallet transactions have the types `refund` and `refund_reversal`, and
  there are three new events: `balance.topped_up`, `balance.refunded` and
  `balance.refund_reversed`.
- Emailed codes say which app they are for: "482917 is your Acme
  verification code". The name is the project's, which you can now change
  in the dashboard. A project that was never named sends codes that name no
  app, as before.
- Every documentation page is also served as Markdown, for coding agents:
  add `.md` to its address (`/docs/quickstart.md`,
  `/docs/errors/invalid_api_key.md`), or ask for it with
  `Accept: text/markdown`. `llms.txt` now links to these files, and each
  page has a button to copy it as Markdown.
- The quickstart shows every request in curl, Node.js, Python and Go.
- The API reference groups endpoints by resource.
- `twixt admin suspend <project_id>` stops a project's live sending at
  once, without a deploy. Its live requests are refused with
  `project_suspended` until it is resumed; test mode is unaffected.
- A complete single-server deployment in `deploy/`: a CloudFormation
  template for the AWS side, a deploy script that migrates and then
  replaces the API one container at a time so no request is dropped,
  hourly database backups, and a workflow that deploys a commit of `main`
  with short-lived credentials. CI rehearses the whole deploy on every
  pull request. The site and the dashboard are published by
  Cloudflare Pages from `main`.
- Alerts for the single-server deployment. An email goes out within
  minutes when the API stops answering from outside, answers with a burst
  of `5xx`, or when the worker falls behind, backups stop, a disk fills or
  the machine fails, and again when it is over. The template now asks for
  the address to send them to.
- Alerts when too much email bounces or is reported as spam, well before
  the mail provider would pause sending for everyone.
- Rate limits. A project may make 20 requests a second in each mode, with
  bursts of 40. Every authenticated response carries `RateLimit-Limit`,
  `RateLimit-Remaining` and `RateLimit-Reset`; over the limit the answer is
  `429 rate_limit_exceeded` with `Retry-After`, and the request's
  `Idempotency-Key` is not used up.
- An address that keeps sending a missing or invalid key is refused for a
  short while. A key already working from that address is unaffected.
- Sign-in attempts are limited per address and dashboard requests per user.
- A container image, built with `make image`. One image runs the API, the
  worker and migrations; it is about 33 MB, has no shell and runs as an
  unprivileged user.
- A public site: a landing page, guides, an API reference generated from
  the contract, and a page for every error code, which is where each
  error's `doc_url` leads. For coding agents it serves `/llms.txt`,
  `/llms-full.txt` and the contract itself at `/openapi.yaml`.
- `DEPLOY.md`, a runbook for putting Twixt into production: settings,
  release order, verification, rollback and key rotation.
- A privacy policy and terms of service on the site. Both are marked as
  drafts until the operator's details are set, and a release build refuses
  to publish them as drafts.
- The dashboard builds for a static host: it emits its security headers
  (a content policy that allows scripts only from the app and connections
  only to the API) and refuses to build without the API's address.
- The dashboard works on a phone: the menu becomes a drawer, and wide
  tables scroll inside their cards instead of widening the page.
- Each dashboard screen names its browser tab, and a screen that fails
  shows a way out instead of a blank page.
- `/healthz` reports the `version` of the build that answered, and
  `twixt version` prints it.
- `ip_address` on `POST /v1/verifications`: the end user's address. One
  address can start at most 30 verifications an hour in a project; past
  that the request is refused with `ip_rate_limited`. Only a hash of the
  address is kept.
- A restore drill, `deploy/host/restore-drill.sh`: one command that restores
  the newest backup into a throwaway database, checks its age, schema, rows
  and ledger against the live one, and ends in PASS or FAIL. CI runs it on
  good and damaged backups.

### Changed

- Twixt is served from `twixt.jacked.dev`: the site there, the API at
  `api.twixt.jacked.dev` and the dashboard at `app.twixt.jacked.dev`. The
  docs, the contract and every error's `doc_url` now use those addresses.
- An error response no longer uses up an `Idempotency-Key`. Only a request
  that succeeded is remembered; after any `4xx` or `5xx` the same key runs
  the request afresh. Before, a refusal such as `insufficient_balance` was
  replayed for 24 hours, even after money was added.
- Reaching the limit of 10 webhook endpoints is now
  `409 conflict_error`, like the limits on domains and API keys. It was a
  `400`. The code, `webhook_endpoint_limit_reached`, is unchanged.
- Webhook signing secrets are encrypted before they are stored, with a key
  that is not in the database (`TWIXT_SECRETS_KEYS`). A copy of the
  database is no longer enough to forge deliveries. Existing secrets are
  encrypted when the worker starts, and keys can be rotated.
- `/readyz` answers 503 until the database has every schema change the
  build needs, so new code started before `twixt migrate` takes no traffic.
- In production the API refuses to start with a database connection that
  could fall back to plain text, or with no way to sign in to the dashboard.

### Fixed

- A live email price of zero is refused at startup. It used to be
  accepted, and free email skips the wallet check and the daily limit.
- Three error suggestions pointed at things that do not exist: a go-live
  step in the dashboard, a way to raise the daily spend limit yourself,
  and a retry that would have replayed the refusal. They now say what
  works.
- The API contract said live verifications were unavailable, left out
  responses that live requests can return, and omitted domains from the
  event payload. It now matches the server.
- Timestamps are always UTC and end in `Z`. A server running in another
  time zone returned them with its own offset, such as `+05:30`.
- The dashboard's quickstart no longer offers "Create a test key" for a
  moment to a project that already has one. Until it knows what the
  project has done, it shows a placeholder.
- A live verification code that bounces or is marked as spam now shows it
  on its attempt and sends `verification.bounced` or
  `verification.complained`. A permanent bounce or a complaint suppresses
  the address, and codes are no longer sent to suppressed addresses: the
  attempt is `skipped` with `recipient_suppressed` and costs nothing.
  Suppressions gain `verification_id`.

## [0.1.0] - 2026-12-24

The first tagged version. Test mode is complete for verification and
email. Live mode sends email and email verification codes; live SMS and
WhatsApp are not available yet.

### Added

- Dashboard: a Suppressions screen to see which addresses are blocked and
  why, look one up, add one by hand and remove one.
- `GET /v1/balance/transactions` lists money added to the wallet and each
  charge taken from it, newest first.
- Dashboard: a Wallet screen with the balance, today's spend against the
  daily limit, and wallet activity.
- Dashboard: a Domains screen to add a sending domain, copy its DNS
  records, check it and delete it.
- Delivery reports for live email. An email gains a `delivered`, `bounced`
  or `complained` event for each recipient when the recipient's mail
  server answers, and the matching webhook is sent. A bounce says whether
  it is `permanent` or `transient`, and why.
- Suppression list. An address that bounces permanently, or whose owner
  marks an email as spam, is suppressed for the project. `POST`, `GET` and
  `DELETE /v1/suppressions` manage the list by hand.
- Sending domains. `POST /v1/domains` returns the DNS records that prove
  you control a domain; `POST /v1/domains/{id}/verify` checks them, and
  Twixt also checks on its own. Also retrieve, list and delete. Events
  `domain.verified` and `domain.failed`.

- Live verifications by email. With a live key, `POST /v1/verifications`
  emails a random code to `to.email`. Each code sent is charged when the
  mail provider accepts it; one that is never sent costs nothing. SMS and
  WhatsApp are not available in live mode yet and appear in `attempts` as
  `skipped` with the reason `channel_unavailable`.
- The daily spend limit and `GET /v1/balance` now count verification
  messages as well as email.
- Live email. A project approved for live sending can send real email with
  a live key. The cost, per recipient, is held from the wallet when the
  email is queued, charged when the mail provider accepts it and returned
  if the email fails. `email.failed` says why an email was not sent.
- `GET /v1/balance`: what the wallet holds, what is reserved, today's live
  spend and the daily spend limit.
- A daily spend limit per project, 500 rupees by default. A message that
  would exceed it is refused with `daily_spend_limit_reached`.
- Emails have a `cost`.
- Errors `project_not_live`, `insufficient_balance` (type `payment_error`)
  and `daily_spend_limit_reached`.
- Verification API, in test mode: `POST /v1/verifications` sends a one-time
  code by SMS, WhatsApp or email with fallback between them, and
  `POST /v1/verifications/{id}/check` checks it. Also retrieve, list, resend
  and cancel.
  - A wrong code is a `200` with `valid: false`, not an error.
  - A finished verification stays readable; it is never deleted.
  - `verified_to` names the one address that was proven.
  - Every send, and every skipped channel, appears in `attempts` with a
    reason.
  - Limits on guesses, sends and messages per recipient are on by default,
    and a project sends only to its allowed countries.
- Email API, in test mode: `POST /v1/emails` sends a transactional email and
  returns the full object. Retrieve, list, and read the body from
  `GET /v1/emails/{id}/content`.
  - Each recipient has its own delivery events; a bounce carries its type,
    reason, SMTP response and a suggestion.
  - Headers that could spoof or break a message are rejected, as are line
    breaks in subjects and header values.
- Events: every state change of a verification or email is recorded and
  kept at `GET /v1/events`, with a snapshot of the object at that moment and
  a per-object `sequence`. Filter by `type` or `object_id`.
- Webhooks: register up to 10 endpoints per mode at
  `POST /v1/webhook_endpoints` and choose which event types each receives.
  - Deliveries are signed as the Standard Webhooks specification describes.
    The signing secret is shown once, when the endpoint is created.
  - A failed delivery is retried up to 10 times over about three days. Any
    non-2xx response is retried, 4xx included; `410 Gone` disables the
    endpoint.
  - Each event shows what became of its deliveries: status, attempts, the
    last response and when the next attempt is due.
  - Endpoint URLs must be HTTPS on a public address. Twixt never connects
    to a private or internal address and never follows redirects.
- `twixt worker`, which delivers webhooks and expires verifications that
  nobody asks about again.
- Web dashboard, for local development so far: a quickstart whose steps tick
  as your requests arrive, a list of verifications and emails with filters
  kept in the URL, a step-by-step timeline for each message with webhook
  delivery status, API key creation and revocation, and a webhooks screen
  for adding endpoints and watching recent deliveries. Light and dark
  themes follow the system setting.
- Sign in to the dashboard with Google or GitHub. Twixt reads only your name
  and verified email address. The same address at both providers is one
  account.
- Dashboard groundwork: browser sessions for people, kept separate from API
  keys, with API key creation and revocation.
- Test mode: fixed codes and magic recipients for rehearsing failures,
  documented in the API description. Live sending is not available yet.
- Request bodies are strict: an unknown or misspelled parameter is rejected
  with `parameter_unknown` instead of being ignored.
- Error types `permission_error` and `conflict_error`.

- Secret API keys in test and live modes (`sk_test_…`, `sk_live_…`).
- `GET /v1/whoami` to confirm a key works and see its project and mode.
- One error format for every failure, with a stable `code`, a `suggestion`
  for what to do next, a `doc_url` and a `request_id`.
- `Twixt-Request-Id` header on every response.
- `GET /healthz` and `GET /readyz` for liveness and readiness checks.
- `Idempotency-Key` header on every `POST`. A retry with the same key and
  body returns the original response with `Idempotent-Replayed: true`; a
  duplicate that arrives mid-flight gets `409`, and a key reused with a
  different body gets `422`. Keys are remembered for 24 hours.
### Changed

- An email to a suppressed address is refused with `recipient_suppressed`,
  in test and live mode. Nothing is stored, sent or charged.
- Live email must be sent from a verified domain, or a subdomain of one.
  Otherwise it is refused with `domain_not_verified`. Test mode still
  sends from any address.

### Fixed

- A live email or verification code could wait for a later pass of the
  worker when the API server's clock ran ahead of the database's.

[Unreleased]: https://github.com/jackedengineer/twixt/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/jackedengineer/twixt/releases/tag/v0.1.0
