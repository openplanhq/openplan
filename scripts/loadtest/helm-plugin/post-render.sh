#!/bin/sh
# The executor load test's post-renderer (#586). Helm hands it the rendered
# manifests on stdin and installs what it prints. It adds the runsc usage
# wrapper as a ConfigMap and applies executor-patch.yaml to the executor
# Deployment, with kustomize (kubectl's own), leaving everything else as Helm
# rendered it. The chart has no values for either, and a `kubectl patch`
# would fight the next `helm upgrade`; this goes through Helm instead.
set -eu

# Helm installs a local plugin as a symlink to this directory, so the
# wrapper is reached through the real path.
here=$(dirname "$(readlink -f "$0")")
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

cat >"$work/rendered.yaml"
cp "$here/executor-patch.yaml" "$here/../runsc-usage.sh" "$work/"
cat >"$work/kustomization.yaml" <<'KUSTOMIZATION'
resources: [rendered.yaml]
patches:
  - path: executor-patch.yaml
configMapGenerator:
  - name: loadtest-runsc
    files: [runsc-usage.sh]
    # A changed wrapper gets a new name, so the executor rolls to it.
    options: {disableNameSuffixHash: false}
KUSTOMIZATION
kubectl kustomize "$work"
