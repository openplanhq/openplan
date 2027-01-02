#!/bin/sh
# Lints and renders the Helm chart, then checks that an install missing a
# required value stops at template time and names the key, instead of
# rendering a Deployment that crash-loops. Helm's lint only warns about a
# missing required value, so this checks it through template, one key at a
# time.
#
# CI's helm job and `make check` both run this, so they can't disagree about
# whether the chart passes. POSIX sh: `make check` runs it in the alpine/helm
# image, which has no bash.
set -eu

chart=deploy/helm/openplan
# ci/values.yaml fills the required values with placeholders; without them
# the templates that need them cannot render.
values=$chart/ci/values.yaml

helm lint --strict "$chart" -f "$values"
helm template openplan "$chart" -f "$values" >/dev/null

# Each Secret reference is required twice over: its name and its key.
refs="postgres.urlSecret valkey.api.urlSecret valkey.executor.urlSecret s3.accessKeyIDSecret s3.secretAccessKeySecret oidc.clientSecretSecret api.sessionEncryptionKeySecret api.credentialEncryptionKeySecret"
keys="temporal.address s3.bucket s3.region oidc.issuerURL oidc.clientID ingress.host"
for ref in $refs; do keys="$keys $ref.name $ref.key"; done
for key in $keys; do
  if out=$(helm template openplan "$chart" -f "$values" --set "$key=" 2>&1); then
    echo "helm template succeeded with $key empty"
    exit 1
  fi
  if ! printf '%s\n' "$out" | grep -qF "$key is required"; then
    echo "helm template failed with $key empty but did not name it:"
    printf '%s\n' "$out"
    exit 1
  fi
done

# An empty ingress.tlsSecretName leaves the certificate to the ingress
# controller's default: the Ingress still lists the host under tls, which some
# controllers key HTTPS on, but names no Secret.
ingress() { helm template openplan "$chart" -f "$values" "$@" --show-only templates/ingress.yaml; }
if ! ingress | grep -q 'secretName: openplan-tls'; then
  echo "the Ingress doesn't name ingress.tlsSecretName's Secret"
  exit 1
fi
if ! out=$(ingress --set ingress.tlsSecretName= 2>&1); then
  echo "helm template failed with ingress.tlsSecretName empty:"
  printf '%s\n' "$out"
  exit 1
fi
if printf '%s\n' "$out" | grep -q 'secretName'; then
  echo "with ingress.tlsSecretName empty, the Ingress still names a Secret"
  exit 1
fi
if ! printf '%s\n' "$out" | grep -q '^        - "openplan.example.com"$'; then
  echo "with ingress.tlsSecretName empty, the Ingress no longer lists its host under tls"
  exit 1
fi

# first_admin_ids: several ids reach the api as one value separated by spaces,
# given as a list or as a string. Quoted as is, a list renders "[a b]", which
# stops the api. Without ids the api gets no such setting.
api() { helm template openplan "$chart" -f "$values" "$@" --show-only templates/api-deployment.yaml; }
both_ids() {
  out=$(api "$@")
  if ! printf '%s\n' "$out" | grep -A1 'name: OPENPLAN_FIRST_ADMIN_IDS$' | grep -qF 'value: "CiQ3YzRi Cgg0ODAx"'; then
    echo "two ids given as $* don't reach the api separated by a space"
    exit 1
  fi
}
both_ids --set-json 'api.firstAdminIDs=["CiQ3YzRi","Cgg0ODAx"]'
both_ids --set 'api.firstAdminIDs=CiQ3YzRi Cgg0ODAx'
no_ids() {
  out=$(api "$@")
  if printf '%s\n' "$out" | grep -q OPENPLAN_FIRST_ADMIN_IDS; then
    echo "without first admins ($*), the api still gets OPENPLAN_FIRST_ADMIN_IDS"
    exit 1
  fi
}
no_ids
no_ids --set api.firstAdminIDs=
no_ids --set-json 'api.firstAdminIDs=[]'

# root_subject_refused: the setting from when openplan had a root role stops the
# render, also when it is empty, so the running version stays up with root in
# charge until whoever upgrades has read what to do.
for args in api.rootSubject=CiQ3YzRi api.rootSubject=; do
  if out=$(api --set "$args" 2>&1); then
    echo "helm template succeeded with $args"
    exit 1
  fi
  want='api.rootSubject is no longer used: openplan has no root role any more. If you run this install as root, first open Access in the version that is running now and give yourself the admin role. Then delete api.rootSubject from your values. A new install can name its first admins in api.firstAdminIDs.'
  if ! printf '%s\n' "$out" | grep -qF "$want"; then
    echo "helm template failed with $args but didn't say what to do:"
    printf '%s\n' "$out"
    exit 1
  fi
