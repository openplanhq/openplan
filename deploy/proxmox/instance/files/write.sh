#!/bin/sh
# openplan-instance, in the instance's namespace. Applied, so it's the same
# Secret every sync, updated in place. Argo CD doesn't track it, so it never
# prunes it; deleting a preview's namespace deletes it.
set -eu
ns="openplan-$INSTANCE"
kubectl get namespace "$ns" >/dev/null 2>&1 || kubectl create namespace "$ns"
set --
for key in db-user db-password postgres-url valkey-api-password valkey-executor-password \
  valkey-api-url valkey-executor-url s3-access-key-id s3-secret-access-key session-key \
  credential-key oidc-client-secret dex-admin-password dex-admin-hash; do
  set -- "$@" "--from-file=$key=$WORK/$key"
done
# Only once given: an instance without it has only the password sign-in.
github="$WORK/github-client-secret"
if [ -e "$github" ]; then set -- "$@" "--from-file=github-client-secret=$github"; fi
kubectl -n "$ns" create secret generic openplan-instance "$@" --dry-run=client -o yaml | kubectl apply -f -

# Dex reads its admin hash and the GitHub client secret only when it starts,
# so its pod template carries their fingerprint, stamped on every sync:
# unchanged, the patch does nothing; changed (a password or secret set or
# rotated), Dex restarts; missed by a failed sync, the next one stamps it. An
# instance whose Dex isn't there yet is skipped: it starts with these. Any
# other error from the API fails the Job here, rather than leave Dex on an old
# password.
dex=$(kubectl -n "$ns" get deployment dex --ignore-not-found -o name)
if [ -n "$dex" ]; then
  stamp=$({ cat "$WORK/dex-admin-hash"; if [ -e "$github" ]; then cat "$github"; fi; } | sha256sum | cut -c1-64)
  kubectl -n "$ns" patch deployment dex -p "{\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"openplan.run/dex-secrets\":\"$stamp\"}}}}}"
fi
