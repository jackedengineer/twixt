#!/usr/bin/env bash
# Reports what only the server can see to CloudWatch, where alarms watch
# it (deploy/aws/server.yaml). Run every minute by a timer. Whether the API
# answers is not measured here: a server cannot report its own death.
#
#   WorkerQueueAge  how long the oldest work the worker should already have
#                   done has been waiting, in seconds; 0 when it is keeping up
#   BackupAge       seconds since a backup last reached object storage
#   DiskUsed        how full the fuller of the two disks is, in percent
#
# One that cannot be measured is left out, and the others are still sent.
set -euo pipefail

# shellcheck source=/dev/null
. "${TWIXT_HOST_ENV:-/etc/twixt/host.env}" # REGION, and DATA_DIR in a rehearsal
data=${DATA_DIR:-/data}

metrics=()
failed=0
report() { # name, unit, value; anything but a whole number was not measured
  if [[ $3 =~ ^[0-9]+$ ]]; then
    metrics+=("MetricName=$1,Unit=$2,Value=$3")
  else
    echo "watch: could not measure $1" >&2
    failed=1
  fi
}

# Work counts from when it was due, or from when a worker that claimed it
# and died lost its claim. A message waiting for its next retry is not due.
queue_age() {
  docker exec -e PGCONNECT_TIMEOUT=10 -e PGOPTIONS='-c statement_timeout=10s' twixt-db \
    psql -U twixt -d twixt -XAtq -v ON_ERROR_STOP=1 -c "
      SELECT greatest(0, extract(epoch FROM now() - least(
        (SELECT min(greatest(next_attempt_at, leased_until)) FROM emails WHERE next_attempt_at IS NOT NULL),
        (SELECT min(greatest(next_attempt_at, leased_until)) FROM verification_attempts WHERE next_attempt_at IS NOT NULL),
        (SELECT min(next_attempt_at) FROM webhook_deliveries WHERE status = 'pending'),
        (SELECT min(created_at) FROM events WHERE dispatched_at IS NULL)
      )))::bigint"
}

# backup.sh writes the time after each upload. Before the first one, the
# age counts from now, so backups that never start are noticed too.
backup_age() {
  [ -s "$data/last-backup" ] || date +%s >"$data/last-backup"
  echo $(($(date +%s) - $(cat "$data/last-backup")))
}

disk_used() { df -P / "$data" | awk 'NR > 1 && $5 + 0 > max { max = $5 + 0 } END { print max + 0 }'; }

report DiskUsed Percent "$(disk_used)"
report BackupAge Seconds "$(backup_age)"
report WorkerQueueAge Seconds "$(queue_age)"

[ ${#metrics[@]} = 0 ] || aws cloudwatch put-metric-data --region "$REGION" --namespace Twixt --metric-data "${metrics[@]}"
exit "$failed"
