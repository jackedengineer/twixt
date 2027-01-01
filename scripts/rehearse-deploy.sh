#!/usr/bin/env bash
# Rehearses a production deploy on this machine, end to end, with a stand-in
# for AWS. It runs the same deploy/host scripts a server runs, taken out of
# the image the same way, and proves that:
#
#   - a first deploy onto an empty machine comes up serving, on production
#     settings, having created its own secrets;
#   - a second deploy replaces the version without one failed request, and
#     without restarting the database or changing a secret;
#   - a deploy that cannot work leaves the previous version serving;
#   - a backup is written without using /tmp, restores into an empty
#     database, and is due every 15 minutes;
#   - the restore drill passes on that backup, fails on one that is empty,
#     damaged or incomplete, and leaves nothing behind either way;
#   - the server reports its own health, and a worker that has stopped shows.
#
#   scripts/rehearse-deploy.sh
#
# Needs Docker and nothing else. It refuses to run on a machine that
# already has a Twixt deployment, and removes everything it creates.
set -euo pipefail

cd "$(dirname "$0")/.."
port=${REHEARSE_PORT:-18090}
url=http://localhost:$port
containers=(twixt-db twixt-proxy twixt-api-1 twixt-api-2 twixt-worker)
volumes=(twixt-db twixt-db-tls twixt-proxy-data twixt-proxy-config)

for c in "${containers[@]}"; do
  if docker container inspect "$c" >/dev/null 2>&1; then
    echo "rehearse: a container named $c already exists; not touching this machine" >&2
    exit 1
  fi
done
for v in "${volumes[@]}"; do
  if docker volume inspect "$v" >/dev/null 2>&1; then
    echo "rehearse: a volume named $v already exists; not touching this machine" >&2
    exit 1
  fi
done

