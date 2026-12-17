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
kubectl -n "$ns" create secret generic openplan-instance "$@" --dry-run=client -o yaml | kubectl apply -f -
