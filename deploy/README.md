# Twixt on one server

A complete production deployment that fits on one small machine: the API,
the worker, PostgreSQL and a TLS proxy run as containers on a single AWS
instance. It is the cheapest setup that is still safe to put customers on.

[DEPLOY.md](../DEPLOY.md) is the general runbook: settings, release order,
verifying, rolling back. This page is only what is particular to this setup.

| File | What it is |
|---|---|
| [`aws/server.yaml`](aws/server.yaml) | A CloudFormation template for everything in AWS |
| [`host/deploy.sh`](host/deploy.sh) | Brings the server to one version. Shipped inside the image |
| [`host/backup.sh`](host/backup.sh) | Copies the database to object storage, hourly |
| [`host/watch.sh`](host/watch.sh) | Reports the worker, the backups and the disks to the alarms, every minute |
| [`host/Caddyfile`](host/Caddyfile) | The proxy: TLS, and traffic only to a ready API |
| [`../.github/workflows/deploy.yml`](../.github/workflows/deploy.yml) | Builds a commit of `main` and deploys it |

## What you give up

Know these before choosing it over a managed database and a load balancer.

- **One machine.** If it fails, Twixt is down until it is back. AWS moves
  the server to healthy hardware by itself when the host fails; nothing
  else is automatic.
- **Backups are hourly.** Losing the data volume loses up to an hour of
  writes, the wallet ledger included. A managed database with
  point-in-time recovery loses seconds. Move the database out first when
  that hour starts to matter: only `DATABASE_URL` changes.
- **Deploys do not drop requests,** but a change to the proxy's own
  configuration restarts it, which does for a second or two.

## What the template creates

One instance with a separate, encrypted data volume that outlives it; a
fixed public address; a firewall open on ports 80 and 443 only; a private
image repository; a private, versioned bucket for backups; the queue that
carries delivery, bounce and complaint events from the mail provider; the
sending identity for Twixt's own email; the settings that are not secrets;
a log group; alarms that email you when something is wrong, with a check of
the API from outside the server; and a role that lets this repository's `production`
environment deploy, using short-lived tokens instead of stored keys.

There is no SSH. A shell on the server is a Session Manager session, which
is logged and needs no open port.

The template holds no secret and no price. The server creates the database
password, the encryption key and the code secret on its first deploy and
stores them, encrypted, under `/twixt/prod` in the parameter store. Nobody
ever sees them.

## First-time setup

