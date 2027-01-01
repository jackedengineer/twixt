#!/usr/bin/env bash
# Proves that the newest backup restores, without touching live data.
#
#   restore-drill.sh
#
# It restores the newest dump into a throwaway PostgreSQL container and
# compares the result with the live database. The last line it prints is a
# verdict, PASS or FAIL, and it exits non-zero unless that is PASS. What
# each check means is in deploy/README.md.
#
# Safe to run on the live server at any time:
#   - Every write goes to the container this run created, addressed by its
#     id. It has no network and shares no volume with the live database.
#   - The live database is only read, in read-only sessions that take no
#     lock a request could wait for and give up after a minute.
#   - The container has a small share of the CPU and memory, and is stopped
#     before the disk runs short.
#   - Everything is inside the container, the dump included, and it is
#     removed at the end. If this script is killed, the container still
#     stops and removes itself when its time is up.
#
# It prints counts, names of tables and times, never the contents of a row.
# That is why errors from pg_restore are not shown as they are: they can
# quote the row they failed on.
set -euo pipefail

# shellcheck source=/dev/null
. "${TWIXT_HOST_ENV:-/etc/twixt/host.env}" # REGION, BACKUP_BUCKET

live=twixt-db
drill_name=twixt-restore-drill
max_age_minutes=${DRILL_MAX_AGE_MINUTES:-45} # backups are every 15 minutes
max_minutes=30                                # the container's whole life
keep_free_mb=2048                             # disk the live database keeps

drill=''   # the container's id, once this run has one
verdict='' # set when the last line has been printed
failures=()

say() { echo "restore drill: $*"; }

remove_container() {
  [ -n "$drill" ] || return 0
  docker rm -f -v "$drill" >/dev/null 2>&1 || true
  for _ in $(seq 1 20); do
    docker container inspect "$drill" >/dev/null 2>&1 || { drill=''; return 0; }
    sleep 0.5
  done
  return 1
}

# The last line. The throwaway copy is gone before it is printed.
finish() { # PASS or FAIL, message
  local result=$1 message=$2
  if ! remove_container; then
    message="the throwaway container $drill_name could not be removed; before that: $result: $message"
    result=FAIL
  fi
  verdict=$result
  say "$result: $message"
  [ "$result" = PASS ] || exit 1
  exit 0
}
die() { finish FAIL "$*"; }

# Whatever ends this script, the copy is removed and there is a verdict.
# shellcheck disable=SC2317,SC2329 # the trap below runs it
on_exit() {
  local status=$?
  trap - EXIT
  [ -z "$verdict" ] || exit "$status"
  remove_container || say "the throwaway container $drill_name could not be removed"
  say "FAIL: the drill stopped before it finished"
  exit 1
}
trap on_exit EXIT
trap 'exit 1' INT TERM HUP

ok() { say "ok      $*"; }
bad() { # short name for the verdict, what was found
  say "FAILED  $2"
  failures+=("$1")
}

# The only way this script reaches the live database.
ask_live() { # sql
  docker exec -e PGOPTIONS='-c default_transaction_read_only=on -c statement_timeout=60s -c lock_timeout=2s -c max_parallel_workers_per_gather=0' \
    "$live" psql -X -U twixt -d twixt -v ON_ERROR_STOP=1 -Atc "$1"
}
# The copy has another user and another database name, so a statement meant
# for one cannot run in the other.
ask_copy() { docker exec "$drill" psql -X -U drill -d drill -v ON_ERROR_STOP=1 -Atc "$1"; }

copy_running() { [ "$(docker inspect -f '{{.State.Running}}' "$drill" 2>/dev/null)" = true ]; }
free_mb() { docker exec "$drill" df -Pk /tmp | awk 'NR == 2 {print int($4 / 1024)}'; }

# --- the newest backup --------------------------------------------------------

[ "$(docker inspect -f '{{.State.Running}}' "$live" 2>/dev/null)" = true ] ||
  die "the live database is not running, so there is nothing to compare a backup with"