done

# notes: what Helm prints after an install ends with the line that makes someone
# an admin, for this namespace and deployment. helm template prints no notes.
notes() { helm install "$1" "$chart" --namespace "$2" -f "$values" --dry-run=client; }
for install in "openplan openplan openplan-api" "acme platform acme-openplan-api"; do
  # shellcheck disable=SC2086 # three words on purpose
  set -- $install
  want="  kubectl --namespace $2 exec deployment/$3 -- openplan-api make-admin <id>"
  out=$(notes "$1" "$2")
  if [ "$(printf '%s\n' "$out" | tail -n 1)" != "$want" ]; then
    echo "the notes of release $1 in namespace $2 don't end with: $want"
    printf '%s\n' "$out" | tail -n 5
    exit 1
  fi
done

# other_values: the values files in the repository that install this chart and
# that nothing else renders.
for file in deploy/docker-desktop/values.yaml scripts/loadtest/values.yaml; do
  helm template openplan "$chart" -f "$file" >/dev/null || { echo "the chart doesn't render with $file"; exit 1; }
done

# api.templatePollInterval: 0 is the off switch, and `--set ...=0` or an
# unquoted 0 in a values file is a number Helm reads as empty. It must still
# reach the api, or polling stays on at the default while the values say off.
poll() { api "$@" | grep -A1 OPENPLAN_TEMPLATE_POLL_INTERVAL || true; }
for args in "--set api.templatePollInterval=0" "--set-string api.templatePollInterval=0"; do
  # shellcheck disable=SC2086 # args is two words on purpose
  if ! poll $args | grep -qF 'value: "0"'; then
    echo "api.templatePollInterval=0 ($args) doesn't reach the api as 0"
    exit 1
  fi
done
if ! poll --set api.templatePollInterval=10m | grep -qF 'value: "10m"'; then
  echo "api.templatePollInterval=10m doesn't reach the api"
  exit 1
fi
if [ -n "$(poll)" ]; then
  echo "an unset api.templatePollInterval still sets OPENPLAN_TEMPLATE_POLL_INTERVAL"
  exit 1
fi

# api.metrics: off by default, and then nothing of it renders, so an install
# that never heard of it changes nothing. On, the api gets the address for the
# port, which the Deployment names metrics and the Service exposes under that
# name; an empty port stops the render by name, like a required value.
service() { helm template openplan "$chart" -f "$values" "$@" --show-only templates/api-service.yaml; }
if api | grep -qE 'OPENPLAN_METRICS_ADDRESS|name: metrics' || service | grep -q 'name: metrics'; then
  echo "with api.metrics off, the api Deployment or Service still has a metrics port"
  exit 1
fi
if ! api --set api.metrics.enabled=true | grep -A1 'name: OPENPLAN_METRICS_ADDRESS$' | grep -qF 'value: ":9464"'; then
  echo "api.metrics.enabled alone doesn't give the api the default port 9464"
  exit 1
fi
on="--set api.metrics.enabled=true --set api.metrics.port=9100"
for want in 'value: ":9100"' 'name: metrics' 'containerPort: 9100'; do
  # shellcheck disable=SC2086 # on is four words on purpose
  if ! api $on | grep -qF "$want"; then
    echo "with api.metrics on at port 9100, the api Deployment lacks: $want"
    exit 1
  fi
done
for want in 'name: metrics' 'port: 9100' 'targetPort: metrics'; do
  # shellcheck disable=SC2086 # on is four words on purpose
  if ! service $on | grep -qF "$want"; then
    echo "with api.metrics on at port 9100, the api Service lacks: $want"
    exit 1
  fi
done
if out=$(api --set api.metrics.enabled=true --set api.metrics.port= 2>&1); then
  echo "helm template succeeded with api.metrics on and api.metrics.port empty"
  exit 1
fi
if ! printf '%s\n' "$out" | grep -qF "api.metrics.port is required"; then
  echo "helm template failed with api.metrics.port empty but did not name it:"
  printf '%s\n' "$out"
  exit 1
fi
