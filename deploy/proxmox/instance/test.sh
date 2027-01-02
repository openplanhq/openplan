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
  'value: "https://ci.live.openplan.run"'; do
  has "$api" "$want" || fail "the api isn't wired with $want"
done
# first_admins: the agents' account and the owner's GitHub account are admins
# from an instance's first start, with nobody running anything. Prod has admins
# already and names none.
block "$api" "$(printf '            - name: OPENPLAN_FIRST_ADMIN_IDS\n              value: "CiQ3YzRiMmYwZS0zZDFhLTRlOGItOWY2Yy0yYTVkOGUxYjBjNDcSBWxvY2Fs Cgg0ODAxMTc2MhIGZ2l0aHVi"')" || fail "an instance's first admins aren't the agents and the owner"
# What Argo CD passes for prod, from its own Application.
prod=$(awk '/- name:/ { name = $3 } /value:/ && name { gsub(/"/, "", $2); print "--set " name "=" $2; name = "" }' deploy/proxmox/argocd/apps/prod.yaml)
# shellcheck disable=SC2086 # one word per parameter on purpose
prodapi=$(helm template openplan-prod "$chart" -n openplan-prod $prod --show-only charts/openplan/templates/api-deployment.yaml)
has "$prodapi" 'value: "https://live.openplan.run"' || fail "prod's parameters didn't reach the chart"
if has "$prodapi" OPENPLAN_FIRST_ADMIN_IDS; then fail "prod names first admins"; fi
# workload_identity_issuer: every AWS role prod's runs sign in to trusts this
# exact URL, so changing it locks them all out. Only prod names it: another
# instance signs with a key of its own, which isn't published there.
block "$prodapi" "$(printf '            - name: OPENPLAN_WORKLOAD_IDENTITY_ISSUER\n              value: "https://pub-fc2be57f49d84f7b88107a28b90317f7.r2.dev/prod"')" || fail "prod's workload identity issuer changed"
if has "$api" OPENPLAN_WORKLOAD_IDENTITY_ISSUER; then fail "an instance other than prod names prod's workload identity issuer"; fi
if out=$(render --set openplan.api.rootSubject=CiQ3YzRi 2>&1); then fail "an instance rendered with the old root setting"; fi
has "$out" 'api.rootSubject is no longer used' || fail "the old root setting failed without saying why: $out"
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

# preview_member: a preview has a second account, with no role, to see what
# someone without access sees (#1007). The same password opens it. Prod has
# the one admin.
block "$(preview --show-only templates/dex.yaml)" "$(printf '      - email: member@openplan.local\n        hashFromEnv: DEX_ADMIN_HASH\n        username: member\n        name: openplan member\n        userID: e4208148-b8ee-4dee-8afa-6d433724d5a9')" || fail "a preview has no account without a role"
if has "$dex" 'member@openplan.local'; then fail "prod has the account previews are tested with"; fi

# github_connector: with an OAuth app's client ID, Dex signs in with GitHub
# too (#956), on the instance's own callback. The id is github everywhere: it's
# part of every GitHub user's sub, so one person has one id on prod and on each
# preview. The secret is optional, so Dex starts before it arrives. The
# client ID is quoted: an older app's all-hex one could read as a number.
gh=$(render --set github.clientID=Ov23liTESTTESTTESTTE --show-only templates/dex.yaml)
block "$gh" "$(printf '    connectors:\n      - type: github\n        id: github\n        name: GitHub\n        config:\n          clientID: "Ov23liTESTTESTTESTTE"\n          clientSecret: $GITHUB_CLIENT_SECRET\n          redirectURI: https://ci.live.openplan.run/dex/callback')" || fail "Dex's GitHub connector isn't the instance's"
block "$gh" "$(printf '            - name: GITHUB_CLIENT_SECRET\n              valueFrom:\n                secretKeyRef: {name: openplan-instance, key: github-client-secret, optional: true}')" || fail "Dex doesn't read the GitHub client secret, optionally"
ghpr=$(preview --set github.clientID=Ov23liTESTTESTTESTTE --show-only templates/dex.yaml)
for want in '        id: github' '          redirectURI: https://pr1.live.openplan.run/dex/callback'; do
  line "$ghpr" "$want" || fail "a preview's GitHub connector lacks $want"