tmp=$(mktemp -d)
cleanup() {
  kill "${watcher:-}" 2>/dev/null || true
  docker rm -f -v "${containers[@]}" twixt-restore-drill >/dev/null 2>&1 || true
  docker volume rm "${volumes[@]}" >/dev/null 2>&1 || true
  docker network rm twixt >/dev/null 2>&1 || true
  docker rmi twixt-rehearsal:r1 twixt-rehearsal:r2 >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT

step() { echo; echo "== $*"; }
fail() {
  echo "FAIL: $*" >&2
  for c in "${containers[@]}"; do
    echo "--- $c" >&2
    docker logs --tail 15 "$c" >&2 2>&1 || true
  done
  exit 1
}
serving() { grep -q "\"version\":\"$1\"" <<<"$(curl -fsS -m 5 "$url/healthz")"; }

# The machine, as the server template leaves it: a description of itself,
# and the settings that are not secrets.
mkdir -p "$tmp/parameters" "$tmp/bucket" "$tmp/run" "$tmp/units"
cat >"$tmp/host.env" <<END
REGION=rehearsal
REPO=twixt-rehearsal
PARAMS=/twixt/rehearsal
API_HOST=:80
HTTP_PORT=$port
HTTPS_PORT=$((port + 1))
LOG_GROUP=
BACKUP_BUCKET=rehearsal
RUN_DIR=$tmp/run
DATA_DIR=$tmp
UNIT_DIR=$tmp/units
END
export FAKE_AWS_DIR=$tmp TWIXT_HOST_ENV=$tmp/host.env PATH="$PWD/scripts/rehearse:$PATH"
# The sign-in client is a stand-in: production refuses to start when nobody
# could sign in, and nothing here signs in.
for setting in TWIXT_ENV=production TWIXT_HTTP_ADDR=:8080 TWIXT_TRUSTED_PROXIES=1 \
  TWIXT_PUBLIC_URL=https://api.rehearsal.example TWIXT_DASHBOARD_ORIGIN=https://app.rehearsal.example \
  TWIXT_GITHUB_CLIENT_ID=rehearsal TWIXT_GITHUB_CLIENT_SECRET=rehearsal; do
  aws ssm put-parameter --name "/twixt/rehearsal/env/${setting%%=*}" --value "${setting#*=}" --type String
done

# Takes the deploy scripts out of an image, as a server does.
unpack() { # version, directory
  local id
  id=$(docker create "twixt-rehearsal:$1")
  mkdir -p "$2"
  docker cp "$id:/deploy/." "$2/"
  docker rm "$id" >/dev/null
}

step "Build two versions"
docker build -q --build-arg VERSION=r1 -t twixt-rehearsal:r1 . >/dev/null
docker build -q --build-arg VERSION=r2 -t twixt-rehearsal:r2 . >/dev/null

step "First deploy, onto an empty machine"
unpack r1 "$tmp/r1"
"$tmp/r1/deploy.sh" r1 || fail "the first deploy failed"
serving r1 || fail "the proxy is not serving version r1"
curl -fsS -m 5 -o /dev/null "$url/readyz" || fail "/readyz is not 200 through the proxy"
hsts=$(curl -fsS -m 5 -D - -o /dev/null "$url/readyz" | grep -ci '^strict-transport-security:' || true)
[ "$hsts" = 1 ] || fail "expected one Strict-Transport-Security header through the proxy, got $hsts"
[ "$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' twixt-api-1 | grep -c '^TWIXT_ENV=production$')" = 1 ] ||
  fail "the API is not running on production settings"
for s in db-password env%TWIXT_SECRETS_KEYS env%TWIXT_CODE_SECRET; do
  [ -s "$tmp/parameters/%twixt%rehearsal%$s" ] || fail "the deploy did not create the secret ${s//%//}"
done
[ -z "$(ls -A "$tmp/run")" ] || fail "settings were left on disk in $tmp/run"
secrets_before=$(cat "$tmp"/parameters/* | cksum)
db_before=$(docker inspect -f '{{.Id}} {{.State.StartedAt}}' twixt-db)

step "Second deploy, while requests keep arriving"
(while :; do
  curl -s -o /dev/null -m 10 -w '%{http_code}\n' "$url/readyz" || true
  sleep 0.05
done) >"$tmp/codes" &
watcher=$!
unpack r2 "$tmp/r2"
"$tmp/r2/deploy.sh" r2 || fail "the second deploy failed"
kill "$watcher"; wait "$watcher" 2>/dev/null || true
total=$(wc -l <"$tmp/codes" | tr -d ' ')
failed=$(grep -vc '^200$' "$tmp/codes" || true)
echo "$total requests during the deploy, $failed failed"
[ "$total" -ge 50 ] || fail "too few requests were made to say anything ($total)"
[ "$failed" = 0 ] || fail "$failed of $total requests failed during the deploy: $(grep -v '^200$' "$tmp/codes" | sort | uniq -c | tr '\n' ' ')"
serving r2 || fail "the proxy is not serving version r2"
[ "$(cat "$tmp"/parameters/* | cksum)" = "$secrets_before" ] || fail "a second deploy changed a secret or a setting"
[ "$(docker inspect -f '{{.Id}} {{.State.StartedAt}}' twixt-db)" = "$db_before" ] || fail "a second deploy restarted the database"

step "A deploy that cannot work leaves the previous version serving"
if "$tmp/r2/deploy.sh" no-such-version >"$tmp/bad.log" 2>&1; then
  fail "deploying a version that does not exist reported success"
fi
grep -q "FAILED: the migration failed" "$tmp/bad.log" || fail "the failed deploy did not say why: $(tail -3 "$tmp/bad.log")"
serving r2 || fail "version r2 stopped serving after a failed deploy"

step "A backup is written and restores"
# Something worth backing up. An hour old, because the drill compares only
# what was settled before the dump began.
docker exec -i twixt-db psql -q -U twixt -d twixt -v ON_ERROR_STOP=1 <<'END' || fail "the sample data was refused"
BEGIN;
INSERT INTO organizations (id, name, created_at) VALUES ('org_drill', 'Drill', now() - interval '1 hour');
INSERT INTO projects (id, organization_id, name, created_at) VALUES ('proj_drill', 'org_drill', 'Drill', now() - interval '1 hour');
INSERT INTO users (id, email, created_at) VALUES ('user_drill', 'canary@rehearsal.example', now() - interval '1 hour');
INSERT INTO ledger_accounts (id, project_id, kind) VALUES ('acct_drill', 'proj_drill', 'wallet');
INSERT INTO ledger_transactions (id, project_id, kind, reference, created_at)
  VALUES ('ltxn_drill', 'proj_drill', 'top_up', 'drill', now() - interval '1 hour');
INSERT INTO ledger_entries (transaction_id, account_id, amount_micros, created_at) VALUES
  ('ltxn_drill', 'acct_drill', 5000000, now() - interval '1 hour'),
  ('ltxn_drill', 'acct_platform_funding', -5000000, now() - interval '1 hour');
COMMIT;
END
# A server's /tmp is held in memory, so the dump must not be written there:
# with no temporary directory at all, the backup still works. What a run
# that was killed left on the data disk is cleared by the next.
mkdir -p "$tmp/backup-staging/killed"
touch -t 202001010000 "$tmp/backup-staging/killed"
TMPDIR=$tmp/no-such-directory "$tmp/r2/backup.sh" || fail "the backup failed"
dump=$(find "$tmp/bucket/rehearsal/db" -name '*.dump' | head -1)
[ -s "$dump" ] || fail "no dump reached the bucket"
left=$(find "$tmp/backup-staging" -mindepth 1)
[ -z "$left" ] || fail "the backup left files on the data disk: $left"
docker exec twixt-db createdb -U twixt restored
docker exec -i twixt-db pg_restore -U twixt -d restored --no-owner --exit-on-error <"$dump" || fail "the dump did not restore"
count() { docker exec twixt-db psql -U twixt -d "$1" -Atc "select count(*) from information_schema.tables where table_schema = 'public'"; }
[ "$(count restored)" -gt 0 ] && [ "$(count restored)" = "$(count twixt)" ] ||
  fail "the restored database has $(count restored) tables, the original $(count twixt)"

step "The restore drill passes on a good backup"
databases() { docker exec twixt-db psql -U twixt -d twixt -Atc 'select datname from pg_database order by 1'; }
machine() { docker volume ls -q | sort; databases; docker inspect -f '{{.Id}} {{.State.StartedAt}}' twixt-db; }
machine_before=$(machine)
# Runs the drill and checks what must hold whatever it finds.
drill() { # PASS or FAIL, what its last line must say
  local code=0
  "$tmp/r2/restore-drill.sh" >"$tmp/drill.log" 2>&1 || code=$?
  cat "$tmp/drill.log"
  grep -qE "^restore drill: $1: .*$2" <<<"$(tail -1 "$tmp/drill.log")" || fail "the drill's last line is not $1 with '$2'"
  if [ "$1" = PASS ]; then [ "$code" = 0 ]; else [ "$code" != 0 ]; fi || fail "the drill said $1 and exited $code"
  ! grep -qi canary "$tmp/drill.log" || fail "the drill printed the contents of a row"
  ! docker container inspect twixt-restore-drill >/dev/null 2>&1 || fail "the drill left its container behind"
  [ "$(machine)" = "$machine_before" ] || fail "the drill left a volume behind or touched the live database"
}
drill PASS "ledger balanced"

step "The restore drill fails on a backup that cannot be trusted"
DRILL_MAX_AGE_MINUTES=0 drill FAIL "do not rely on it: age"

# Each of these is the newest backup while it is there.
bad=$tmp/bucket/rehearsal/db/9999/12/31/235959.dump
mkdir -p "$(dirname "$bad")"
: >"$bad"
drill FAIL "is empty"
head -c 5000 /dev/urandom >"$bad"
drill FAIL "cannot be read as a PostgreSQL dump"
head -c $(($(wc -c <"$dump") - 64)) "$dump" >"$bad"
drill FAIL "did not restore"
# A row changed to one its table refuses. PostgreSQL's error quotes the row;
# the drill must not.
docker exec twixt-db pg_dump -U twixt -d twixt --format custom --compress 0 |
  LC_ALL=C sed 's/canary@rehearsal/CANARY@rehearsal/' >"$bad"
drill FAIL 'did not restore: COPY failed for table "users"'
# These two restore without an error; only comparing them finds the loss.
docker exec twixt-db pg_dump -U twixt -d twixt --format custom --exclude-table-data=users >"$bad"
drill FAIL "do not rely on it: rows"
docker exec twixt-db pg_dump -U twixt -d twixt --format custom --exclude-table-data=ledger_entries >"$bad"
drill FAIL "do not rely on it: rows, ledger, ledger history"
rm "$bad"
serving r2 || fail "version r2 stopped serving during the drills"

step "The server reports its health, and a stopped worker shows"
grep -qx 'enable --now twixt-watch.timer' "$tmp/systemctl" || fail "the deploy did not start the watch timer"
# A server made before the deploy set the schedule is still backing up
# hourly, and a timer that is running keeps the schedule it started with.
grep -qx 'restart twixt-backup.timer' "$tmp/systemctl" || fail "the deploy did not restart the backup timer"
grep -qx 'OnCalendar=\*:0/15' "$tmp/units/twixt-backup.timer" || fail "backups are not every 15 minutes"
if command -v systemd-analyze >/dev/null; then
  # Checked with the script's path here in place of its path on a server.
  mkdir "$tmp/verify"
  for unit in twixt-watch.service twixt-watch.timer twixt-backup.service twixt-backup.timer; do
    sed "s#/data/twixt/#$tmp/r2/#" "$tmp/units/$unit" >"$tmp/verify/$unit"
  done
  verdict=$(systemd-analyze verify "$tmp"/verify/twixt-*.* 2>&1) || fail "systemd refuses the units: $verdict"
  if grep -E 'twixt-(watch|backup)' <<<"$verdict"; then fail "systemd complains about the units"; fi
fi
metric() { sed -n "s/^MetricName=$1,.*Value=//p" "$tmp/metrics"; }
"$tmp/r2/watch.sh" || fail "the server could not report its health"
[ "$(metric WorkerQueueAge)" = 0 ] || fail "an idle worker is reported $(metric WorkerQueueAge) seconds behind"
[ "$(metric BackupAge)" -lt 900 ] || fail "the backup just taken is reported $(metric BackupAge) seconds old"
[ "$(metric DiskUsed)" -gt 0 ] || fail "the disks are reported empty"
docker stop twixt-worker >/dev/null
docker exec -i twixt-db psql -U twixt -d twixt -q -v ON_ERROR_STOP=1 <<'END' || fail "could not add waiting work"
INSERT INTO organizations (id, name) VALUES ('org_rehearsal', 'Rehearsal');
INSERT INTO projects (id, organization_id, name) VALUES ('proj_rehearsal', 'org_rehearsal', 'Rehearsal');
INSERT INTO events (id, project_id, mode, type, object_type, object_id, sequence, data, created_at)
  VALUES ('evt_rehearsal', 'proj_rehearsal', 'test', 'email.sent', 'email', 'email_rehearsal', 1, '{}', now() - interval '10 minutes');
END
"$tmp/r2/watch.sh" || fail "the server could not report its health with the worker stopped"
[ "$(metric WorkerQueueAge)" -ge 600 ] || fail "ten minutes of waiting work is reported as $(metric WorkerQueueAge) seconds"
docker start twixt-worker >/dev/null
for _ in $(seq 1 20); do
  sleep 1
  "$tmp/r2/watch.sh" || fail "the server could not report its health"
  [ "$(metric WorkerQueueAge)" = 0 ] && break
done
[ "$(metric WorkerQueueAge)" = 0 ] || fail "the worker is back but still reported behind"
docker stop twixt-db >/dev/null
if "$tmp/r2/watch.sh" 2>/dev/null; then fail "a database that is down was reported as healthy"; fi
[ -z "$(metric WorkerQueueAge)" ] || fail "a queue that could not be read was given an age"
[ -n "$(metric DiskUsed)" ] || fail "the disks went unreported because the database is down"

echo
echo "ok: deploy, zero-downtime redeploy, failed deploy, backup, restore drill and health reports all behave"
