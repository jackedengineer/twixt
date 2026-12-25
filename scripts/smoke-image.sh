#!/usr/bin/env bash
# Proves a built image can do what a deploy asks of it: migrate a database,
# refuse traffic until it has, serve, report its version, and stop cleanly.
#
#   scripts/smoke-image.sh <image> <expected-version> <database-url>
#
# The database must be reachable from inside the container. Set
# DOCKER_ARGS for that: "--network host" on Linux, nothing on macOS with a
# host.docker.internal address.
set -euo pipefail

image=$1 want=$2 database=$3
port=${SMOKE_PORT:-18080}
name=twixt-smoke-$$
# shellcheck disable=SC2206 # deliberately split into separate arguments
extra=(${DOCKER_ARGS:-})
env=(-e DATABASE_URL="$database" -e TWIXT_ENV=development -e TWIXT_HTTP_ADDR=":$port")

fail() { echo "FAIL: $*" >&2; docker logs "$name" 2>&1 | tail -20 >&2 || true; exit 1; }
cleanup() { docker rm -f "$name" >/dev/null 2>&1 || true; }
trap cleanup EXIT

got=$(docker run --rm "$image" version)
[ "$got" = "$want" ] || fail "image reports version '$got', want '$want'"

user=$(docker image inspect "$image" --format '{{.Config.User}}')
case "$user" in ""|root|0|0:*) fail "image runs as root";; esac

docker run -d --name "$name" ${extra[@]+"${extra[@]}"} -p "$port:$port" "${env[@]}" "$image" api >/dev/null

wait_for() { # path, expected status
  for _ in $(seq 1 50); do
    [ "$(curl -s -o /dev/null -w '%{http_code}' "http://localhost:$port$1")" = "$2" ] && return 0
    sleep 0.2
  done
  return 1
}

wait_for /healthz 200 || fail "the API did not start"
wait_for /readyz 503 || fail "the API is ready on a database that was never migrated"

docker run --rm ${extra[@]+"${extra[@]}"} "${env[@]}" "$image" migrate || fail "migrate failed"
wait_for /readyz 200 || fail "the API is not ready after migrating"

grep -q "\"version\":\"$want\"" <<<"$(curl -s "http://localhost:$port/healthz")" || fail "/healthz does not report version $want"

# SIGTERM is how an orchestrator stops a container; it must exit 0 by itself.
docker stop -t 25 "$name" >/dev/null
code=$(docker inspect "$name" --format '{{.State.ExitCode}}')
[ "$code" = "0" ] || fail "the API exited $code on SIGTERM, want 0"

echo "ok: $image ($want) migrates, serves and stops cleanly"