done
# no_github_connector: without a client ID, only the password sign-in.
nogh=$(render --set github.clientID= --show-only templates/dex.yaml)
if has "$nogh" 'connectors:' || has "$nogh" 'GITHUB_CLIENT_SECRET'; then fail "Dex has a GitHub connector with no client ID"; fi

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

# signs_in_to_its_own_database: CloudNativePG revokes PUBLIC's CONNECT on
# postgres, so the provisioner signs in to the database it owns.
db=$(printf '            - name: PGDATABASE\n              value: provisioner')
block "$setup" "$db" || fail "the setup Job doesn't sign in to the provisioner's database"

# each_container_runs_its_script: a swapped or misnamed file would run the
# cleanup's DROPs on every sync, or an empty script that "succeeds".
# q quotes a file as Helm's quote does, for scripts of printable ASCII.
q() { printf '"%s"' "$(sed -e 's/\\/\\\\/g' -e 's/"/\\"/g' "$1" | awk '{printf "%s\\n", $0}')"; }
runs() {
  block "$1" "$(printf '        - name: %s\n          image: %s\n          command: ["sh", "-c", %s]' "$2" "$3" "$(q "$chart/files/$4")")" ||
    fail "the $5 Job's $2 container doesn't run $4"
}
# images_gate: before anything syncs, a PreSync Job waits until the api,
# executor and web images at this instance's tag are published, so a sync
# never replaces running pods with ones that can't pull.
gate=$(render --show-only templates/images-job.yaml)
for want in 'name: openplan-ci-images' 'namespace: openplan-provisioning' 'argocd.argoproj.io/hook: PreSync' \
  'argocd.argoproj.io/hook-delete-policy: BeforeHookCreation'; do
  has "$gate" "$want" || fail "the images gate lacks $want"
done
runs "$gate" wait alpine/k8s:1.33.5 images-wait.sh images
block "$gate" "$(printf '            - name: REGISTRY\n              value: "ghcr.io/openplanhq"\n            - name: TAG\n              value: "sha-ci"')" || fail "the images gate doesn't check openplan's registry at the instance's tag"
pgate=$(preview --show-only templates/images-job.yaml)
has "$pgate" 'name: openplan-pr1-images' || fail "a preview has no images gate"
# images_gate_wait: 30 minutes for prod and 10 for a preview, whose sync holds
# up its next commit and its deletion. The Job outlives the script's wait by a
# minute, so the script's message is what fails it.
waits() { block "$1" "$(printf '            - name: WAIT_SECONDS\n              value: "%s"' "$2")" && has "$1" "activeDeadlineSeconds: $3"; }
waits "$gate" 1800 1860 || fail "prod's images gate doesn't wait 30 minutes"
waits "$pgate" 600 660 || fail "a preview's images gate doesn't wait 10 minutes"

# prod_has_no_cleanup / preview_cleanup: deleting prod's Application must
# never drop its data.
if render | grep -q 'hook: PostDelete'; then fail "a non-preview renders a cleanup hook"; fi
cleanup=$(preview --show-only templates/cleanup-job.yaml)
for want in 'name: openplan-pr1-cleanup' 'namespace: openplan-provisioning' 'argocd.argoproj.io/hook: PostDelete'; do
  has "$cleanup" "$want" || fail "the cleanup Job lacks $want"
done
block "$cleanup" "$db" || fail "the cleanup Job doesn't sign in to the provisioner's database"