listing=$(aws s3 ls --region "$REGION" --recursive "s3://$BACKUP_BUCKET/db/") || die "the backups cannot be listed"
# Named by time, so the last name is the newest.
newest=$(awk '$4 ~ /^db\/[0-9][0-9][0-9][0-9]\/[0-9][0-9]\/[0-9][0-9]\/[0-9]+\.dump$/ {print $4, $3}' <<<"$listing" | sort | tail -1)
[ -n "$newest" ] || die "there is no backup"
key=${newest% *}
bytes=${newest#* }
say "newest backup is $key, $bytes bytes"
[ "$bytes" -gt 0 ] || die "$key is empty"

# --- the throwaway database ---------------------------------------------------

# The very image the live database runs, already on this machine.
image=$(docker inspect -f '{{.Image}}' "$live")
if ! drill=$(docker run -d --rm --pull never --name "$drill_name" --network none \
  --cpus 0.5 --cpu-shares 128 --memory 384m --memory-swap 384m --oom-score-adj 1000 \
  --log-driver none \
  -e POSTGRES_USER=drill -e POSTGRES_DB=drill -e POSTGRES_HOST_AUTH_METHOD=trust \
  --entrypoint timeout "$image" "$((max_minutes * 60))" docker-entrypoint.sh postgres \
  -c fsync=off -c full_page_writes=off -c wal_level=minimal -c max_wal_senders=0 -c max_wal_size=256MB \
  -c autovacuum=off -c shared_buffers=64MB -c maintenance_work_mem=32MB \
  -c max_parallel_maintenance_workers=0 -c max_parallel_workers_per_gather=0); then
  drill=''
  docker container inspect "$drill_name" >/dev/null 2>&1 &&
    die "another drill is running; it ends by itself within $max_minutes minutes"
  die "the throwaway database could not be created"
fi

ready=''
for _ in $(seq 1 60); do
  # Over TCP, which it answers only once it has finished setting itself up.
  if docker exec "$drill" pg_isready -q -h 127.0.0.1 -U drill -d drill 2>/dev/null; then ready=1; break; fi
  copy_running || break
  sleep 1
done
[ -n "$ready" ] || die "the throwaway database did not start"

# Room for the dump, a second copy of the live database, and what a new
# PostgreSQL needs for itself.
live_bytes=$(ask_live "select pg_database_size('twixt')") || die "the live database did not answer"
need_mb=$(((bytes + live_bytes) / 1048576 + 512))
free=$(free_mb)
[ "$free" -ge $((need_mb + keep_free_mb)) ] ||
  die "not enough disk to try: $free MB free, the drill may need $need_mb MB and leaves $keep_free_mb MB alone"

# --- restore ------------------------------------------------------------------

aws s3 cp --region "$REGION" --only-show-errors "s3://$BACKUP_BUCKET/$key" - |
  docker exec -i "$drill" sh -c 'cat >/tmp/twixt.dump' || die "$key could not be downloaded"
got=$(docker exec "$drill" stat -c %s /tmp/twixt.dump)
[ "$got" = "$bytes" ] || die "$key arrived as $got bytes, not $bytes"

contents=$(docker exec "$drill" pg_restore --list /tmp/twixt.dump 2>/dev/null) || die "$key cannot be read as a PostgreSQL dump"

# When pg_dump started, as the dump itself records it.
created=$(sed -n 's/^; *Archive created at \([-0-9]* [0-9:]* UTC\)$/\1/p' <<<"$contents")
[ -n "$created" ] || die "$key does not say when it was made"
times=$(ask_copy "select extract(epoch from timestamptz '$created')::bigint || ' ' || extract(epoch from now() - timestamptz '$created')::bigint") ||
  die "$key does not say when it was made"
created_epoch=${times% *}
age_seconds=${times#* }
age="$((age_seconds / 60)) minutes old"
if [ "$age_seconds" -le $((max_age_minutes * 60)) ]; then
  ok "age: $age"
else
  bad "age" "age: $age, and over the limit of $max_age_minutes: have backups stopped?"
fi

started=$SECONDS
# The same restore an operator would do; see deploy/README.md.
docker exec "$drill" sh -c \
  'pg_restore -U drill -d drill --no-owner --exit-on-error /tmp/twixt.dump >/dev/null 2>/tmp/restore.err' &
restoring=$!
while kill -0 "$restoring" 2>/dev/null; do
  sleep 1
  free=$(free_mb 2>/dev/null || true)
  [ -z "$free" ] || [ "$free" -ge "$keep_free_mb" ] ||
    die "stopped the restore: only $free MB of disk left"
done
if ! wait "$restoring"; then
  copy_running || die "the throwaway database stopped during the restore: out of memory, or over $max_minutes minutes"
  # Only what kind of failure, and in which table, index or constraint. The
  # rest of the message can quote a row.
  why=$(docker exec "$drill" grep -m 1 '^pg_restore: error:' /tmp/restore.err 2>/dev/null |
    grep -oE 'COPY failed for table "[a-z0-9_]+"|could not create unique index "[a-z0-9_]+"|violates [a-z ]+ constraint "[a-z0-9_]+"|unexpected end of file|end of file|could not find block|could not uncompress data' |
    head -1 || true)
  die "$key did not restore${why:+: $why}"
fi
ok "restore: complete, in $((SECONDS - started)) seconds"

# --- is it the same database? -------------------------------------------------

version="select coalesce(max(version_id), 0) from goose_db_version where is_applied"
live_version=$(ask_live "$version") || die "the live database did not answer"
copy_version=$(ask_copy "$version") || die "the restored copy has no record of its schema version"
[ "$live_version" = "$copy_version" ] ||
  die "the backup has schema version $copy_version and the live database $live_version; if a deploy has just migrated, take a backup and run this again"

# A constraint or trigger that did not come back would let bad data in later.
objects="select format('%s tables, %s indexes, %s constraints, %s triggers, %s functions',
  (select count(*) from pg_class where relnamespace = 'public'::regnamespace and relkind in ('r', 'p')),
  (select count(*) from pg_class c join pg_index i on i.indexrelid = c.oid where relnamespace = 'public'::regnamespace and indisvalid),
  (select count(*) from pg_constraint where connamespace = 'public'::regnamespace and convalidated),
  (select count(*) from pg_trigger t join pg_class c on c.oid = tgrelid where relnamespace = 'public'::regnamespace and not tgisinternal and tgenabled <> 'D'),
  (select count(*) from pg_proc where pronamespace = 'public'::regnamespace))"
live_objects=$(ask_live "$objects") || die "the live database did not answer"
copy_objects=$(ask_copy "$objects") || die "the restored copy cannot be read"
if [ "$live_objects" = "$copy_objects" ]; then
  ok "schema: version $copy_version, $copy_objects"
else
  bad "schema" "schema: the backup has $copy_objects; the live database has $live_objects"
fi

# Rows older than this were committed before the dump began: no transaction
# stays open for five minutes. The live database has moved on since the
# dump, but not in what it says about the time before.
settled="to_timestamp($((created_epoch - 300)))"

# For every table, the rows that must be in the backup. Rows are deleted
# from some tables, so the backup may hold more than the live database;
# holding fewer means it lost some. A table that does not say when its rows
# were written is counted, and none of its rows are required.
tables=$(ask_copy "select string_agg(format('select %L, count(*), count(*) filter (where %s) from public.%I',
    c.relname, case when a.attname is null then 'false' else format('%I < $settled', a.attname) end, c.relname), ' union all ')
  from pg_class c
  left join lateral (select attname from pg_attribute where attrelid = c.oid
    and attname in ('created_at', 'occurred_at') order by attname limit 1) a on true
  where c.relnamespace = 'public'::regnamespace and c.relkind in ('r', 'p') and c.relname <> 'goose_db_version'") ||
  die "the restored copy cannot be read"
