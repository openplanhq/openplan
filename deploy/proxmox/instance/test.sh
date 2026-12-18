#!/bin/sh
# Renders the instance chart and checks what each instance must get: the
# wiring to openplan's chart, its own services, and the setup and cleanup
# Jobs. POSIX sh, like scripts/helm-check.sh, so it runs in alpine/helm.
set -eu

chart=deploy/proxmox/instance
values=$chart/ci/values.yaml
helm dependency build "$chart" >/dev/null

render() { helm template openplan-ci "$chart" -n openplan-ci -f "$values" "$@"; }
# A preview, pr1, with the values its Application passes.
preview() {
  helm template openplan-pr1 "$chart" -n openplan-pr1 -f "$values" \
    --set instance=pr1 --set preview=true --set openplan.s3.bucket=openplan-pr1 \
    --set openplan.ingress.host=pr1.live.openplan.run \
    --set openplan.oidc.issuerURL=https://pr1.live.openplan.run/dex "$@"
}
fail() { echo "FAIL: $*"; exit 1; }
has() { printf '%s\n' "$1" | grep -qF -- "$2"; }
# A whole line, indentation included, so an addition at its end is caught.
line() { printf '%s\n' "$1" | grep -qxF -- "$2"; }
# Consecutive lines, as one string: grep -F would OR a pattern's lines.
block() { printf '%s\n' "$1" | tr '\n' '\001' | grep -qF -- "$(printf '%s' "$2" | tr '\n' '\001')"; }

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

# no_reservations: nothing reserves CPU or memory (owner, 2026-12-17), so
# prod and previews fit the cluster.
if render | grep -qE '^ +(cpu|memory): "?2(Gi)?"?$'; then fail "a pod reserves openplan's chart defaults"; fi
has "$api" 'value: "true"' && has "$api" 'value: "us-east-1"' || fail "S3 isn't path-style in us-east-1"

# image_tag_required: openplan's chart would fall back to an image that
# doesn't exist.
if out=$(render --set openplan.image.tag= 2>&1); then fail "an empty image tag rendered"; fi
has "$out" 'openplan.image.tag is required' || fail "an empty image tag failed without naming it: $out"

# prod_is_never_a_preview: a preview gets a cleanup hook that drops its data.
if out=$(render --set instance=prod --set preview=true --set openplan.s3.bucket=openplan-prod 2>&1); then fail "prod rendered as a preview"; fi
has "$out" 'a preview is named pr<N>' || fail "prod as a preview failed without saying why: $out"
# preview_host_follows_name: two previews on one host would shadow each other.
if out=$(render --set instance=pr2 --set preview=true --set openplan.s3.bucket=openplan-pr2 2>&1); then fail "a preview on another's host rendered"; fi
has "$out" "a preview's host starts with pr2." || fail "a preview on another's host failed without saying why: $out"

# instance_name_validated: the name goes into SQL, Secrets and hostnames.
if out=$(render --set 'instance=a;b' 2>&1); then fail "instance=a;b rendered"; fi
has "$out" 'instance must be' || fail "instance=a;b failed without naming instance: $out"
long=a1234567890123456789012345678901
if out=$(render --set "instance=$long" 2>&1); then fail "a 32-character instance rendered"; fi
has "$out" 'instance must be' || fail "a 32-character instance failed without naming instance: $out"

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
ns=$(preview --show-only templates/namespace.yaml)
has "$ns" 'name: openplan-pr1' || fail "a preview doesn't own its Namespace"
has "$ns" 'argocd.argoproj.io/sync-wave: "-2"' || fail "a preview's Namespace isn't created first"

# temporal_uses_its_databases: the instance's own two, on the shared Postgres,
# which the setup Job made (the role can't create databases).
temporal=$(render --show-only templates/temporal.yaml)
for want in 'image: temporalio/auto-setup:1.28.1' 'value: postgres12' 'value: "temporal_ci"' \
  'value: "temporal_visibility_ci"' 'value: postgres-rw.postgres.svc.cluster.local' \
  'key: db-user' 'key: db-password'; do
  has "$temporal" "$want" || fail "Temporal lacks $want"