runs "$setup" values alpine/k8s:1.33.5 values.sh setup
block "$setup" "$(printf '            - name: ADMIN_PASSWORD\n              valueFrom:\n                secretKeyRef: {name: admin-login, key: password, optional: true}')" || fail "the setup Job doesn't read the shared admin password"
block "$setup" "$(printf '            - name: GITHUB_CLIENT_SECRET\n              valueFrom:\n                secretKeyRef: {name: github-login, key: client-secret, optional: true}')" || fail "the setup Job doesn't read the shared GitHub client secret"
runs "$setup" hash httpd:2.4-alpine hash.sh setup
runs "$setup" postgres ghcr.io/cloudnative-pg/postgresql:16 postgres-setup.sh setup
runs "$setup" minio alpine/k8s:1.33.5 minio-setup.sh setup
runs "$setup" secret alpine/k8s:1.33.5 write.sh setup
runs "$cleanup" postgres ghcr.io/cloudnative-pg/postgresql:16 postgres-cleanup.sh cleanup
runs "$cleanup" minio alpine/k8s:1.33.5 minio-cleanup.sh cleanup
for drop in 'DROP DATABASE' 'DROP ROLE' 'rb --force' 'admin user rm'; do
  if render | grep -qF "$drop"; then fail "a non-preview renders $drop"; fi
done

# reuses_existing_secret: a sync reuses every value openplan-instance holds,
# so nothing rotates; with none, it makes them all; an API error stops it
# rather than generating values that would overwrite the real ones.
tmp=$(mktemp -d)
mkdir -p "$tmp/bin" "$tmp/work"
cat > "$tmp/bin/kubectl" <<'STUB'
#!/bin/sh
case "$STUB" in
  # Each kept value is old-<key>.
  existing) for k in db-password valkey-api-password valkey-executor-password s3-secret-access-key oidc-client-secret dex-admin-password session-key credential-key dex-admin-hash github-client-secret; do printf '%s %s\n' "$k" "$(printf 'old-%s' "$k" | base64)"; done ;;
  none) ;;
  error) echo "the server is unavailable" >&2; exit 1 ;;
esac
STUB
chmod +x "$tmp/bin/kubectl"
values() { STUB=$1 PATH="$tmp/bin:$PATH" INSTANCE=ci WORK=$2 ADMIN_PASSWORD=${3:-} GITHUB_CLIENT_SECRET=${4:-} sh "$chart/files/values.sh"; }
values existing "$tmp/work"
for k in db-password valkey-api-password valkey-executor-password s3-secret-access-key oidc-client-secret dex-admin-password session-key credential-key dex-admin-hash github-client-secret; do
  [ "$(cat "$tmp/work/$k")" = "old-$k" ] || fail "an existing $k was replaced"
done
has "$(cat "$tmp/work/postgres-url")" 'openplan_ci:old-db-password@postgres-rw.postgres.svc.cluster.local:5432/openplan_ci' || fail "postgres-url doesn't follow db-password"
# shared_admin_password: provisioning's admin-login, when set, is every
# instance's admin password (owner, 2026-12-20), written over the instance's
# own on every sync so a change reaches them all.
mkdir "$tmp/shared"
values existing "$tmp/shared" shared-password-1234
[ "$(cat "$tmp/shared/dex-admin-password")" = shared-password-1234 ] || fail "the shared admin password didn't replace the instance's"
[ "$(cat "$tmp/shared/db-password")" = old-db-password ] || fail "the shared admin password disturbed other values"
mkdir "$tmp/shared-fresh"
values none "$tmp/shared-fresh" shared-password-1234
[ "$(cat "$tmp/shared-fresh/dex-admin-password")" = shared-password-1234 ] || fail "a fresh instance didn't take the shared admin password"
# github_client_secret: provisioning's github-login, when set, is written over
# the instance's own on every sync, like the admin password (#956).
mkdir "$tmp/github"
values existing "$tmp/github" "" github-secret-2
[ "$(cat "$tmp/github/github-client-secret")" = github-secret-2 ] || fail "the shared GitHub client secret didn't replace the instance's"

