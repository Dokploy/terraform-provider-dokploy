#!/usr/bin/env bash
# Installs a throwaway Dokploy on this machine for acceptance tests, the same
# way install.sh does, then creates an owner and an API key without rate
# limit. Meant for disposable CI runners: it initializes Docker swarm and
# binds ports 3000, 80 and 443.
#
# Usage: scripts/bootstrap-acc.sh [env-file]
#   Writes DOKPLOY_URL and DOKPLOY_API_KEY to env-file (default: $GITHUB_ENV
#   when set, else ./acc.env).
#
# Environment overrides:
#   DOKPLOY_VERSION   Dokploy tag (default: contents of .dokploy-version)
#   DOKPLOY_IMAGE     full image reference, may include @sha256 digest
#   POSTGRES_IMAGE    default postgres:16.16 pinned by digest
#   TRAEFIK_IMAGE     default traefik:v3.8.0
#   ADVERTISE_ADDR    swarm advertise address (default: first host IP)
#   OWNER_EMAIL, OWNER_PASSWORD
set -euo pipefail

root_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
env_file="${1:-${GITHUB_ENV:-$root_dir/acc.env}}"

version="${DOKPLOY_VERSION:-$(tr -d '[:space:]' < "$root_dir/.dokploy-version")}"
dokploy_image="${DOKPLOY_IMAGE:-dokploy/dokploy:${version}}"
postgres_image="${POSTGRES_IMAGE:-postgres:16.16@sha256:ce81150802644ddfac1db4da9e63be6f2a3818aa6ee98a7a28838aeea65dc37a}"
traefik_image="${TRAEFIK_IMAGE:-traefik:v3.8.0}"
owner_email="${OWNER_EMAIL:-acc-owner@example.com}"
# Dokploy requires upper and lower case letters, a digit and a symbol.
owner_password="${OWNER_PASSWORD:-Acc-$(openssl rand -hex 16)-Z9}"
base_url="http://127.0.0.1:3000"

