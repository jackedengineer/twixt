# Deploying Twixt

How to put Twixt into production and keep it there: what runs, what it
needs, the order to release in, how to check a release, and how to undo one.

This runbook names no hosting provider except where the code requires one
(Amazon SES for email). Anything that runs a container, a managed
PostgreSQL and a static site will do.

For a ready-made setup, [deploy/](deploy/README.md) runs all of it on one
small AWS server, with a template for the infrastructure and a workflow
that deploys a commit. It trades the managed database for a backup every
15 minutes; that page says what else it gives up.

## What runs

| Piece | What it is | Where it runs | Address (example) |
|---|---|---|---|
| API | `twixt api`, from the container image | Container host, behind a TLS load balancer | `https://api.twixt.jacked.dev` |
| Worker | `twixt worker`, same image | Container host, no inbound traffic | none |
| Database | PostgreSQL 17 | Managed database, private network | none |
| Dashboard | `web/dist`, static files | Static host | `https://app.twixt.jacked.dev` |
| Site and docs | `site/dist`, static files | Static host | `https://twixt.jacked.dev` |

- The API and the worker are the same image with a different command. Run
  at least one of each. More than one of either is safe: two workers
  never claim the same message.
- The dashboard and the API must share a parent domain, as
  `app.twixt.jacked.dev` and `api.twixt.jacked.dev` do. The sign-in cookie is not sent
  between unrelated domains.
- Nothing but the load balancer needs to reach the API, and nothing needs
  to reach the worker or the database from outside.

## Before the first deploy

### 1. Secrets

Generate two secrets and store them in a secrets manager, and a second
copy somewhere that does not share its fate (a password manager, offline).

```bash
openssl rand -base64 32   # TWIXT_SECRETS_KEYS
openssl rand -base64 48   # TWIXT_CODE_SECRET
```

| Secret | If it leaks | If it is lost |
|---|---|---|
| `TWIXT_SECRETS_KEYS` | Webhook signing secrets can be read by whoever also has the database. Rotate (below). | Stored webhook signing secrets are unrecoverable. Every customer must create their endpoints again. |
| `TWIXT_CODE_SECRET` | Live verification codes can be predicted. Replace it at once. | Pending live verifications can no longer be checked; new ones work. |
| `DATABASE_URL` | Everything. Change the database password. | Nothing, it can be re-issued. |
| Sign-in client secrets | Rotate them at the provider. | Re-issue them at the provider. |

Never put a secret in the image, in git, or in a build log.

### 2. Database

- PostgreSQL 17, reachable only from the API and worker.
- Automatic daily backups with point-in-time recovery switched on. Restore
  one to a scratch database before launch, to know that it works and how
  long it takes.
- A connection string that enforces TLS: `sslmode=require`, or
  `verify-full` with the provider's certificate authority. The API refuses
  to start in production without one.
- Size the pool so that every process together stays under the database's
  connection limit: add `pool_max_conns=10` to the string and multiply by
  the number of API and worker processes.
- Twixt stops a query after 10 seconds, stops waiting for a lock after 3,
  and ends a transaction left idle for 60, so a stuck request cannot keep
  a connection the rest need. To choose other limits, add
  `statement_timeout`, `lock_timeout` or
  `idle_in_transaction_session_timeout` to the string, such as
  `statement_timeout=5s`. They are sent when a connection opens: a pooler
  such as PgBouncer in front of the database must be set to accept them.

### 3. Email (Amazon SES)

Live email goes through Amazon SES. Use an AWS account that holds no SES
identities other than Twixt's own, because customers' sending domains are
created there as identities.

1. Move the SES account out of the sandbox (request production access).
2. Verify the domain that verification codes are sent from, and set
   `TWIXT_VERIFY_FROM` to an address on it.
3. Create a configuration set. Send its delivery, bounce and complaint
   events to an SNS topic, and subscribe an SQS queue to that topic.
   Without this a live email stops at `sent`.
4. Give the API and the worker a role (not long-lived keys) allowed to:

   | Service | Actions | Needed by |
   |---|---|---|
   | SES | `ses:SendEmail` | worker |
   | SES | `ses:CreateEmailIdentity`, `ses:GetEmailIdentity`, `ses:DeleteEmailIdentity` | API, worker |
   | SQS | `sqs:ReceiveMessage`, `sqs:DeleteMessage` on the events queue | worker |