# admin_hash: hash.sh keeps a hash that still matches the password, replaces
# a stale one, makes a fresh one, and fails rather than write an empty hash. The stub htpasswd's VERIFY says
# whether the password matches; its new hash is $2y$10$newhash.
mkdir "$tmp/htpw"
cat > "$tmp/htpw/htpasswd" <<'STUB'
#!/bin/sh
case "$1" in
  -vi) cat >/dev/null; [ "$VERIFY" = ok ] && exit 0; exit 3 ;;
  -niBC) cat >/dev/null; [ "$VERIFY" = empty ] || printf 'admin:$2y$10$newhash\n' ;;
  *) echo "unexpected htpasswd $*" >&2; exit 2 ;;
esac
STUB
chmod +x "$tmp/htpw/htpasswd"
old_hash=$(printf '%s' '$2y$10$oldhash' | base64)
new_hash=$(printf '%s' '$2y$10$newhash' | base64)
admin_hash() {
  mkdir -p "$tmp/h-$1"
  printf 'a-password' > "$tmp/h-$1/dex-admin-password"
  [ "$2" = fresh ] || printf '%s' "$old_hash" > "$tmp/h-$1/dex-admin-hash"
  VERIFY=$1 PATH="$tmp/htpw:$PATH" WORK="$tmp/h-$1" sh "$chart/files/hash.sh"
}
admin_hash ok existing
[ "$(cat "$tmp/h-ok/dex-admin-hash")" = "$old_hash" ] || fail "a hash that matches the password was replaced"
admin_hash no existing
[ "$(cat "$tmp/h-no/dex-admin-hash")" = "$new_hash" ] || fail "a stale hash was kept"
admin_hash fresh fresh
[ "$(cat "$tmp/h-fresh/dex-admin-hash")" = "$new_hash" ] || fail "a fresh instance got no hash"
if admin_hash empty fresh 2>/dev/null; then fail "an empty hash was written"; fi
mkdir "$tmp/fresh"
values none "$tmp/fresh"
for k in db-user db-password postgres-url valkey-api-password valkey-executor-password valkey-api-url \
  valkey-executor-url s3-access-key-id s3-secret-access-key session-key credential-key oidc-client-secret dex-admin-password; do
  [ -s "$tmp/fresh/$k" ] || fail "a fresh instance has no $k"
done
[ "$(wc -c < "$tmp/fresh/session-key")" -eq 64 ] || fail "the session key isn't 32 bytes of hex"
[ ! -e "$tmp/fresh/github-client-secret" ] || fail "an instance never given a GitHub client secret has one"
[ "$(cat "$tmp/fresh/db-user")" = openplan_ci ] || fail "db-user isn't openplan_ci"
[ "$(cat "$tmp/fresh/s3-access-key-id")" = openplan-ci ] || fail "s3-access-key-id isn't openplan-ci"
[ "$(cat "$tmp/fresh/db-password")" != "$(cat "$tmp/fresh/valkey-api-password")" ] || fail "two passwords are the same"
mkdir "$tmp/failed"
if values error "$tmp/failed" 2>/dev/null; then fail "an API error didn't stop the setup"; fi
[ ! -e "$tmp/failed/db-password" ] || fail "an API error still generated values"

# writes_every_key: the Secret openplan-instance gets all 14 keys, and the
# GitHub client secret once one was given.
cat > "$tmp/bin/kubectl" <<'STUB'
#!/bin/sh
case "$*" in
  *"create secret"*) printf '%s\n' "$@" > "$WORK/secret-args" ;;
  "apply -f -") cat >/dev/null ;;
esac
STUB
INSTANCE=ci WORK="$tmp/work" PATH="$tmp/bin:$PATH" sh "$chart/files/write.sh"
args=$(cat "$tmp/work/secret-args")
for k in db-user db-password postgres-url valkey-api-password valkey-executor-password valkey-api-url \
  valkey-executor-url s3-access-key-id s3-secret-access-key session-key credential-key oidc-client-secret \
  dex-admin-password dex-admin-hash github-client-secret; do
  line "$args" "--from-file=$k=$tmp/work/$k" || fail "openplan-instance lacks $k"
