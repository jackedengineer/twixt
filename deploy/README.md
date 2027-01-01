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
| [`host/backup.sh`](host/backup.sh) | Copies the database to object storage, every 15 minutes |
| [`host/restore-drill.sh`](host/restore-drill.sh) | Proves that the newest backup restores |
| [`host/watch.sh`](host/watch.sh) | Reports the worker, the backups and the disks to the alarms, every minute |
| [`host/Caddyfile`](host/Caddyfile) | The proxy: TLS, and traffic only to a ready API |
| [`../.github/workflows/deploy.yml`](../.github/workflows/deploy.yml) | Builds a commit of `main` and deploys it |

## What you give up

Know these before choosing it over a managed database and a load balancer.

- **One machine.** If it fails, Twixt is down until it is back. AWS moves
  the server to healthy hardware by itself when the host fails; nothing
  else is automatic.
- **Backups are every 15 minutes.** Losing the data volume loses up to 15
  minutes of writes, the wallet ledger included. A managed database with
  point-in-time recovery loses seconds. Each backup is a whole copy, so
  they cost more as the database grows: when one takes over a minute,
  which its line in `journalctl -u twixt-backup` shows, move the database
  out. Only `DATABASE_URL` changes.
- **Backups are in the same region and account as the server.** Losing
  either loses both.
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
| `twixt-payment-attention` | A payment did not match, a refund was refused, or money was disputed or taken back | Search the `/twixt/prod` log group for `payment needs attention`, then follow [Payments](../DEPLOY.md#payments) |
| `twixt-sending-attention` | The sending checks suspended a project: its email bounced, was marked as spam, or carried codes nobody entered | Search the `/twixt/prod` log group for `sending needs attention`, then follow [Projects that send badly](../DEPLOY.md#projects-that-send-badly) |
| `twixt-worker-behind` | Work has waited over two minutes for the worker, for five minutes running; or the server has stopped reporting, which takes about ten minutes to show | `docker logs --tail 50 twixt-worker`; if it is quiet, `systemctl status twixt-watch.timer` |
| `twixt-backup-overdue` | No backup has been stored for over two hours. They are due every 15 minutes | `journalctl -u twixt-backup -n 50` |
| `twixt-disk-filling` | A disk is over 80% full | `df -h / /data`, then `docker system df` |
| `twixt-bounces-high` | Over 2% of recent email went to addresses that do not exist. AWS reviews the account at 5% and can pause sending for every customer | Find the project behind it with the query below, then `twixt admin suspend <project_id>` |
| `twixt-complaints-high` | At least 1 in 1,000 recent emails was reported as spam, the rate at which AWS reviews the account | The same |

**Find who is bouncing.** Run this on the server. It counts the addresses
each project has had suppressed in the last day, and prints none of them:

```bash
docker exec twixt-db psql -U twixt -d twixt -c "SELECT project_id, reason, count(*) FROM suppressions WHERE mode = 'live' AND reason <> 'manual' AND created_at > now() - interval '1 day' GROUP BY 1, 2 ORDER BY 3 DESC"
docker exec twixt-api-1 /twixt admin suspend <project_id>
```

While little mail is sent, one bad address can be 2% by itself. If the
query shows a single bounce, there is nobody to suspend.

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

A new AWS account cannot open CloudShell until AWS has verified it, which
can take two days. Until then, stop the reports instead, from Run Command,
with a line that starts them again on its own:

```bash
systemctl stop twixt-watch.timer; sleep 1200; systemctl start twixt-watch.timer
```

`twixt-worker-behind` fires about ten minutes in, because CloudWatch waits
longer than the alarm's five minutes before it counts silence as a failure.
A pause of seven minutes does not set it off. It ends within two minutes of
the reports resuming. `twixt-backup-overdue` shows "Insufficient data"
meanwhile and sends nothing.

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

The backup does not hold the key that webhook signing secrets are sealed
with. That is `TWIXT_SECRETS_KEYS` in the parameter store; a restore on
another account needs it too.

### Proving that a backup restores

```bash
/data/twixt/restore-drill.sh
```

restores the newest backup into a throwaway PostgreSQL container, compares
it with the live database, removes the container and ends with one line that
says `PASS` or `FAIL`. It exits non-zero unless that is `PASS`. Run it after
a migration, after changing anything about backups, and once a month.

It needs no input, so it runs from your own machine through Systems Manager.
Use the region and the instance id from the stack's outputs:

```bash
id=$(aws ssm send-command --region "$AWS_REGION" --instance-ids "$SERVER_INSTANCE_ID" \
  --document-name AWS-RunShellScript --comment "Restore drill" \
  --parameters 'commands=["/data/twixt/restore-drill.sh"]' --query Command.CommandId --output text)
aws ssm wait command-executed --region "$AWS_REGION" --command-id "$id" --instance-id "$SERVER_INSTANCE_ID"
aws ssm get-command-invocation --region "$AWS_REGION" --command-id "$id" --instance-id "$SERVER_INSTANCE_ID" \
  --query '[Status, StandardOutputContent, StandardErrorContent]' --output text
```

`wait` gives up after about 100 seconds. If the status is still
`InProgress`, run the last command again a little later.

| Check | What it proves | If it fails |
|---|---|---|
| age | The newest backup is at most 45 minutes old, by the time recorded inside it | The backup timer has stopped: `systemctl status twixt-backup.timer twixt-backup.service` |
| restore | The whole file arrives, and `pg_restore` loads it without one error | The file is damaged. Take a backup with `/data/twixt/backup.sh` and run the drill again; if that fails too, look at the disk |
| schema | The same migration version as the live database, and as many tables, indexes, constraints, triggers and functions | If a deploy has migrated since the last backup, take a backup and run it again. Otherwise the backup is incomplete |
| rows | In every table, no fewer rows from before the backup than the live database has | The backup lost the rows it names |
| ledger | In the restored copy, every transaction has two sides that sum to zero, and every wallet holds what its entries add up to | Do not restore this backup. Use an older one, and check it before switching to it |
| ledger history | Ledger rows from before the backup are identical to the live ones, by checksum | One of the two was changed or lost rows. Ledger rows never change, so find out which before trusting either |

"From before the backup" leaves out the last five minutes before it began,
when a transaction could still have been open.

It is safe at any time. The copy has no network, half a CPU, 384 MB of
memory and no volume in common with the live database, which is only read,
in read-only sessions. It refuses to start, or stops, rather than leave less
than 2 GB of disk free, and the container removes itself after 30 minutes
even if the script is killed. The output holds counts and names of tables,
never the contents of a row.

What it does not prove: that older backups restore, that the sealing key
above is safe, that the bucket would survive the loss of the AWS account, or
that columns outside the ledger hold the right values.

## Rehearsing

```bash
scripts/rehearse-deploy.sh
```

runs these same scripts on any machine with Docker, against a stand-in
for AWS: a first deploy, a second one while requests keep arriving, a
deploy that cannot work, a backup restored into an empty database, the
restore drill on a good backup and on ones that are empty, damaged or
missing rows, and what the server reports when its worker or its database
stops. CI runs it on every pull request.
