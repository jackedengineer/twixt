#!/usr/bin/env bash
# Brings this server to one version of Twixt. It runs on the server, as
# root, and is shipped inside the image it deploys, so the two cannot drift.
#
#   deploy.sh <version>
#
# The image <REPO>:<version> must already be on the machine. In order:
# settings are read from the parameter store, the database is started if
# it is not running, the schema is migrated, the two API containers are
# replaced one at a time behind the proxy, and the worker is replaced.
#
# Every step is safe to repeat, and a failure stops before the next step:
# a failed migration leaves the old version serving, and a new API
# container that never becomes ready leaves the other one serving.
# Rolling back is running this with the previous version.
set -euo pipefail

version=${1:?usage: deploy.sh <version>}
here=$(cd "$(dirname "$0")" && pwd)

# What this server is. Written once when the server is created.
#   REGION     AWS region
#   REPO       image repository, without a tag
#   PARAMS     parameter store path holding the settings, such as /twixt/prod
#   API_HOST   the address the proxy serves, such as api.twixt.jacked.dev
#   LOG_GROUP  CloudWatch log group, or empty to keep logs on the machine
#   HTTP_PORT, HTTPS_PORT  optional, default 80 and 443
#   DATA_DIR, UNIT_DIR     optional, default /data and /etc/systemd/system
# shellcheck source=/dev/null
. "${TWIXT_HOST_ENV:-/etc/twixt/host.env}"
image=$REPO:$version

# Pinned by digest, like the image's own base images.
postgres=postgres:17-alpine@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325
caddy=caddy:2-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0

say() { echo "deploy: $*"; }
die() { echo "deploy: FAILED: $*" >&2; exit 1; }

# Settings exist only for the length of this run, in memory where the
# system has a memory-backed /run. Containers keep the values they were
# started with.
run=$(mktemp -d "${RUN_DIR:-/run}/twixt.XXXXXX")
trap 'rm -rf "$run"' EXIT
chmod 700 "$run"

# --- settings ---------------------------------------------------------------

# A secret this server needs and nobody has to choose. Created on the first
# deploy and never changed here; --no-overwrite makes two deploys agree.
secret() { # name, command that prints a new value
  aws ssm get-parameter --region "$REGION" --name "$PARAMS/$1" >/dev/null 2>&1 && return 0
  aws ssm put-parameter --region "$REGION" --name "$PARAMS/$1" --type SecureString \
    --value "$($2)" --no-overwrite >/dev/null 2>&1 || true
  aws ssm get-parameter --region "$REGION" --name "$PARAMS/$1" >/dev/null || die "cannot create the secret $1"
}
secret db-password "openssl rand -hex 32"
secret env/TWIXT_SECRETS_KEYS "openssl rand -base64 32"
secret env/TWIXT_CODE_SECRET "openssl rand -hex 32"

db_password=$(aws ssm get-parameter --region "$REGION" --name "$PARAMS/db-password" \
  --with-decryption --query Parameter.Value --output text)
[ -n "$db_password" ] || die "the database password is empty"

# Every parameter under env/ is one setting, named as the variable it sets.
umask 077
aws ssm get-parameters-by-path --region "$REGION" --path "$PARAMS/env" --with-decryption \
  --query 'Parameters[].[Name,Value]' --output text |
  while IFS=$'\t' read -r name value; do
    [ -n "$name" ] && printf '%s=%s\n' "${name##*/}" "$value"
  done >"$run/env"
# sslmode=require: the API refuses a connection that could fall back to
# plain text, even to a database on the same machine.
printf 'DATABASE_URL=postgres://twixt:%s@twixt-db:5432/twixt?sslmode=require\n' "$db_password" >>"$run/env"
printf 'POSTGRES_USER=twixt\nPOSTGRES_DB=twixt\nPOSTGRES_PASSWORD=%s\n' "$db_password" >"$run/db.env"
grep -q '^TWIXT_ENV=' "$run/env" || die "no settings found under $PARAMS/env"

# --- helpers ----------------------------------------------------------------

running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]; }

logging=(--log-opt max-size=10m --log-opt max-file=5)
logs() { # container name
  if [ -n "${LOG_GROUP:-}" ]; then
    echo --log-driver awslogs --log-opt "awslogs-region=$REGION" \
      --log-opt "awslogs-group=$LOG_GROUP" --log-opt "awslogs-stream=$1"
  else
    echo "${logging[@]}"
  fi
}

# Replaces one container. SIGTERM, then 45 seconds, which neither uses
# unless it must: the API finishes requests in flight for up to 20, and the
# worker an email it is in the middle of sending for up to 40. A worker
# killed sooner leaves that email to be sent again.
replace() { # name, command
  docker stop -t 45 "$1" >/dev/null 2>&1 || true
  docker rm "$1" >/dev/null 2>&1 || true
  # shellcheck disable=SC2046 # logs prints separate arguments
  docker run -d --name "$1" --restart unless-stopped --network twixt \
    --env-file "$run/env" $(logs "$1") "$image" "$2" >/dev/null
}

# The image has no shell, so the proxy asks on its behalf.
probe() { docker exec twixt-proxy wget -q -T 2 -O - "http://$1:8080$2" 2>/dev/null; }