done
[ "$(printf '%s\n' "$args" | grep -c -- '--from-file=')" = 15 ] || fail "openplan-instance has keys beyond the 15"
rm "$tmp/work/github-client-secret"
INSTANCE=ci WORK="$tmp/work" PATH="$tmp/bin:$PATH" sh "$chart/files/write.sh"
[ "$(grep -c -- '--from-file=' "$tmp/work/secret-args")" = 14 ] || fail "openplan-instance didn't get 14 keys with no GitHub client secret"

# dex_follows_its_secrets: after writing the Secret, write.sh stamps Dex's pod
# template with the fingerprint of the admin hash, and of the GitHub client
# secret when there is one, on every sync. An unchanged stamp is a
# no-op; a changed one restarts Dex, which reads the hash only when it
# starts; a sync that missed it does it again. A Dex that isn't there yet is
# skipped, and an error from the API fails the Job rather than skip it.
cat > "$tmp/bin/kubectl" <<'STUB'
#!/bin/sh
echo "$*" >> "$WORK/kubectl.log"
case "$*" in
  *"get deployment dex --ignore-not-found -o name"*)
    case "$DEX" in present) echo deployment.apps/dex ;; error) echo "the server is unavailable" >&2; exit 1 ;; esac ;;
  "apply -f -") cat >/dev/null ;;
esac
STUB
printf '%s' "$old_hash" > "$tmp/work/dex-admin-hash"
stamp=$(printf '%s' "$old_hash" | sha256sum | cut -c1-64)
write_dex() {
  rm -f "$tmp/work/kubectl.log"
  DEX=$1 INSTANCE=ci WORK="$tmp/work" PATH="$tmp/bin:$PATH" sh "$chart/files/write.sh" >/dev/null 2>&1
}
write_dex present
log=$(cat "$tmp/work/kubectl.log")
line "$log" "-n openplan-ci patch deployment dex -p {\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"openplan.run/dex-secrets\":\"$stamp\"}}}}}" || fail "Dex isn't stamped with its hash: $log"
[ "$(printf '%s\n' "$log" | grep -n 'apply -f -' | cut -d: -f1)" -lt "$(printf '%s\n' "$log" | grep -n 'patch deployment dex' | cut -d: -f1)" ] || fail "Dex is stamped before its Secret is written"
write_dex absent || fail "an instance whose Dex isn't there yet failed"
if grep -q 'patch deployment' "$tmp/work/kubectl.log"; then fail "write.sh stamped a Dex that doesn't exist"; fi
if write_dex error; then fail "an API error finding Dex was taken for no Dex"; fi
# The GitHub client secret is in the stamp, so a new one restarts Dex too.
for secret in github-secret-1 github-secret-2; do
  printf '%s' "$secret" > "$tmp/work/github-client-secret"
  stamp=$(printf '%s%s' "$old_hash" "$secret" | sha256sum | cut -c1-64)
  write_dex present
  line "$(cat "$tmp/work/kubectl.log")" "-n openplan-ci patch deployment dex -p {\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"openplan.run/dex-secrets\":\"$stamp\"}}}}}" || fail "Dex isn't stamped with $secret"
done
rm "$tmp/work/github-client-secret"

# A stub mc: it logs each call and answers the three listings with what
# STUB says is there (present, gone, or error-<listing>), in mc's own --json shape. pr10's entries check that
# pr1's are matched whole.
mkdir "$tmp/minio"
cat > "$tmp/minio/mc" <<'STUB'
#!/bin/sh
echo "$*" >> "$WORK/mc.log"
# error-<listing>: that one listing fails, as with a wrong root password.
case "$STUB:$*" in
  "error-ls:ls --json root/" | "error-users:admin user list --json root" | \
    "error-policies:admin policy list --json root") exit 1 ;;
esac
case "$STUB:$*" in
  *"ls --json root/") echo '{"status":"success","type":"folder","key":"openplan-pr10/"}' ;;
  *"admin user list --json root") echo '{"status":"success","accessKey":"openplan-pr10","userStatus":"enabled"}' ;;
  *"admin policy list --json root") echo '{"status":"success","policy":"openplan-pr10"}' ;;
