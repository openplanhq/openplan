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
keys="temporal.address s3.bucket s3.region oidc.issuerURL oidc.clientID api.rootSubject ingress.host"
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

# root_subjects_list: several roots given as a YAML list reach the api as one
# value separated by spaces. Quoted as is, a list renders "[a b]", which the
# api would read as the subs "[a" and "b]": an install nobody administers.
out=$(helm template openplan "$chart" -f "$values" --set-json 'api.rootSubject=["CiQ3YzRi","Cgg0ODAx"]' \
  --show-only templates/api-deployment.yaml)
if ! printf '%s\n' "$out" | grep -qF 'value: "CiQ3YzRi Cgg0ODAx"'; then
  echo "api.rootSubject as a list doesn't reach the api separated by spaces:"
  printf '%s\n' "$out" | grep -A1 OPENPLAN_ROOT_SUBJECT
  exit 1
fi
# An empty list is as missing as an empty string: the render stops and names
# the key, rather than an api that crash-loops on a blank value.
if out=$(helm template openplan "$chart" -f "$values" --set-json 'api.rootSubject=[]' 2>&1); then
  echo "helm template succeeded with api.rootSubject an empty list"
  exit 1
fi
printf '%s\n' "$out" | grep -qF "api.rootSubject is required" || { echo "an empty api.rootSubject list failed without naming it:"; printf '%s\n' "$out"; exit 1; }

# api.templatePollInterval: 0 is the off switch, and `--set ...=0` or an
# unquoted 0 in a values file is a number Helm reads as empty. It must still
# reach the api, or polling stays on at the default while the values say off.
poll() { helm template openplan "$chart" -f "$values" "$@" --show-only templates/api-deployment.yaml | grep -A1 OPENPLAN_TEMPLATE_POLL_INTERVAL || true; }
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