# The container's own last words. It logs no secret and no setting.
last_words() { docker logs --tail 3 "$1" 2>&1 | tr '\n' ' '; }

wait_ready() { # name
  for _ in $(seq 1 60); do
    # Docker restarts a container that exits, so one that cannot start is
    # "running" most of the time. Its restart count gives it away.
    if ! running "$1" || [ "$(docker inspect -f '{{.RestartCount}}' "$1")" != 0 ]; then
      die "$1 keeps exiting: $(last_words "$1")"
    fi
    if probe "$1" /readyz >/dev/null; then
      # The proxy asks every two seconds; let it notice before the other
      # container is taken away.
      sleep 3
      return 0
    fi
    sleep 1
  done
  die "$1 did not become ready: $(last_words "$1")"
}

# --- network and database ---------------------------------------------------

docker network inspect twixt >/dev/null 2>&1 || docker network create twixt >/dev/null

if ! running twixt-db; then
  say "starting the database"
  # A certificate of its own, so connections are encrypted. Nothing checks
  # who signed it: the only client is on this machine's private network.
  if ! docker volume inspect twixt-db-tls >/dev/null 2>&1; then
    openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj /CN=twixt-db \
      -keyout "$run/server.key" -out "$run/server.crt" 2>/dev/null
    docker volume create twixt-db-tls >/dev/null
    docker run --rm -v twixt-db-tls:/tls -v "$run:/in:ro" --entrypoint sh "$postgres" -c \
      'cp /in/server.key /in/server.crt /tls/ && chown postgres:postgres /tls/* && chmod 600 /tls/server.key'
    rm -f "$run/server.key" "$run/server.crt"
  fi
  docker rm twixt-db >/dev/null 2>&1 || true
  # The password only takes effect when the data volume is first created.
  # shellcheck disable=SC2046
  docker run -d --name twixt-db --restart unless-stopped --network twixt \
    --env-file "$run/db.env" -v twixt-db:/var/lib/postgresql/data -v twixt-db-tls:/tls:ro \
    --shm-size 256m $(logs twixt-db) "$postgres" \
    -c ssl=on -c ssl_cert_file=/tls/server.crt -c ssl_key_file=/tls/server.key >/dev/null
fi
# Asked over TCP: while a new database is being created it answers on its
# socket only, and is restarted before it is ready for anyone else.
db_ready() { docker exec twixt-db pg_isready -q -h 127.0.0.1 -U twixt -d twixt; }
for _ in $(seq 1 60); do
  db_ready && break
  sleep 1
done
db_ready || die "the database did not start"

# --- schema, then code ------------------------------------------------------

say "migrating to $version"
docker run --rm --network twixt --env-file "$run/env" "$image" migrate || die "the migration failed; nothing else was changed"

# The proxy terminates TLS, obtains its own certificate, and sends traffic
# only to an API container that answers /readyz.
if ! running twixt-proxy || ! docker exec -i twixt-proxy cmp -s /etc/caddy/Caddyfile /dev/stdin <"$here/Caddyfile"; then
  say "starting the proxy"
  docker rm -f twixt-proxy >/dev/null 2>&1 || true
  # shellcheck disable=SC2046
  docker run -d --name twixt-proxy --restart unless-stopped --network twixt \
    -e API_HOST="$API_HOST" -p "${HTTP_PORT:-80}:80" -p "${HTTPS_PORT:-443}:443" \
    -v "$here/Caddyfile:/etc/caddy/Caddyfile:ro" -v twixt-proxy-data:/data -v twixt-proxy-config:/config \
    $(logs twixt-proxy) "$caddy" >/dev/null
  sleep 2
  running twixt-proxy || die "the proxy exited: $(docker logs --tail 5 twixt-proxy 2>&1 | tr '\n' ' ')"
fi

for api in twixt-api-1 twixt-api-2; do
  say "replacing $api"
  replace "$api" api
  wait_ready "$api"
done

say "replacing the worker"
replace twixt-worker worker
sleep 3
if ! running twixt-worker || [ "$(docker inspect -f '{{.RestartCount}}' twixt-worker)" != 0 ]; then
  die "the worker keeps exiting: $(last_words twixt-worker)"
fi

# --- prove it ---------------------------------------------------------------

for api in twixt-api-1 twixt-api-2; do
  grep -q "\"version\":\"$version\"" <<<"$(probe "$api" /healthz)" || die "$api does not report version $version"
done

# --- watch it and back it up ------------------------------------------------
# The timers that run watch.sh and backup.sh. Installed here and not when
# the server is created, so a server that already exists gets them, and any
# change to them, too.
cp "$here"/twixt-watch.service "$here"/twixt-watch.timer \
  "$here"/twixt-backup.service "$here"/twixt-backup.timer "${UNIT_DIR:-/etc/systemd/system}/"
systemctl daemon-reload
systemctl enable --now twixt-watch.timer
# Restarted, not only started: a timer that is already running keeps the
# schedule it started with.
systemctl enable twixt-backup.timer
systemctl restart twixt-backup.timer

# Keep the previous image for a rollback; drop what is older than a week.
docker image prune -af --filter until=168h >/dev/null 2>&1 || true
say "now serving $version"