esac
case "$STUB:$*" in
  present:"ls --json root/") echo '{"status":"success","type":"folder","key":"openplan-pr1/"}' ;;
  present:"admin user list --json root") echo '{"status":"success","accessKey":"openplan-pr1","userStatus":"enabled"}' ;;
  present:"admin policy list --json root") echo '{"status":"success","policy":"openplan-pr1"}' ;;
esac
STUB
chmod +x "$tmp/minio/mc"
minio() {
  rm -f "$tmp/minio/mc.log"
  STUB=$1 INSTANCE=pr1 WORK="$tmp/minio" MINIO_USER=root MINIO_PASSWORD=pw MINIO_ENDPOINT=http://minio:9000 \
    sh "$chart/files/minio-$2.sh" >/dev/null
}

# minio_policy_is_the_bucket: a preview's credentials reach its bucket alone.
printf secret > "$tmp/minio/s3-secret-access-key"
minio present setup
[ "$(cat "$tmp/minio/policy.json")" = '{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:*"],
      "Resource": ["arn:aws:s3:::openplan-pr1", "arn:aws:s3:::openplan-pr1/*"]
    }
  ]
}' ] || fail "the MinIO policy reaches beyond openplan-pr1"

# minio_cleanup: removes what's there, leaves others' alone, and fails on an
# error rather than reading it as gone: nothing retries a PostDelete hook
# that succeeded.
minio present cleanup
log=$(cat "$tmp/minio/mc.log")
for want in 'rb --force root/openplan-pr1' 'admin user rm root openplan-pr1' 'admin policy rm root openplan-pr1'; do
  line "$log" "$want" || fail "the cleanup didn't run $want"
done
minio gone cleanup
if grep -qE ' rm |^rb ' "$tmp/minio/mc.log"; then fail "the cleanup removed what wasn't pr1's"; fi
for listing in ls users policies; do
  if minio "error-$listing" cleanup 2>/dev/null; then fail "the cleanup read an error listing $listing as already gone"; fi
done

# images_wait: the gate's script exits once all three images exist, follows
# a registry's 401 challenge to an anonymous token, and fails naming what's
# missing once its wait is over. The stub answers as GHCR does; PRESENT
# lists the images that exist, and NOAUTH answers without a challenge.
mkdir "$tmp/registry"
cat > "$tmp/registry/curl" <<'STUB'
#!/bin/sh
for a; do url=$a; done
image=${url#*/openplan-}; image=${image%%/*}
present() { case " $PRESENT " in *" $image "*) return 0 ;; esac; return 1; }
case "$*" in
  *"-D -"*)
    if [ -n "${NOAUTH:-}" ]; then
      if present; then printf 'HTTP/1.1 200 OK\r\n\r\n'; else printf 'HTTP/1.1 404 Not Found\r\n\r\n'; fi
    else
      printf 'HTTP/2 401\r\nwww-authenticate: Bearer realm="https://reg.test/token",service="reg.test",scope="x"\r\n\r\n'
    fi ;;
  *"https://reg.test/token?service=reg.test&scope=repository:openplanhq/openplan-"*":pull"*) echo '{"token":"t"}' ;;
  *"Authorization: Bearer t"*) if present; then printf 200; else printf 404; fi ;;
  *) echo "unexpected curl $*" >&2; exit 1 ;;
esac
STUB
chmod +x "$tmp/registry/curl"
wait_images() { PATH="$tmp/registry:$PATH" REGISTRY=reg.test/openplanhq TAG=sha-x WAIT_SECONDS=0 INTERVAL=0 sh "$chart/files/images-wait.sh"; }
PRESENT='api executor web' wait_images >/dev/null 2>&1 || fail "the images gate waited for images that exist"
PRESENT='api executor web' NOAUTH=1 wait_images >/dev/null 2>&1 || fail "the images gate fails a registry that needs no token"
if out=$(PRESENT='api executor' wait_images 2>&1); then fail "the images gate passed with openplan-web missing"; fi
has "$out" 'openplan-web' || fail "the images gate failed without naming the missing image: $out"
if PRESENT='api executor' NOAUTH=1 wait_images >/dev/null 2>&1; then fail "the images gate passed a missing image on a registry with no token"; fi
rm -rf "$tmp"

