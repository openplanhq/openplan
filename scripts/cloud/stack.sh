#!/usr/bin/env bash
# Runs openplan from this checkout on a machine where the images can't be
# built the usual way: a Claude Code cloud session, whose containers reach the
# network only through the session's proxy.
#
#   scripts/cloud/stack.sh up      start everything, from this checkout
#   scripts/cloud/stack.sh down    stop it
#   scripts/cloud/stack.sh status  what is running
#
# The dependencies (Postgres, Dex, Valkey, Temporal) run in Compose, as
# CONTRIBUTING.md has them. The API and the web app run on the host, from
# source, so they are this branch's code: http://localhost:5173, signing in as
# admin@openplan.local / admin-local-only.
#
# The executor runs in Compose too, built from this checkout over the
# published image (scripts/cloud/executor.Dockerfile). Two things differ from
# a real install, both in scripts/cloud/compose.yaml: its sandboxes have no
# memory, CPU or process limit, because this machine has no cgroup v2 to set
# them with (EXECUTOR_SANDBOX_UNLIMITED), and they reach the network through
# the session's proxy.
set -euo pipefail

repo="$(cd "$(dirname "$0")/../.." && pwd)"
state="${OPENPLAN_CLOUD_STATE:-/tmp/openplan-cloud}"
mkdir -p "$state"
cd "$repo"

# Docker Hub rate-limits a cloud session's shared address; Google's mirror of
# it does not. Each image is tried there first and tagged as Compose names it.
hub_images=(postgres:16-alpine valkey/valkey:8-alpine temporalio/auto-setup:1.28.1)
other_images=(ghcr.io/dexidp/dex:v2.45.1 ghcr.io/openplanhq/openplan-executor:latest)

compose() { docker compose -f docker-compose.yaml -f scripts/cloud/compose.yaml "$@"; }

# Docker's address for this machine, which every container can reach, and the
# port the forwarder to the session's proxy listens on there.
docker_host=172.17.0.1
forward_port=34196
export OPENPLAN_CLOUD_PROXY="http://$docker_host:$forward_port"
export OPENPLAN_CLOUD_ARTIFACTS="$state/artifacts"
export OPENPLAN_CLOUD_CA="${SSL_CERT_FILE:-/etc/ssl/certs/ca-certificates.crt}"

running() { [ -f "$state/$1.pid" ] && kill -0 "$(cat "$state/$1.pid")" 2>/dev/null; }

wait_for() { # name url
  for _ in $(seq 60); do
    if curl -fs --noproxy '*' -o /dev/null "$2"; then return 0; fi
    sleep 1
  done
  echo "$1 did not answer at $2; see $state/$1.log" >&2
  return 1
}

up() {
  if ! docker info >/dev/null 2>&1; then
    nohup dockerd >"$state/dockerd.log" 2>&1 &
    echo $! >"$state/dockerd.pid"
    for _ in $(seq 30); do docker info >/dev/null 2>&1 && break; sleep 1; done
    docker info >/dev/null
  fi

  # The issuer's name, for the API on the host. A browser resolves *.localhost
  # itself; Go asks the resolver.
  grep -q 'dex\.localhost' /etc/hosts || echo '127.0.0.1 dex.localhost' >>/etc/hosts

  [ -f .env ] || cp .env.example .env

  # Owned and set-group-id as Dockerfile.executor makes the directory, so what
  # a sandbox writes the API can read and the other way round.
  mkdir -p "$OPENPLAN_CLOUD_ARTIFACTS"
  chown 10001:10001 "$OPENPLAN_CLOUD_ARTIFACTS"
  chmod 2770 "$OPENPLAN_CLOUD_ARTIFACTS"

  for image in "${hub_images[@]}"; do
    docker image inspect "$image" >/dev/null 2>&1 && continue
    if docker pull -q "mirror.gcr.io/$image" >/dev/null; then
      docker tag "mirror.gcr.io/$image" "$image"
    else
      docker pull -q "$image" >/dev/null
    fi
  done
  for image in "${other_images[@]}"; do
    docker image inspect "$image" >/dev/null 2>&1 || docker pull -q "$image" >/dev/null
  done
  compose up -d --wait --pull never postgres dex valkey
  # A Temporal that starts on a new address can't join the cluster its last
  # run recorded, and exits a minute later. It is the only member, so the
  # record is safe to drop. On a first start the table isn't there yet.
  if [ -z "$(compose ps -q --status running temporal)" ]; then
    compose exec -T postgres psql -q -U "${OPENPLAN_DB_USER:-openplan}" -d temporal \
      -c 'delete from cluster_membership' >/dev/null 2>&1 || true
  fi
  compose up -d --wait --pull never temporal

  if ! running api; then
    go build -o "$state/openplan-api" ./cmd/api
    (
      set -a; . ./.env; set +a
      # The store the executor's containers mount, whatever .env names.
      export ARTIFACT_STORE_KIND=filesystem ARTIFACT_STORE_FILESYSTEM_ROOT="$OPENPLAN_CLOUD_ARTIFACTS"
      # Dex is on this machine, not behind the session's proxy.
      export NO_PROXY="${NO_PROXY:-},localhost,.localhost" no_proxy="${no_proxy:-},localhost,.localhost"
      nohup "$state/openplan-api" >"$state/api.log" 2>&1 &
      echo $! >"$state/api.pid"
    )
  fi
  wait_for api http://localhost:8081/healthz

  if ! running web; then
    [ -d web/node_modules ] || (cd web && npm ci --no-audit --no-fund >"$state/npm.log" 2>&1)
    (
      cd web
      nohup npx vite --host 127.0.0.1 >"$state/web.log" 2>&1 &
      echo $! >"$state/web.pid"
    )
  fi
  wait_for web http://127.0.0.1:5173/

  if ! running forward; then
    proxy="${HTTPS_PROXY:-${https_proxy:-}}"
    proxy="${proxy#*://}"
    [ -n "$proxy" ] || { echo "no HTTPS_PROXY to forward the executor to" >&2; return 1; }
    nohup python3 scripts/cloud/forward.py "$docker_host" "$forward_port" "${proxy%%:*}" "${proxy##*:}" >"$state/forward.log" 2>&1 &
    echo $! >"$state/forward.pid"
  fi
  mkdir -p "$state/executor"
  CGO_ENABLED=0 go build -trimpath -o "$state/executor/openplan-executor" ./cmd/executor
  cp scripts/cloud/executor.Dockerfile "$state/executor/Dockerfile"
  docker build -q -t openplan-executor:cloud "$state/executor" >/dev/null
  compose up -d --no-build --pull never executor

  echo "openplan is up at http://localhost:5173 (API on :8081). Logs in $state."
}

down() {
  for name in web api forward; do
    if running "$name"; then kill "$(cat "$state/$name.pid")"; fi
    rm -f "$state/$name.pid"
  done
  docker info >/dev/null 2>&1 && compose down
}

status() {
  for name in api web forward; do
    if running "$name"; then echo "$name: running"; else echo "$name: stopped"; fi
  done
  docker info >/dev/null 2>&1 && compose ps --format 'table {{.Service}}\t{{.Status}}'
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  status) status ;;
  *) echo "usage: $0 up|down|status" >&2; exit 2 ;;
esac