done
block "$temporal" "$(printf '            - name: SKIP_DB_CREATE\n              value: "true"')" || fail "Temporal would try to create its databases"
# One idle Temporal at default pool sizes holds ~43 of the shared Postgres's
# 100 connections, so prod and two previews would run it out.
for pool in 'SQL_MAX_CONNS:"5"' 'SQL_MAX_IDLE_CONNS:"2"' 'SQL_VIS_MAX_CONNS:"2"' 'SQL_VIS_MAX_IDLE_CONNS:"1"'; do
  block "$temporal" "$(printf '            - name: %s\n              value: %s' "${pool%%:*}" "${pool#*:}")" || fail "Temporal's pool lacks $pool"
done

# valkey_acl_users: compose's two users, so the executor can only append.
valkey=$(render --show-only templates/valkey.yaml)
has "$valkey" 'image: valkey/valkey:8.1.10-alpine' || fail "Valkey isn't the pinned image"
has "$valkey" '--user default off' || fail "Valkey's default user is on"
line "$valkey" '              --user api on ">$VALKEY_API_PASSWORD" "~runlog:*" +ping +xread +xrange +xrevrange +xadd +expire' || fail "Valkey's api user isn't compose's"
line "$valkey" '              --user executor on ">$VALKEY_EXECUTOR_PASSWORD" "~runlog:*" +ping +xadd +expire' || fail "Valkey's executor user isn't compose's"
[ "$(printf '%s\n' "$valkey" | grep -c -- '^ *--user ')" = 3 ] || fail "Valkey has users beyond default, api and executor"
has "$valkey" 'key: valkey-api-password' || fail "Valkey's api password isn't the instance's"
has "$valkey" 'key: valkey-executor-password' || fail "Valkey's executor password isn't the instance's"

# dex_config: the issuer the api checks byte for byte, its own database,
# openplan's client, and the one admin.
dex=$(render --show-only templates/dex.yaml)
for want in 'image: ghcr.io/dexidp/dex:v2.45.1' 'issuer: https://ci.live.openplan.run/dex' \
  'database: dex_ci' '- https://ci.live.openplan.run/v1/auth/callback' 'secretEnv: OIDC_CLIENT_SECRET' \
  'hashFromEnv: DEX_ADMIN_HASH' 'userID: 7c4b2f0e-3d1a-4e8b-9f6c-2a5d8e1b0c47' 'email: admin@openplan.local' \
  'key: dex-admin-hash' 'key: oidc-client-secret'; do
  has "$dex" "$want" || fail "Dex lacks $want"
done
# Dex doesn't expand env in hash: a literal $DEX_ADMIN_HASH stops it starting.
if has "$dex" 'hash: $'; then fail "Dex's admin hash is an env reference Dex won't expand"; fi
# nindent leaves the blank line four spaces wide; YAML doesn't care.
block "$(printf '%s\n' "$dex" | sed 's/ *$//')" "$(printf '        redirectURIs:\n          - https://ci.live.openplan.run/v1/auth/callback\n\n    enablePasswordDB: true')" || fail "Dex's redirects aren't exactly openplan's callback"

# dex_ingress: /dex on the instance's host, through Traefik's default
# certificate.
dexing=$(render --show-only templates/dex-ingress.yaml)
for want in 'ingressClassName: traefik' '"ci.live.openplan.run"' 'path: /dex' 'pathType: Prefix'; do
  has "$dexing" "$want" || fail "Dex's Ingress lacks $want"
done
if has "$dexing" 'secretName'; then fail "Dex's Ingress names a TLS Secret"; fi

# networkpolicy: Temporal and Valkey have no access control, and a template's
# sandbox reaches whatever its executor reaches, so only the instance's own
# pods may connect. Dex also takes Traefik, for the browser.
np=$(render --show-only templates/networkpolicy.yaml)
for name in temporal valkey dex; do
  has "$np" "name: $name" || fail "no NetworkPolicy for $name"
done
[ "$(printf '%s\n' "$np" | grep -c 'namespaceSelector')" = 1 ] || fail "more than Dex takes another namespace"
has "$np" 'kubernetes.io/metadata.name: traefik' || fail "Dex doesn't take Traefik"
if has "$np" 'ipBlock'; then fail "a NetworkPolicy takes an address range"; fi
for name in temporal valkey dex; do
  # The policy must select the Deployment's pods, or it guards nothing.
  block "$np" "$(printf '  podSelector:\n    matchLabels:\n      app.kubernetes.io/name: %s\n      app.kubernetes.io/instance: openplan-ci\n  policyTypes: [Ingress]' "$name")" || fail "the $name policy doesn't select $name's pods"
  block "$(render --show-only "templates/$name.yaml")" "$(printf '    matchLabels:\n      app.kubernetes.io/name: %s\n      app.kubernetes.io/instance: openplan-ci' "$name")" || fail "$name's Deployment doesn't select what its policy does"
done

# setup_is_a_sync_hook: before the workloads, as the service account the
# provisioning template made, in the namespace holding the admin credentials.
setup=$(render --show-only templates/setup-job.yaml)
for want in 'name: openplan-ci-setup' 'namespace: openplan-provisioning' 'argocd.argoproj.io/hook: Sync' \
  'argocd.argoproj.io/sync-wave: "-1"' 'argocd.argoproj.io/hook-delete-policy: BeforeHookCreation' \
  'serviceAccountName: openplan-provisioner' 'name: postgres-provisioner' 'name: minio-root'; do
  has "$setup" "$want" || fail "the setup Job lacks $want"
done

# prod_has_no_cleanup / preview_cleanup: deleting prod's Application must
# never drop its data.
if render | grep -q 'hook: PostDelete'; then fail "a non-preview renders a cleanup hook"; fi
cleanup=$(render --set preview=true --show-only templates/cleanup-job.yaml)
for want in 'name: openplan-ci-cleanup' 'namespace: openplan-provisioning' 'argocd.argoproj.io/hook: PostDelete'; do
  has "$cleanup" "$want" || fail "the cleanup Job lacks $want"
done

# reuses_existing_secret: a sync reuses every value openplan-instance holds,
# so nothing rotates; with none, it makes them all; an API error stops it
# rather than generating values that would overwrite the real ones.
tmp=$(mktemp -d)
mkdir -p "$tmp/bin" "$tmp/work"
cat > "$tmp/bin/kubectl" <<'STUB'
#!/bin/sh
case "$STUB" in
  existing) printf 'db-password %s\nsession-key %s\n' "$(printf oldpassword | base64)" "$(printf oldkey | base64)" ;;
  none) ;;
  error) echo "the server is unavailable" >&2; exit 1 ;;