# prod_application: prod's Argo CD Application renders this chart with its
# values, and follows develop (owner, 2026-12-19): its images are the ones
# built from the commit Argo CD syncs, sha-$ARGOCD_APP_REVISION. Holding prod
# on one commit sets targetRevision to that commit; the images follow. It
# renders the chart in this checkout, not the one at the revision.
prod=deploy/proxmox/argocd/apps/prod.yaml
[ -f "$prod" ] || fail "prod has no Application"
# helm_read <file>: Helm parses the file, as Argo CD would, through a chart of
# one template (on stdin) that sees it as $a and prints what the checks need.
helm_read() {
  d=$(mktemp -d)
  mkdir "$d/templates"
  printf 'apiVersion: v2\nname: read-app\nversion: 0.0.0\n' > "$d/Chart.yaml"
  cp "$1" "$d/app.yaml"
  { printf '{{- $a := fromYaml (.Files.Get "app.yaml") -}}\n'; cat; } > "$d/templates/out.yaml"
  if helm template read-app "$d"; then status=0; else status=$?; fi
  rm -rf "$d"
  return $status
}
# Only helm.parameters is allowed, so no other key can change what Argo CD
# renders unseen.
app=$(helm_read "$prod" 2>&1 <<'TPL'
{{- $h := $a.spec.source.helm -}}
{{- range $k, $_ := $h }}{{ if ne $k "parameters" }}{{ fail (printf "helm.%s is set; only helm.parameters is allowed" $k) }}{{ end }}{{ end -}}
kind: Out
name: {{ $a.metadata.name }}
repo: {{ $a.spec.source.repoURL }}
path: {{ $a.spec.source.path }}
rev: {{ $a.spec.source.targetRevision }}
server: {{ $a.spec.destination.server }}
dest: {{ $a.spec.destination.namespace }}
finalizers: {{ len ($a.metadata.finalizers | default list) }}
retries: {{ $a.spec.syncPolicy.retry.limit }}
refresh: {{ $a.spec.syncPolicy.retry.refresh }}
sets:{{ range $h.parameters }} --set {{ .name }}={{ .value }}{{ end }}
tag: {{ range $h.parameters }}{{ if eq .name "openplan.image.tag" }}{{ .value }}{{ end }}{{ end }}
TPL
) || fail "prod's Application doesn't parse: $app"
field() { printf '%s\n' "$app" | sed -n "s/^$1: *//p"; }
[ "$(field name)" = openplan-prod ] || fail "prod's Application isn't openplan-prod"
[ "$(field repo)" = https://github.com/openplanhq/openplan.git ] || fail "prod's chart isn't from openplanhq/openplan"
[ "$(field path)" = deploy/proxmox/instance ] || fail "prod's chart isn't deploy/proxmox/instance"
[ "$(field server)" = https://kubernetes.default.svc ] && [ "$(field dest)" = openplan-prod ] || fail "prod's Application doesn't deploy to openplan-prod"
# Deleting or pruning prod's Application must leave prod running.
[ "$(field finalizers)" = 0 ] || fail "prod's Application has a finalizer"
# Until postgres, minio and provisioning are applied, prod's setup fails; it
# must keep retrying rather than wait for the next commit.
[ "$(field retries)" = -1 ] || fail "prod's Application stops retrying a failed sync"
# A retry must take the newest commit: without refresh, it re-syncs the one
# whose build failed, and prod never moves past it.
[ "$(field refresh)" = true ] || fail "prod's retries stay on the commit that failed"
rev=$(field rev)
[ "$rev" = develop ] || printf '%s' "$rev" | grep -qE '^[0-9a-f]{40}$' || fail "prod follows $rev, not develop or one commit"
# Literally, so Argo CD substitutes the commit it syncs.
# shellcheck disable=SC2016
[ "$(field tag)" = 'sha-$ARGOCD_APP_REVISION' ] || fail "prod's images aren't the synced commit's: $(field tag)"
# Argo CD names the release after the Application. No value has a space.
# shellcheck disable=SC2046
out=$(helm template openplan-prod "$chart" -n openplan-prod $(field sets | sed 's/\$ARGOCD_APP_REVISION/0123456789abcdef0123456789abcdef01234567/') 2>&1) || fail "prod's values don't render: $out"

# previews_application: one Application for each open PR labelled preview,
# from the PR's own commit (owner, 2026-12-20), with its finalizer so that
# closing the PR runs the cleanup. Its retries end: one that keeps retrying a
# commit without images can't be updated or deleted. A sample PR, 7 at a
# made-up commit, fills the ApplicationSet's template.
previews=deploy/proxmox/argocd/apps/previews.yaml
[ -f "$previews" ] || fail "there's no previews ApplicationSet"
sha=0123456789abcdef0123456789abcdef01234567
sample=$(mktemp)
sed -e 's/{{\.number}}/7/g' -e "s/{{\\.head_sha}}/$sha/g" "$previews" > "$sample"
pr=$(helm_read "$sample" 2>&1 <<'TPL'
{{- $g := (index $a.spec.generators 0).pullRequest -}}
{{- $t := $a.spec.template -}}
{{- $h := $t.spec.source.helm -}}
{{- range $k, $_ := $h }}{{ if ne $k "parameters" }}{{ fail (printf "helm.%s is set; only helm.parameters is allowed" $k) }}{{ end }}{{ end -}}
kind: Out
set: {{ $a.kind }}/{{ $a.metadata.namespace }}/{{ $a.metadata.name }}
syncoptions: {{ index ($a.metadata.annotations | default dict) "argocd.argoproj.io/sync-options" }}
gotemplate: {{ $a.spec.goTemplate }} {{ join "," $a.spec.goTemplateOptions }}
generators: {{ len $a.spec.generators }}
github: {{ $g.github.owner }}/{{ $g.github.repo }} labels={{ join "," $g.github.labels }} token={{ $g.github.tokenRef.secretName }}/{{ $g.github.tokenRef.key }} every={{ $g.requeueAfterSeconds }}
name: {{ $t.metadata.namespace }}/{{ $t.metadata.name }}
finalizers: {{ join "," $t.metadata.finalizers }}
source: {{ $t.spec.source.repoURL }} {{ $t.spec.source.path }} {{ $t.spec.source.targetRevision }}
dest: {{ $t.spec.destination.server }} {{ $t.spec.destination.namespace }}
sync: retries={{ $t.spec.syncPolicy.retry.limit }} prune={{ $t.spec.syncPolicy.automated.prune }} selfHeal={{ $t.spec.syncPolicy.automated.selfHeal }}
sets:{{ range $h.parameters }} --set {{ .name }}={{ .value }}{{ end }}
TPL
) || fail "the previews ApplicationSet doesn't parse: $pr"
rm -f "$sample"
for want in \
  'set: ApplicationSet/argocd/openplan-previews' \
  'gotemplate: true missingkey=error' \
  'generators: 1' \
  'github: openplanhq/openplan labels=preview token=github-token/token every=120' \
  'name: argocd/openplan-pr7' \
  'finalizers: resources-finalizer.argocd.argoproj.io' \
  "source: https://github.com/openplanhq/openplan.git deploy/proxmox/instance $sha" \
  'dest: https://kubernetes.default.svc openplan-pr7' \
  'sync: retries=1 prune=true selfHeal=true' \
  'syncoptions: Prune=false' \
  " --set openplan.image.tag=pr7-$sha" ' --set preview=true'; do
  has "$pr" "$want" || fail "a preview's Application lacks $want"
done
# shellcheck disable=SC2046
out=$(helm template openplan-pr7 "$chart" -n openplan-pr7 $(printf '%s\n' "$pr" | sed -n 's/^sets: *//p') 2>&1) || fail "a preview's values don't render: $out"
has "$out" 'name: openplan-pr7-cleanup' || fail "a preview renders no cleanup"

echo "instance chart: ok"
