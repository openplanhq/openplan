#!/bin/sh
# Waits until openplan's api, executor and web images at $TAG are published
# in $REGISTRY, polling every $INTERVAL seconds for up to $WAIT_SECONDS. Until
# then the sync doesn't start, so pods that run now keep running, rather than
# being replaced by ones that can't pull. A registry that answers 401 is asked
# for an anonymous pull token, as a public GHCR package allows.
set -eu
: "${REGISTRY:?}" "${TAG:?}" "${WAIT_SECONDS:=1800}" "${INTERVAL:=20}"
host=${REGISTRY%%/*}
namespace=${REGISTRY#*/}
accept='application/vnd.oci.image.index.v1+json,application/vnd.docker.distribution.manifest.list.v2+json,application/vnd.oci.image.manifest.v1+json,application/vnd.docker.distribution.manifest.v2+json'

# published <image>: 0 when the tag exists, 1 when it doesn't, 2 for any other
# answer, which the next poll retries.
published() {
  url="https://$host/v2/$namespace/$1/manifests/$TAG"
  headers=$(curl -sS -I -o /dev/null -D - -H "Accept: $accept" "$url") || return 2
  status=$(printf '%s\n' "$headers" | sed -n '1s/^HTTP[^ ]* \([0-9]*\).*/\1/p')
  if [ "$status" = 401 ]; then
    challenge=$(printf '%s\n' "$headers" | tr -d '\r' | sed -n 's/^[Ww][Ww][Ww]-[Aa]uthenticate: *Bearer *//p')
    realm=$(printf '%s' "$challenge" | sed -n 's/.*realm="\([^"]*\)".*/\1/p')
    service=$(printf '%s' "$challenge" | sed -n 's/.*service="\([^"]*\)".*/\1/p')
    token=$(curl -sS "$realm?service=$service&scope=repository:$namespace/$1:pull" | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
    status=$(curl -sS -I -o /dev/null -w '%{http_code}' -H "Accept: $accept" -H "Authorization: Bearer $token" "$url") || return 2
  fi
  case $status in
    200) return 0 ;;
    404) return 1 ;;
    *) echo "$host answered $status for $1:$TAG" >&2; return 2 ;;
  esac
}

start=$(date +%s)
while :; do
  missing=''
  for image in openplan-api openplan-executor openplan-web; do
    published "$image" || missing="$missing $image"
  done
  if [ -z "$missing" ]; then
    echo "published: openplan-api, openplan-executor and openplan-web at $TAG"
    exit 0
  fi
  if [ $(($(date +%s) - start)) -ge "$WAIT_SECONDS" ]; then
    echo "not published after ${WAIT_SECONDS}s:$missing at $TAG" >&2
    exit 1
  fi
  echo "waiting for$missing at $TAG"
  sleep "$INTERVAL"
done
