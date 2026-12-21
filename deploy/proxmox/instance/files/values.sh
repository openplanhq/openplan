#!/bin/sh
# Every value the instance needs, one file per key in $WORK. A value
# openplan-instance already holds is reused, so a sync never rotates a
# password or a key and locks the instance out of its own data; a missing
# one is generated. The exceptions are the admin password and the GitHub
# client secret, when the provisioning template shares them: each is written
# over the instance's own. Only a Secret that isn't there counts as missing:
# any other error from the API stops the setup before anything is generated.
set -eu
: "${INSTANCE:?}" "${WORK:?}"

existing=$(kubectl -n "openplan-$INSTANCE" get secret openplan-instance --ignore-not-found \
  -o go-template='{{range $k, $v := .data}}{{$k}} {{$v}}{{"\n"}}{{end}}')
printf '%s\n' "$existing" | while read -r key value; do
  if [ -n "$key" ]; then printf '%s' "$value" | base64 -d > "$WORK/$key"; fi
done

# One admin password for every instance, when the provisioning template has
# one (owner, 2026-12-20): written over the instance's own on every sync, so
# changing it reaches every instance.
if [ -n "${ADMIN_PASSWORD:-}" ]; then
  printf '%s' "$ADMIN_PASSWORD" > "$WORK/dex-admin-password"
fi
# The GitHub OAuth app's client secret, the same way (#956). Never generated:
# an instance never given one keeps only the password sign-in, and one whose
# secret was removed keeps its last.
if [ -n "${GITHUB_CLIENT_SECRET:-}" ]; then
  printf '%s' "$GITHUB_CLIENT_SECRET" > "$WORK/github-client-secret"
fi

# Letters and digits only, so a password goes into a URL unescaped.
password() { head -c 96 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | head -c 32; }
hexkey() { head -c 32 /dev/urandom | od -An -v -tx1 | tr -d ' \n'; }

for key in db-password valkey-api-password valkey-executor-password s3-secret-access-key \
  oidc-client-secret dex-admin-password; do
  [ -s "$WORK/$key" ] || password > "$WORK/$key"
done
for key in session-key credential-key; do
  [ -s "$WORK/$key" ] || hexkey > "$WORK/$key"
done

# Derived from the instance's name and the values above, so always rewritten.
printf 'openplan_%s' "$INSTANCE" > "$WORK/db-user"
printf 'openplan-%s' "$INSTANCE" > "$WORK/s3-access-key-id"
printf 'postgres://openplan_%s:%s@postgres-rw.postgres.svc.cluster.local:5432/openplan_%s?sslmode=require' \
  "$INSTANCE" "$(cat "$WORK/db-password")" "$INSTANCE" > "$WORK/postgres-url"
printf 'redis://api:%s@valkey:6379/0' "$(cat "$WORK/valkey-api-password")" > "$WORK/valkey-api-url"
printf 'redis://executor:%s@valkey:6379/0' "$(cat "$WORK/valkey-executor-password")" > "$WORK/valkey-executor-url"
