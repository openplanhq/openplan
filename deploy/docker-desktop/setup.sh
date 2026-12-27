#!/bin/sh
# Prepares Docker Desktop's Kubernetes for the openplan chart
# in production mode: an ingress controller, a certificate for
# openplan.localhost and dex.localhost from mkcert's local CA, which this
# machine's browsers trust, fresh keys and passwords, a CoreDNS
# rewrite so pods reach Dex at the browser's issuer, and the dependencies in
# dependencies.yaml. Then:
#
#   helm install openplan <chart> -n openplan -f deploy/docker-desktop/values.yaml
#
# Rerunning is safe: Secrets that exist are kept, so keys and passwords never
# change under data that was sealed or stored with them. teardown.sh undoes
# all of it.
set -eu

# Traefik is the ingress controller: ingress-nginx was retired in March 2026
# and gets no more security fixes. Pinned, so a rerun installs what was
# tested. Helm is already needed to install openplan's chart, so this adds
# no tool. Keep in step with teardown.sh.
TRAEFIK_CHART_VERSION=41.7.0
NAMESPACE=openplan

here=$(cd "$(dirname "$0")" && pwd)

# This script rewrites cluster DNS and installs cluster-wide objects; aimed at
# any cluster but the local one, that is damage.
context=$(kubectl config current-context)
if [ "$context" != docker-desktop ]; then
	echo "setup.sh: kubectl's context is '$context'; this runs only on docker-desktop." >&2
	exit 1
fi

# mkcert makes the certificate and gets its CA trusted by this machine's
# browsers, so openplan.localhost opens without a warning. Checked before
# anything is installed, so a missing tool leaves nothing half done.
if ! command -v mkcert >/dev/null 2>&1; then
	echo "setup.sh: needs mkcert (macOS: brew install mkcert; others: https://github.com/FiloSottile/mkcert#installation)." >&2
	exit 1
fi

# The certificate's key is written here and nowhere else, and removed on exit.
# mkcert's CA key stays in `mkcert -CAROOT`, as for any mkcert certificate.
work=$(mktemp -d)
chmod 700 "$work"
trap 'rm -rf "$work"' EXIT

kube() { kubectl -n "$NAMESPACE" "$@"; }
secret_exists() { kube get secret "$1" >/dev/null 2>&1; }
secret_value() { kube get secret "$1" -o "jsonpath={.data.$2}" | base64 -d; }
fresh() { openssl rand -hex 32; }

# Only the Ingress provider: openplan's chart and the Dex Ingress are standard
# Ingresses. Without the IngressRoute provider the chart's CRDs aren't needed,
# so none are installed and none outlive teardown (helm never deletes CRDs).
# Plain HTTP redirects to HTTPS, as ingress-nginx did for a TLS host: over
# HTTP the browser drops the Secure sign-in cookies and sign-in fails.
echo "==> Traefik"
helm upgrade --install traefik traefik --repo https://traefik.github.io/charts \
	--version "$TRAEFIK_CHART_VERSION" -n traefik --create-namespace \
	--skip-crds --set providers.kubernetesCRD.enabled=false \
	--set ports.web.http.redirections.entryPoint.to=websecure \
	--set ports.web.http.redirections.entryPoint.scheme=https \
	--wait --timeout 300s >/dev/null
kubectl -n traefik rollout status deployment/traefik --timeout=300s

echo "==> namespace $NAMESPACE"
kubectl apply -f "$here/dependencies.yaml" -l app.kubernetes.io/component=namespace

echo "==> TLS certificate and CA"
if secret_exists openplan-tls; then
	echo "kept: openplan-tls and openplan-trusted-ca"