To launch without live email, leave `TWIXT_EMAIL_PROVIDER` empty. Test
mode works fully without it.

### 4. Sign-in

Create an OAuth app at Google, GitHub, or both. The callback addresses are:

```
https://api.twixt.jacked.dev/dashboard/auth/google/callback
https://api.twixt.jacked.dev/dashboard/auth/github/callback
```

Each asks only for name and email. The API refuses to start in production
with no way to sign in.

### 5. A registry for the image

CI builds the image on every change and proves it can migrate, serve and
stop, but does not publish it. Pick a registry, then build and push with
the commit as the version:

```bash
docker build --platform linux/amd64 --build-arg VERSION="$(git rev-parse HEAD)" -t <registry>/twixt:"$(git rev-parse HEAD)" .
```

Deploy by that tag or by digest. Never deploy `latest`: a rollback needs
to name the build it returns to.

## Settings

The API and the worker read the same variables. Give both the same values.

| Variable | Production value |
|---|---|
| `TWIXT_ENV` | `production` |
| `DATABASE_URL` | The TLS connection string. Secret. |
| `TWIXT_HTTP_ADDR` | `:8080` (API only) |
| `TWIXT_PUBLIC_URL` | `https://api.twixt.jacked.dev` |
| `TWIXT_DASHBOARD_ORIGIN` | `https://app.twixt.jacked.dev` |
| `TWIXT_TRUSTED_PROXIES` | The number of your own proxies in front of the API: `1` behind one load balancer. A wrong value either rate-limits the load balancer as one caller or lets callers forge their address. |
| `TWIXT_SECRETS_KEYS` | Secret. |
| `TWIXT_GOOGLE_CLIENT_ID`, `TWIXT_GOOGLE_CLIENT_SECRET` | From the Google OAuth app. Secret. |
| `TWIXT_GITHUB_CLIENT_ID`, `TWIXT_GITHUB_CLIENT_SECRET` | From the GitHub OAuth app. Secret. |
| `TWIXT_RAZORPAY_KEY_ID`, `TWIXT_RAZORPAY_KEY_SECRET`, `TWIXT_RAZORPAY_WEBHOOK_SECRET` | From Razorpay, in live mode. All three or none; none switches adding money off. Secret. See [Payments](#payments). |
| `TWIXT_SIGNUP_CREDIT`, `TWIXT_SIGNUP_CREDIT_SLOTS` | Optional. The rupees each of the first accounts to sign up starts with, and how many accounts get it. Both or neither. Raising the second number later gives the credit to more new accounts, never to existing ones. |
| `TWIXT_OPERATORS` | Optional. The addresses, separated by commas, of the people who may use the dashboard's admin screens. They reach every project, so protect those mailboxes with two-factor sign-in. |
| `TWIXT_EMAIL_PROVIDER` | `ses`, or empty for no live email |
| `AWS_REGION` | The SES region |
| `TWIXT_EMAIL_PRICE` | Rupees per email recipient. No default, on purpose. |
| `TWIXT_VERIFY_EMAIL_PRICE` | Rupees per emailed code. No default. |
| `TWIXT_VERIFY_FROM` | Such as `Twixt <verify@twixt.jacked.dev>` |
| `TWIXT_CODE_SECRET` | Secret. |
| `TWIXT_SES_CONFIGURATION_SET` | The configuration set's name |
| `TWIXT_SES_EVENTS_QUEUE_URL` | The SQS queue's URL |
| `TWIXT_SES_SEND_RATE` | Optional. Your SES account's maximum send rate in emails a second, from the SES console's account dashboard. Defaults to 14. Raise it when SES raises your limit. |

A wrong or missing setting stops the process at start with a message that
names every problem at once. [.env.example](.env.example) explains each.

## Releasing

Always in this order. Each step is safe to repeat.

1. **Check `main` is green.** Every CI job passed on the commit.
2. **Build and push the image** for that commit.
3. **Migrate.** Run the new image once with the command `migrate`, with
   the production `DATABASE_URL`, and wait for it to exit 0.
4. **Roll out the API**, one instance at a time. The load balancer's
   health check is `GET /readyz`; an instance takes traffic only when it
   answers 200. Give instances 30 seconds to stop: on `SIGTERM` the API
   finishes requests in flight for up to 20 seconds.
5. **Roll out the worker.**
6. **Verify** (next section).
7. **Deploy the dashboard and the site** if they changed.

Migrate before the new code, never after: `/readyz` answers 503 until the
database has every schema change the build needs, so new code started too
early takes no traffic rather than failing requests.

### The dashboard

```bash
cd web && pnpm install --frozen-lockfile
```

```bash
VITE_API_URL=https://api.twixt.jacked.dev VITE_PUBLIC_API_URL=https://api.twixt.jacked.dev pnpm build
```

Publish `web/dist`. The build writes `_headers` (a strict content security
policy that allows only that API) and `_redirects` (every path serves the
app). The host must honour both files, or be configured to do the same.

### The site

```bash
cd site && pnpm install --frozen-lockfile
```

```bash
SITE_URL=https://twixt.jacked.dev PUBLIC_API_URL=https://api.twixt.jacked.dev PUBLIC_DASHBOARD_URL=https://app.twixt.jacked.dev pnpm build
```

```bash
SITE_RELEASE=1 pnpm check
```

Publish `site/dist`. The last command fails while the privacy policy and
terms are still drafts; [site/README.md](site/README.md) lists the five
values that complete them.

## Verifying a release

```bash
curl -s https://api.twixt.jacked.dev/healthz
```

The `version` in the answer must be the commit you deployed.

```bash
curl -s -o /dev/null -w "%{http_code}\n" https://api.twixt.jacked.dev/readyz
```

Must print `200`. Then, by hand:

1. Sign in to the dashboard and copy a test key from the quickstart.
2. Start a verification with that key to any phone number, and check it
   with the test code `123456`. It must come back `verified`.
3. Open the verification in the dashboard and see its timeline.
4. Look at the API and worker logs for errors. Each request logs one line:
   id, method, path, status and duration. They never contain keys, codes,
   bodies, phone numbers or email addresses; if one does, treat it as a
   security problem.

For a release that touches live sending, also send one live email to an
address you own from a funded project and watch it reach
`delivered`.

## Rolling back

Roll back when errors or latency rise after a release and the cause is
not obvious within a few minutes. Investigate afterwards.

1. **Redeploy the previous image tag**, API first, then worker.
2. Check `/healthz` shows the previous version and `/readyz` is 200.

Do not reverse the database. `twixt migrate` only moves forward, and the
previous build runs against the newer schema because every migration is
written to be compatible with the build before it:

- adding a table, a nullable column or a column with a default is safe;
- removing or renaming something takes two releases: first stop using it,
  then, in a later release, drop it.

A migration that breaks this rule must not be merged. If one has shipped
and the previous build cannot run, fix forward with a new release rather
than editing data by hand.

The dashboard and the site roll back by republishing the previous build.

## Operator tasks

Run these from the image, with the production settings.

| Task | Command |
|---|---|
| Stop a project's live sending | `twixt admin suspend <project_id>` |
| Switch a suspended project's live sending back on | `twixt admin resume <project_id>` |
| Set what a project may spend on live messages in a day | `twixt admin spend-limit <project_id> <rupees>` |
| Add money to a wallet | `twixt admin top-up <project_id> <rupees> <reference>` |
| Return money paid online | `twixt admin refund <top_up_id> <rupees>` |

All but `refund` are safe to repeat: suspending or resuming twice does nothing, and a
top-up with a reference already used is not applied again. Use the payment's own
reference so that a wallet credit can be traced to the money received.

A suspended project's live requests are refused with `project_suspended`,
at once and with no deploy. Its test mode, its wallet and its data are
untouched, and email it had already queued is still sent. `resume`
restores it.

### Projects that send badly

Nobody reviews a project before it sends live. Instead a new project may
spend five rupees a day, and the worker checks every project's recent live
sending twice a minute and suspends one whose email keeps bouncing, is
marked as spam, or carries codes almost nobody enters. The limits are
`DefaultRules` in [`internal/guard`](internal/guard/guard.go).

Each suspension logs an error with the message `sending needs attention`,
the project and the counts behind it. Read what the project sent before
resuming it: `resume` gives it a clean record. Raise a project's daily
limit with `spend-limit` once you know what it sends.

The people in `TWIXT_OPERATORS` can do all of this except refunds from the
dashboard's Admin screen, and give credit there. What they change is kept in
the `operator_actions` table, with who did it.

### Payments

Razorpay takes the money customers add in the dashboard. Its account may be
shared with other applications: Twixt acts only on orders it created.

**Switching it on.** In Razorpay's dashboard, in live mode:

1. Generate a key secret for Twixt alone. Do not regenerate one another
   application uses.
2. Add a webhook to `<TWIXT_PUBLIC_URL>/webhooks/razorpay` with a new random
   secret and these events: `payment.authorized`, `payment.captured`,
   `order.paid`, `refund.created`, `refund.processed`, `refund.failed`,
   `payment.dispute.created`.
3. Set the three `TWIXT_RAZORPAY_` settings and restart the API and the
   worker. The worker logs `"payments":true`.
4. Add the smallest amount yourself, then refund it.

**How a payment reaches the wallet.** Twixt asks Razorpay's API whether the
order was paid; nothing else credits a wallet. The browser and the webhook
only make it ask sooner. Without either, the worker asks on its own for
three days, so an outage delays money but does not lose it.

**Switching it off.** Unset the settings and restart. Payments already made
but not yet confirmed wait until the settings are back.

**Refunds.** `twixt admin refund` takes the money out of the wallet at once
and the worker sends it to Razorpay. It fails if the customer has spent it.
Each run is a new refund, so do not repeat one that worked. Always refund
this way: a refund made in Razorpay's own dashboard leaves the money in the
wallet, so Twixt suspends the project's live sending until someone looks.

**When a log line says `payment needs attention`,** its `problem` says what
happened:

| Problem | What to do |
|---|---|
| A payment does not match its top-up | Compare the payment in Razorpay with the `top_ups` row. Refund it there, or credit it with `admin top-up` and the payment's id as the reference |
| A refund was refused | The money is back in the wallet. The usual reason is too little balance in the Razorpay account; add some and refund again |
| A payment was refunded outside Twixt | The wallet still holds the money. Settle it with the customer, then `admin go-live` |
| A customer disputed a payment | Answer the dispute in Razorpay before its deadline. `admin go-live` when it is settled |

### Rotating `TWIXT_SECRETS_KEYS`

1. Generate a new key and put it first: `new,old`.
2. Restart the API, so that new endpoints are encrypted with the new key.
3. Restart the worker. On start it re-encrypts every stored secret with
   the first key and logs `webhook secrets sealed with the current key`
   with a count.
4. Restart the worker once more and check that it does not log that line:
   nothing is left under the old key.
5. Only then drop the old key. A secret still under a dropped key cannot
   be recovered.

### Rotating a sign-in client secret

Create the new secret at the provider, update the setting, restart the
API, then delete the old secret at the provider. Signed-in sessions are
unaffected.

## What to watch

| Signal | Where | Worry when |
|---|---|---|
| `/readyz` | Load balancer health check | Any instance fails it for more than a minute |
| 5xx responses | API log, `status` field | Any sustained rate; a 5xx is always Twixt's fault |
| Worker errors | Worker log, level `ERROR` | Repeating, or about the mail provider |
| Queue age | Emails stuck in `queued` | Older than a few minutes means the worker is down or blocked |
| Bounce and complaint rate | The mail provider's reputation dashboard | The provider's own warning thresholds |
| Database | Connections, storage, CPU | Connections near the limit; storage above 80% |

On the [single-server setup](deploy/README.md#alerts) alarms watch the
first two, the queue, the disks and the backups, and email you. Anywhere
else, put an alarm on the load balancer's 5xx count and on `/readyz`, and
ship the logs somewhere searchable: the API has no metrics endpoint.
[`deploy/host/watch.sh`](deploy/host/watch.sh) has the query for queue age.

Whatever checks `/readyz` must run outside the machines it checks. A server
cannot report its own death.

## Not automated yet

Each of these is done by hand today, and is a known gap rather than an
oversight:

- Rolling back the dashboard or the site (see [deploy/](deploy/README.md):
  it is a click in the host's console, not a command).
- Approving projects and adding money (operator commands above).
- Deleting a customer's data on request, and removing old messages. There
  is no retention job; the privacy policy says so.
- Watching the bounce and complaint rates, worker errors that repeat
  without holding up the queue, and response times. No alarm covers these.
