#!/usr/bin/env bash
# Copies the database to object storage. Run hourly by a timer.
#
# The dump is written to disk and read back before it is uploaded: a backup
# that cannot be listed is not a backup. Restoring is in DEPLOY.md.
set -euo pipefail

# shellcheck source=/dev/null
. "${TWIXT_HOST_ENV:-/etc/twixt/host.env}" # REGION, BACKUP_BUCKET

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
stamp=$(date -u +%Y/%m/%d/%H%M%S)

docker exec twixt-db pg_dump -U twixt -d twixt --format custom >"$tmp/twixt.dump"
docker exec -i twixt-db pg_restore --list <"$tmp/twixt.dump" >"$tmp/list"
tables=$(grep -c ' TABLE DATA ' "$tmp/list" || true)
[ "$tables" -gt 0 ] || { echo "backup: the dump holds no tables" >&2; exit 1; }

aws s3 cp --region "$REGION" --only-show-errors "$tmp/twixt.dump" "s3://$BACKUP_BUCKET/db/$stamp.dump"
date +%s >"${DATA_DIR:-/data}/last-backup" # watch.sh reports how old this is
echo "backup: db/$stamp.dump, $tables tables, $(wc -c <"$tmp/twixt.dump" | tr -d ' ') bytes"