log() { printf '==> %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }

for bin in docker curl jq openssl; do
  command -v "$bin" >/dev/null 2>&1 || die "$bin is required"
done

sudo_cmd=()
if [ "$(id -u)" -ne 0 ]; then
  sudo_cmd=(sudo)
fi

advertise_addr="${ADVERTISE_ADDR:-$(hostname -I 2>/dev/null | awk '{print $1}')}"
[ -n "$advertise_addr" ] || die "set ADVERTISE_ADDR"

log "Initializing swarm on $advertise_addr"
if [ "$(docker info --format '{{.Swarm.LocalNodeState}}')" != "active" ]; then
  docker swarm init --advertise-addr "$advertise_addr" >/dev/null
fi
docker network inspect dokploy-network >/dev/null 2>&1 ||
  docker network create --driver overlay --attachable dokploy-network >/dev/null

"${sudo_cmd[@]}" mkdir -p /etc/dokploy
"${sudo_cmd[@]}" chmod 755 /etc/dokploy

log "Creating secrets"
if ! docker secret inspect dokploy_postgres_password >/dev/null 2>&1; then
  openssl rand -hex 16 | docker secret create dokploy_postgres_password - >/dev/null
fi
if ! docker secret inspect dokploy_auth_secret >/dev/null 2>&1; then
  openssl rand -hex 32 | docker secret create dokploy_auth_secret - >/dev/null
fi

log "Starting $postgres_image"
docker service inspect dokploy-postgres >/dev/null 2>&1 ||
  docker service create \
    --name dokploy-postgres \
    --constraint 'node.role==manager' \
    --network dokploy-network \
    --env POSTGRES_USER=dokploy \
    --env POSTGRES_DB=dokploy \
    --secret source=dokploy_postgres_password,target=/run/secrets/postgres_password \
    --env POSTGRES_PASSWORD_FILE=/run/secrets/postgres_password \
    --mount type=volume,source=dokploy-postgres,target=/var/lib/postgresql/data \
    --detach \
    "$postgres_image" >/dev/null

log "Starting $dokploy_image"
docker service inspect dokploy >/dev/null 2>&1 ||
  docker service create \
    --name dokploy \
    --replicas 1 \
    --network dokploy-network \
    --mount type=bind,source=/var/run/docker.sock,target=/var/run/docker.sock \
    --mount type=bind,source=/etc/dokploy,target=/etc/dokploy \
    --mount type=volume,source=dokploy,target=/root/.docker \
    --secret source=dokploy_postgres_password,target=/run/secrets/postgres_password \
    --secret source=dokploy_auth_secret,target=/run/secrets/dokploy_auth_secret \
    --publish published=3000,target=3000,mode=host \
    --constraint 'node.role == manager' \
    --env RELEASE_TAG=latest \
    --env POSTGRES_PASSWORD_FILE=/run/secrets/postgres_password \
    --env BETTER_AUTH_SECRET_FILE=/run/secrets/dokploy_auth_secret \
    --detach \
    "$dokploy_image" >/dev/null

log "Waiting for $base_url/api/health"
for i in $(seq 1 120); do
  if curl -fsS "$base_url/api/health" >/dev/null 2>&1; then
    break
  fi
  [ "$i" -eq 120 ] && { docker service logs --tail 100 dokploy >&2 || true; die "Dokploy did not become healthy"; }
  sleep 5
done

# Dokploy writes Traefik's config on first start; start it the way install.sh does.
if ! docker container inspect dokploy-traefik >/dev/null 2>&1; then
  for _ in $(seq 1 30); do
    [ -f /etc/dokploy/traefik/traefik.yml ] && break
    sleep 2
  done
  log "Starting $traefik_image"
  docker run -d \
    --name dokploy-traefik \
    --restart always \
    --network dokploy-network \
    -v /etc/dokploy/traefik/traefik.yml:/etc/traefik/traefik.yml \
    -v /etc/dokploy/traefik/dynamic:/etc/dokploy/traefik/dynamic \
    -v /var/run/docker.sock:/var/run/docker.sock:ro \
    -p 80:80/tcp -p 443:443/tcp -p 443:443/udp \
    "$traefik_image" >/dev/null || log "Traefik did not start; tests that need routing may fail"
fi

cookies="$(mktemp)"
signup_out="$(mktemp)"
trap 'rm -f "$cookies" "$signup_out"' EXIT

# Versions with the GHSA-9hgx-w85w-vrv3 fix require the setup token for the
# first sign-up.
setup_header=()
setup_token="$("${sudo_cmd[@]}" cat /etc/dokploy/setup-token 2>/dev/null || true)"
if [ -n "$setup_token" ]; then
  setup_header=(-H "x-dokploy-setup-token: $setup_token")
fi

log "Creating the owner account"
signup_body="$(jq -n --arg e "$owner_email" --arg p "$owner_password" '{email: $e, password: $p, name: "Acceptance", lastName: "Tests"}')"
status="$(curl -sS -o "$signup_out" -w '%{http_code}' -c "$cookies" \
  -H 'Content-Type: application/json' "${setup_header[@]}" \
  -d "$signup_body" "$base_url/api/auth/sign-up/email")"
case "$status" in
  200 | 201) ;;
  *) log "sign-up returned HTTP $status: $(head -c 300 "$signup_out"); trying to log in" ;;
esac

log "Logging in"
login_body="$(jq -n --arg e "$owner_email" --arg p "$owner_password" '{email: $e, password: $p}')"
# No cookies on sign-in: Better Auth checks the Origin of requests that carry
# them, and 127.0.0.1 is not a trusted origin on a fresh install.
status="$(curl -sS -o "$signup_out" -w '%{http_code}' -c "$cookies" \
  -H 'Content-Type: application/json' \
  -d "$login_body" "$base_url/api/auth/sign-in/email")"
case "$status" in
  200) ;;
  *) die "login returned HTTP $status: $(head -c 300 "$signup_out")" ;;
esac

org_id="$(curl -fsS -b "$cookies" "$base_url/api/organization.active" | jq -r '.id // empty')"
[ -n "$org_id" ] || die "the owner has no active organization"

log "Creating an API key without rate limit"
key_body="$(jq -n --arg o "$org_id" '{name: "acceptance-tests", metadata: {organizationId: $o}, rateLimitEnabled: false}')"
api_key="$(curl -fsS -b "$cookies" -H 'Content-Type: application/json' \
  -d "$key_body" "$base_url/api/user.createApiKey" | jq -r '.key // empty')"
[ -n "$api_key" ] || die "user.createApiKey returned no key"

if [ -n "${GITHUB_ACTIONS:-}" ]; then
  echo "::add-mask::$api_key"
fi
{
  echo "DOKPLOY_URL=$base_url"
  echo "DOKPLOY_API_KEY=$api_key"
} >> "$env_file"
log "Wrote DOKPLOY_URL and DOKPLOY_API_KEY to $env_file"