[ -n "$tables" ] || die "the restored copy has no tables"
copy_rows=$(ask_copy "$tables") || die "the restored copy cannot be read"
live_rows=$(ask_live "$tables") || die "the live database did not answer"
missing=$(awk -F'|' 'NR == FNR {copy[$1] = $3; next} $3 > copy[$1] + 0 {printf "%s%s (%d of %d)", sep, $1, $3 - copy[$1], $3; sep = ", "}' \
  <(echo "$copy_rows") <(echo "$live_rows"))
rows=$(awk -F'|' '{n += $2} END {print n + 0}' <<<"$copy_rows")
if [ -z "$missing" ]; then
  ok "rows: $rows in $(wc -l <<<"$copy_rows" | tr -d ' ') tables, none missing"
else
  bad "rows" "rows: missing from the backup: $missing"
fi

# --- the money ----------------------------------------------------------------

# In the copy alone: every movement has two sides that cancel out, and every
# wallet holds what its entries add up to.
ledger=$(ask_copy "select
  (select count(*) from ledger_transactions),
  (select count(*) from (select 1 from ledger_transactions t left join ledger_entries e on e.transaction_id = t.id
     group by t.id having count(e.id) < 2 or sum(e.amount_micros) <> 0) unbalanced),
  (select count(*) from ledger_accounts a
     left join (select account_id, sum(amount_micros) as total from ledger_entries group by account_id) e on e.account_id = a.id
     where a.project_id is not null and a.balance_micros <> coalesce(e.total, 0)),
  (select coalesce(sum(amount_micros), 0) from ledger_entries)") || die "the ledger in the restored copy cannot be read"
IFS='|' read -r movements unbalanced wrong_wallets total <<<"$ledger"
if [ "$unbalanced" = 0 ] && [ "$wrong_wallets" = 0 ] && [ "$total" = 0 ]; then
  ok "ledger: $movements transactions, all balanced, and every wallet matches its entries"
else
  bad "ledger" "ledger: of $movements transactions $unbalanced do not balance; $wrong_wallets wallets do not match their entries"
fi

# Against the live database: ledger rows never change, so what both hold
# from before the dump must be identical, not just as many. Only a count
# and a checksum leave either database.
history="select
  (select count(*) || ':' || coalesce(sum(hashtextextended(concat_ws('|', id, project_id, kind, reference, extract(epoch from created_at)), 0)), 0)
     from ledger_transactions where created_at < $settled),
  (select count(*) || ':' || coalesce(sum(hashtextextended(concat_ws('|', id, transaction_id, account_id, amount_micros, extract(epoch from created_at)), 0)), 0)
     from ledger_entries where created_at < $settled)"
copy_history=$(ask_copy "$history") || die "the ledger in the restored copy cannot be read"
live_history=$(ask_live "$history") || die "the live database did not answer"
if [ "$copy_history" = "$live_history" ]; then
  ok "ledger history: ${copy_history%%:*} transactions from before the backup are identical to the live ones"
else
  bad "ledger history" "ledger history: ${copy_history%%:*} transactions in the backup and ${live_history%%:*} live from before it, and they are not identical"
fi

# --- verdict ------------------------------------------------------------------

if [ ${#failures[@]} -gt 0 ]; then
  list=$(printf '%s, ' "${failures[@]}")
  die "$key restores, but do not rely on it: ${list%, }"
fi
finish PASS "$key restores: $age, $rows rows, ledger balanced"