1. **Create the stack** from `aws/server.yaml` in the CloudFormation
   console. It asks for a network, a public subnet, an Amazon Linux 2023
   arm64 image id and the address alerts go to, which must be
   [confirmed once](#alerts); the defaults cover the rest, except in a fork,
   where `GitHubSubject` must name your repository. Read it with
   `gh api repos/OWNER/REPO/actions/oidc/customization/sub`. A wrong value
   shows up as the deploy workflow failing to assume its role.
2. **Add the DNS records** from the stack's outputs: an `A` record for the
   API's address pointing at `ServerAddress`, and the three `MailDkim`
   `CNAME` records. Do this before the first deploy: the proxy asks for its
   certificate as soon as it starts, and that needs the address to resolve.
3. **Add the settings the template leaves out,** as parameters under
   `/twixt/prod/env/`, named as the variable they set. At least one
   sign-in provider (`TWIXT_GOOGLE_CLIENT_ID` and
   `TWIXT_GOOGLE_CLIENT_SECRET`, as `SecureString`). To switch live email
   on: `TWIXT_EMAIL_PROVIDER`, the two prices and `TWIXT_VERIFY_FROM`.
   [DEPLOY.md](../DEPLOY.md#settings) lists every setting.
4. **Tell the deploy workflow where to deploy.** In the repository's
   settings, create an environment named `production`, allow it to deploy
   from `main` only, and fill it from the stack's outputs: the variables
   `AWS_REGION`, `SERVER_INSTANCE_ID` and `DEPLOY_COMMAND`, and the secrets
   `AWS_DEPLOY_ROLE` and `IMAGE_REPOSITORY`. Those two are secrets only
   because they carry the AWS account id and a public repository's logs
   are public.
5. **Run the Deploy workflow** on `main`.

## The site and the dashboard

Both are static files, so they are not on the server. Each is a Cloudflare
Pages project connected to this repository, which builds and publishes
`main` on every push:

| | Site | Dashboard |
|---|---|---|
| Root directory | `site` | `web` |
| Build command | `pnpm build` | `pnpm build` |
| Output directory | `dist` | `dist` |
| Custom domain | `twixt.jacked.dev` | `app.twixt.jacked.dev` |
| Variables | `SITE_URL`, `PUBLIC_API_URL`, `PUBLIC_DASHBOARD_URL` | `VITE_API_URL`, `VITE_PUBLIC_API_URL` |

Both also set `NODE_VERSION` and `PNPM_VERSION` to the versions CI uses.
[DEPLOY.md](../DEPLOY.md) gives the values. Each build writes its own
`_headers` file, and the dashboard's `_redirects`, which Pages honours.

Two things follow from publishing on push:

- **They are ahead of the API until you deploy it.** A merge publishes the
  dashboard at once; the API changes only when the Deploy workflow runs. A
  change that needs both must reach the API first: merge the API part,
  deploy it, then merge the dashboard part.
- **Rolling back is done in the Pages console,** by choosing an earlier
  deployment of the project and rolling back to it.

## Deploying and rolling back

Run the **Deploy** workflow from the Actions tab. It refuses a commit that
is not on `main` or that CI has not passed, builds the image unless that
commit already has one, and asks the server to deploy it. On the server,
`deploy.sh` migrates, replaces the two API containers one at a time behind
the proxy, replaces the worker, and checks the version being served.

A failed step stops the deploy where it is. A failed migration leaves the
previous version serving; a new API container that never becomes ready
leaves the other one serving.

To roll back, run the workflow again and give it the previous commit.

## Alerts

Each of these sends one email when it starts and one when it ends. A
problem that takes the server down can set off more than one.

| Alarm | It means | First thing to do |
|---|---|---|
| `twixt-api-down` | `/readyz` has failed from outside for three minutes: the server, the proxy, the certificate, the DNS record, the API or the database | Open the address yourself. If a deploy just ran, roll back. Otherwise open a Session Manager shell and run `docker ps -a` |
| `twixt-server-unhealthy` | AWS's own checks of the machine fail | A failed host is replaced by AWS within minutes. If it is not over in ten, reboot the instance |
| `twixt-server-errors` | Three or more answers were a 5xx within five minutes | Look for level `ERROR` in the `/twixt/prod` log group. If a deploy just ran, roll back |
| `twixt-worker-behind` | Work has waited over two minutes for the worker, or the server has stopped reporting | `docker logs --tail 50 twixt-worker`; if it is quiet, `systemctl status twixt-watch.timer` |
| `twixt-backup-overdue` | No backup has been stored for over two hours | `journalctl -u twixt-backup -n 50` |
| `twixt-disk-filling` | A disk is over 80% full | `df -h / /data`, then `docker system df` |

**Confirm the address.** AWS emails it a link when the stack is created or
the address changes, and sends no alert until it is confirmed. The link
works for two days. Opening it is enough, but then anyone who holds an
alert can end them all with its unsubscribe link. To prevent that, copy the
value after `Token=` in the link and confirm from CloudShell instead:

```bash
topic=$(aws cloudwatch describe-alarms --alarm-names twixt-api-down --query 'MetricAlarms[0].AlarmActions[0]' --output text)
aws sns confirm-subscription --topic-arn "$topic" --authenticate-on-unsubscribe true --token <token>
```

**Test it.** This sends an alert, and a second email when the alarm looks
again and finds nothing wrong:

```bash
aws cloudwatch set-alarm-state --alarm-name twixt-disk-filling --state-value ALARM --state-reason "a test"
```

**Adding alerts to a stack that has none.** Deploy a version that has
`host/watch.sh` first, then update the stack. The other way round,
`twixt-worker-behind` fires until the deploy, because nothing reports yet.
Rolling back to a version without that script sets it off for the same
reason.

Not covered: a failure of the whole AWS region, which would take the alarms
with it, and a worker that stops while there is nothing for it to do, which
shows a few minutes after there is.

## Changing a setting

Change the parameter, then run the Deploy workflow for the commit already
in production. Containers read their settings when they start, so nothing
changes until then.

## Restoring the database

Backups are `db/<year>/<month>/<day>/<time>.dump` in the backup bucket,
kept for 30 days. In a Session Manager shell on the server, as root:

```bash
. /etc/twixt/host.env
aws s3 ls --recursive "s3://$BACKUP_BUCKET/db/" | tail -5
aws s3 cp "s3://$BACKUP_BUCKET/db/<the one you want>.dump" /data/restore.dump

# Stop everything that writes.
docker stop twixt-api-1 twixt-api-2 twixt-worker

# Restore beside the live database, then swap the names. The damaged one
# is kept as twixt_before_restore until you drop it.
docker exec twixt-db createdb -U twixt twixt_restored
docker exec -i twixt-db pg_restore -U twixt -d twixt_restored --no-owner --exit-on-error </data/restore.dump
docker exec twixt-db psql -U twixt -d postgres \
  -c 'ALTER DATABASE twixt RENAME TO twixt_before_restore' \
  -c 'ALTER DATABASE twixt_restored RENAME TO twixt'

# Start the version that was running. It migrates first if the backup is
# older than the schema.
/data/twixt/deploy.sh "$(docker inspect -f '{{.Config.Image}}' twixt-worker | cut -d: -f2)"
```

Anything written after the backup was taken is gone. Emails that were
queued at that moment are sent again, so check for duplicates before
telling customers nothing was lost.

## Rehearsing

```bash
scripts/rehearse-deploy.sh
```

runs these same scripts on any machine with Docker, against a stand-in
for AWS: a first deploy, a second one while requests keep arriving, a
deploy that cannot work, a backup restored into an empty database, and
what the server reports when its worker or its database stops.
CI runs it on every pull request.
