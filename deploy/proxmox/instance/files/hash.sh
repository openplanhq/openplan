#!/bin/sh
# Dex's admin password as bcrypt, for Dex's hashFromEnv, which takes it raw
# or base64-encoded. Kept when openplan-instance already has it.
set -eu
[ -s "$WORK/dex-admin-hash" ] && exit 0
htpasswd -nbBC 10 admin "$(cat "$WORK/dex-admin-password")" | cut -d: -f2 | tr -d '\n' | base64 | tr -d '\n' > "$WORK/dex-admin-hash"