else
	# -install adds mkcert's CA to the system trust store (and Firefox's, when
	# NSS's certutil is present); it asks for a password the first time and is
	# a no-op after. The api trusts the same CA, mounted from
	# openplan-trusted-ca, to reach Dex at dex.localhost.
	mkcert -install
	mkcert -cert-file "$work/tls.crt" -key-file "$work/tls.key" openplan.localhost dex.localhost
	# The CA Secret first: openplan-tls is what marks this step done.
	kube create secret generic openplan-trusted-ca --from-file=ca.crt="$(mkcert -CAROOT)/rootCA.pem"
	kube create secret tls openplan-tls --cert="$work/tls.crt" --key="$work/tls.key"
fi

echo "==> dependency passwords"
if secret_exists openplan-dependencies; then
	echo "kept: openplan-dependencies"
else
	cat >"$work/dependencies.env" <<-EOF
		postgres-password=$(fresh)
		dex-db-password=$(fresh)
		temporal-db-password=$(fresh)
		valkey-api-password=$(fresh)
		valkey-executor-password=$(fresh)
		minio-root-user=openplan
		minio-root-password=$(fresh)
		oidc-client-secret=$(fresh)
	EOF
	kube create secret generic openplan-dependencies --from-env-file="$work/dependencies.env"
fi

# What openplan reads that no dependency holds as it is: its two keys, and the
# database and Valkey URLs, which carry the dependencies' passwords. The
# passwords are hex, so they go into the URLs unescaped. values.yaml reads the
# rest from openplan-dependencies, where the dependencies read them too.
echo "==> openplan-credentials"
if secret_exists openplan-credentials; then
	echo "kept: openplan-credentials"
else
	kube create secret generic openplan-credentials \
		--from-literal=session-encryption-key="$(fresh)" \
		--from-literal=credential-encryption-key="$(fresh)" \
		--from-literal=database-url="postgres://openplan:$(secret_value openplan-dependencies postgres-password)@postgres:5432/openplan?sslmode=disable" \
		--from-literal=valkey-api-url="redis://api:$(secret_value openplan-dependencies valkey-api-password)@valkey:6379/0" \
		--from-literal=valkey-executor-url="redis://executor:$(secret_value openplan-dependencies valkey-executor-password)@valkey:6379/0"
fi

# The api discovers Dex at https://dex.localhost/dex while it boots, the same
# URL the browser uses. In the browser that is loopback, where Docker Desktop
# publishes Traefik's LoadBalancer Service; in a pod, this rewrite sends it to
# that Service. answer auto renames the reply back, or a resolver that checks the
# answer's name (Go's does) would discard it.
echo "==> CoreDNS rewrite for dex.localhost"
kubectl -n kube-system get configmap coredns -o 'jsonpath={.data.Corefile}' >"$work/Corefile"
if grep -q 'dex\.localhost' "$work/Corefile"; then
	echo "kept: rewrite already present"
else
	awk '{ print } NR == 1 { print "    rewrite name exact dex.localhost traefik.traefik.svc.cluster.local answer auto" }' \
		"$work/Corefile" >"$work/Corefile.new"
	{ printf 'data:\n  Corefile: |\n'; sed 's/^/    /' "$work/Corefile.new"; } >"$work/coredns-patch.yaml"
	kubectl -n kube-system patch configmap coredns --type merge --patch-file "$work/coredns-patch.yaml" >/dev/null
	kubectl -n kube-system rollout restart deployment/coredns >/dev/null
	kubectl -n kube-system rollout status deployment/coredns --timeout=120s
fi

echo "==> dependencies"
kubectl apply -f "$here/dependencies.yaml"
kube wait --for=condition=complete job/postgres-init job/minio-bucket --timeout=300s
kube wait --for=condition=available deployment --all --timeout=300s

cat <<EOF

Ready. Next:

  helm install openplan deploy/helm/openplan -n $NAMESPACE -f deploy/docker-desktop/values.yaml \\
    --set image.tag=sha-\$(git rev-parse HEAD)

Then open https://openplan.localhost, sign in as admin@openplan.local /
admin-local-only, and make it an admin with the line under "I run the server
openplan is on".
EOF