esac
STUB
chmod +x "$tmp/bin/kubectl"
values() { STUB=$1 PATH="$tmp/bin:$PATH" INSTANCE=ci WORK=$2 sh "$chart/files/values.sh"; }
values existing "$tmp/work"
[ "$(cat "$tmp/work/db-password")" = oldpassword ] || fail "an existing db-password was replaced"
[ "$(cat "$tmp/work/session-key")" = oldkey ] || fail "an existing session-key was replaced"
has "$(cat "$tmp/work/postgres-url")" 'openplan_ci:oldpassword@postgres-rw.postgres.svc.cluster.local:5432/openplan_ci' || fail "postgres-url doesn't follow db-password"
mkdir "$tmp/fresh"
values none "$tmp/fresh"
for k in db-user db-password postgres-url valkey-api-password valkey-executor-password valkey-api-url \
  valkey-executor-url s3-access-key-id s3-secret-access-key session-key credential-key oidc-client-secret dex-admin-password; do
  [ -s "$tmp/fresh/$k" ] || fail "a fresh instance has no $k"
done
[ "$(wc -c < "$tmp/fresh/session-key")" -eq 64 ] || fail "the session key isn't 32 bytes of hex"
[ "$(cat "$tmp/fresh/db-user")" = openplan_ci ] || fail "db-user isn't openplan_ci"
[ "$(cat "$tmp/fresh/s3-access-key-id")" = openplan-ci ] || fail "s3-access-key-id isn't openplan-ci"
[ "$(cat "$tmp/fresh/db-password")" != "$(cat "$tmp/fresh/valkey-api-password")" ] || fail "two passwords are the same"
mkdir "$tmp/failed"
if values error "$tmp/failed" 2>/dev/null; then fail "an API error didn't stop the setup"; fi
[ ! -e "$tmp/failed/db-password" ] || fail "an API error still generated values"
rm -rf "$tmp"

echo "instance chart: ok"
