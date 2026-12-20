#!/bin/sh
# Dex's admin password as bcrypt, for Dex's hashFromEnv, which takes it raw
# or base64-encoded. An existing hash is kept while it still matches the
# password. When the password changed (the shared admin password, set or
# rotated), a new hash is made, and $WORK/dex-restart asks write.sh to
# restart Dex, which reads the hash only when it starts. The password goes
# to htpasswd on stdin, never as an argument.
set -eu
password="$WORK/dex-admin-password"
if [ -s "$WORK/dex-admin-hash" ]; then
  printf 'admin:%s\n' "$(base64 -d < "$WORK/dex-admin-hash")" > "$WORK/htpasswd"
  if htpasswd -vi "$WORK/htpasswd" admin < "$password" >/dev/null 2>&1; then
    exit 0
  fi
  touch "$WORK/dex-restart"
fi
hash=$(htpasswd -niBC 10 admin < "$password" | cut -d: -f2 | tr -d '\n')
if [ -z "$hash" ]; then
  echo "htpasswd made no hash" >&2
  exit 1
fi
printf '%s' "$hash" | base64 | tr -d '\n' > "$WORK/dex-admin-hash"
