#!/bin/sh
# One step of the executor load test (#586): N plans at once, K times each,
# against one freshly started executor pod, then one row of results.csv.
#
#   OPENPLAN_URL=https://openplan.dev.home.arpa OPENPLAN_SESSION=<cookie> \
#   SERIES=2026-12-02-4cpu ./step.sh 4
#
# 1. Prepares: k6 makes sure N installs exist and applies them, so state
#    matches Floci. This runs before the restart, so none of it is measured.
# 2. Restarts the executor, so its memory.peak and logs start clean.
# 3. Samples the executor's, Floci's, Postgres's and Temporal's cgroups every
#    2 s while k6 runs the N×K plans.
# 4. Collects the runs' lines, the executor's sandbox-usage lines, its peak,
#    and the runs' step times from Postgres, and appends the summary row.
#
# Everything lands in results/<SERIES>/n<N>/; results/<SERIES>/results.csv
# gets one row per step. Needs kubectl (pointed at the cluster), k6 and node.
set -eu

[ $# -eq 1 ] || { echo "usage: $0 N" >&2; exit 2; }
n=$1
k=${K:-3}
ns=${NS:-openplan}
series=${SERIES:?SERIES names this series, such as 2026-12-02-4cpu}
here=$(cd "$(dirname "$0")" && pwd)
out=$here/results/$series/n$n
export FLOCI_ENDPOINT=${FLOCI_ENDPOINT:-http://floci.$ns.svc.cluster.local:4566}
mkdir -p "$out"

kube() { kubectl -n "$ns" "$@"; }
k6run() {
	k6 run --quiet --log-format json -e N="$n" -e K="$k" -e PHASE="$1" \
		--console-output "$out/$1-console.log" "$here/runs.js" >"$out/$1-k6.log"
}

echo "n=$n: preparing $n installs"
k6run prepare

echo "n=$n: restarting the executor"
# Deleted, not rolled: a rolling restart starts the new pod before the old one
# stops, and the bench node has room for only one.
executor=app.kubernetes.io/component=executor
kube delete pod -l "$executor" --wait=true >/dev/null
# `kubectl wait` fails outright on no pods, which is what the moment after the
# delete can look like.
until kube get pod -l "$executor" -o name | grep -q .; do sleep 1; done
kube wait pod -l "$executor" --for=condition=Ready --timeout=10m >/dev/null
pod=$(kube get pod -l "$executor" -o jsonpath='{.items[0].metadata.name}')

echo "n=$n: measuring $n×$k plans on $pod"
"$here/sample-pod.sh" >"$out/samples.csv" &
sampler=$!
trap 'kill "$sampler" 2>/dev/null || true' EXIT
# A failed plan is a result, not an error: k6's exit status is kept for the
# summary instead of stopping the step.
status=0
k6run measure || status=$?
kill "$sampler" 2>/dev/null || true

# The pod's own cgroup holds the executor and every sandbox under it, so its
# memory.peak is the whole pod's since the restart. A restart count above 0
# means the container itself was killed and this peak is the new one's.
kube exec "$pod" -c executor -- cat /sys/fs/cgroup/memory.peak >"$out/pod-peak.txt"
kube get pod "$pod" -o jsonpath='{.status.containerStatuses[?(@.name=="executor")].restartCount}' >"$out/restarts.txt"
kube logs "$pod" -c executor | grep -o 'sandbox-usage {.*' | cut -d' ' -f2- >"$out/usage.ndjson" || true
kube exec -i deploy/postgres -- psql -U openplan -d openplan -X -q --csv \
	-v ids="$(node "$here/summarize.mjs" ids "$out")" <"$here/runs.sql" >"$out/steps.csv"

node "$here/summarize.mjs" row "$out" "$n" "$k" "$status" "$here/results/$series/results.csv"
tail -n 1 "$here/results/$series/results.csv"
