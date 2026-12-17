#!/bin/sh
# Renders the instance chart and checks what each instance must get: the
# wiring to openplan's chart, its own services, and the setup and cleanup
# Jobs. POSIX sh, like scripts/helm-check.sh, so it runs in alpine/helm.
set -eu

chart=deploy/proxmox/instance
values=$chart/ci/values.yaml
helm dependency build "$chart" >/dev/null

render() { helm template openplan-ci "$chart" -n openplan-ci -f "$values" "$@"; }
fail() { echo "FAIL: $*"; exit 1; }
has() { printf '%s\n' "$1" | grep -qF -- "$2"; }

helm lint --strict "$chart" -f "$values" --namespace openplan-ci >/dev/null

# subchart_wired: openplan's chart gets the instance's own services, Secret,
# bucket, issuer and host.
api=$(render --show-only charts/openplan/templates/api-deployment.yaml)
for want in \
  'value: "temporal:7233"' \
  'name: openplan-instance' \
  'key: postgres-url' \
  'key: valkey-api-url' \
  'key: s3-access-key-id' \
  'key: s3-secret-access-key' \
  'key: oidc-client-secret' \
  'key: session-key' \
  'key: credential-key' \
  'value: "openplan-ci"' \
  'value: "http://minio.minio.svc.cluster.local:9000"' \
  'value: "https://ci.live.openplan.run/dex"' \
  'value: "openplan-api"' \
  'value: "CiQ3YzRiMmYwZS0zZDFhLTRlOGItOWY2Yy0yYTVkOGUxYjBjNDcSBWxvY2Fs"' \
  'value: "https://ci.live.openplan.run"'; do
  has "$api" "$want" || fail "the api isn't wired with $want"
done
executor=$(render --show-only charts/openplan/templates/executor-deployment.yaml)
has "$executor" 'key: valkey-executor-url' || fail "the executor isn't wired to its Valkey user"
ingress=$(render --show-only charts/openplan/templates/ingress.yaml)
has "$ingress" 'ingressClassName: traefik' || fail "openplan's Ingress isn't Traefik's"
has "$ingress" '"ci.live.openplan.run"' || fail "openplan's Ingress isn't on the instance's host"
if has "$ingress" 'secretName'; then fail "openplan's Ingress names a TLS Secret; Traefik's default certificate serves it"; fi

# instance_name_validated: the name goes into SQL, Secrets and hostnames.
if out=$(render --set 'instance=a;b' 2>&1); then fail "instance=a;b rendered"; fi
has "$out" 'instance must be' || fail "instance=a;b failed without naming instance: $out"

# wiring_checked: a host, bucket or namespace that doesn't follow instance
# would point the instance at another's data.
if out=$(render --set openplan.s3.bucket=openplan-prod 2>&1); then fail "a mismatched bucket rendered"; fi
has "$out" 'openplan.s3.bucket must be openplan-ci' || fail "a mismatched bucket failed without naming it: $out"
if out=$(render --set openplan.oidc.issuerURL=https://x/dex 2>&1); then fail "a mismatched issuer rendered"; fi
has "$out" 'openplan.oidc.issuerURL must be https://ci.live.openplan.run/dex' || fail "a mismatched issuer failed without naming it: $out"
if out=$(helm template openplan-ci "$chart" -n default -f "$values" 2>&1); then fail "a release outside openplan-ci rendered"; fi
has "$out" 'namespace openplan-ci' || fail "the wrong namespace failed without naming it: $out"

# prod_has_no_namespace / preview_owns_namespace: deleting a preview deletes
# its namespace; nothing deletes prod's.
if render | grep -q '^kind: Namespace'; then fail "a non-preview renders its Namespace"; fi
ns=$(render --set preview=true --show-only templates/namespace.yaml)
has "$ns" 'name: openplan-ci' || fail "a preview doesn't own its Namespace"
has "$ns" 'argocd.argoproj.io/sync-wave: "-2"' || fail "a preview's Namespace isn't created first"

echo "instance chart: ok"
