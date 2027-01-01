#!/usr/bin/env bash
# Copies the database to object storage. Run every 15 minutes by a timer,
# so that is the most that is lost with the data disk.
#
# The dump is written to disk and read back before it is uploaded: a backup
# that cannot be listed is not a backup. Restoring is in deploy/README.md.
set -euo pipefail

# shellcheck source=/dev/null
. "${TWIXT_HOST_ENV:-/etc/twixt/host.env}" # REGION, BACKUP_BUCKET

data=${DATA_DIR:-/data}
# On the data disk, which has room. A server's /tmp is held in memory: a
# dump there takes that memory from the database on every run, and stops
# fitting as the database grows.
staging=$data/backup-staging
mkdir -p "$staging"
chmod 700 "$staging"
# What a run that was killed left behind.
find "$staging" -mindepth 1 -maxdepth 1 -mmin +60 -exec rm -rf {} +
tmp=$(mktemp -d "$staging/XXXXXX")
trap 'rm -rf "$tmp"' EXIT
stamp=$(date -u +%Y/%m/%d/%H%M%S)

docker exec twixt-db pg_dump -U twixt -d twixt --format custom >"$tmp/twixt.dump"
docker exec -i twixt-db pg_restore --list <"$tmp/twixt.dump" >"$tmp/list"
tables=$(grep -c ' TABLE DATA ' "$tmp/list" || true)
[ "$tables" -gt 0 ] || { echo "backup: the dump holds no tables" >&2; exit 1; }

aws s3 cp --region "$REGION" --only-show-errors "$tmp/twixt.dump" "s3://$BACKUP_BUCKET/db/$stamp.dump"
date +%s >"$data/last-backup" # watch.sh reports how old this is
# The time it took is here to be watched: see "Backups" in deploy/README.md.
echo "backup: db/$stamp.dump, $tables tables, $(wc -c <"$tmp/twixt.dump" | tr -d ' ') bytes, $SECONDS seconds"
