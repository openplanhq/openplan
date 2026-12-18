# Executor load test

How many plan runs one executor pod holds, and what each one costs. It runs N
plans at once against one executor pod of fixed size, for N = 1, 2, 4, 8, …,
and writes one row of `results/<series>/results.csv` per N. Issue #586 has the
brief and the reasons behind each choice.

Only plans are measured. A plan with refresh covers `init`, provider loading,
refresh and planning, which is where the memory goes. Apply-time memory isn't
measured.

> **Written against the cluster as it was before 2026-12-17.** The setup below
> and `values.yaml` use the `examples/openplan-proxmox` `dependencies`
> template, which the Proxmox rework retired (#875) in favour of per-instance
> Temporal, Valkey and Dex and the shared CloudNativePG Postgres and MinIO.
> The k6 script, the samplers, the summary and the template still hold;
> re-pointing the setup and `values.yaml` at the new services is what is left
> of #586, and it needs the cluster. The #776 series ran on the old layout.
>
> **And before #505.** Each run's workspace is now a tmpfs, held in the pod's
> memory rather than on its disk, where the #776 series found the providers'
> files as reclaimable cache; the executor refuses to start unless
> `maxSessions` workspaces (`executor.workspaceMiB`, 2048 MiB by default) fit
> in its memory limit. `values.yaml`'s 16 sessions on a 4608Mi pod no longer
> start, and an AWS run now holds about 777 MiB of memory for its provider.

## What's here

| File | What it does |
|---|---|
| `template/` | The module every run plans: AWS provider 6.71.0, 39 resources, state in Floci. |
| `floci.yaml` | Floci, the AWS emulator the runs talk to. |
| `values.yaml` | The test's own openplan release, wired to the `dependencies` template's services. |
| `helm-plugin/` | Helm 4 post-renderer: puts `runsc-usage.sh` in front of the executor's runsc and pins the executor to the bench node. |
| `runsc-usage.sh` | Logs one `sandbox-usage` line per sandbox: peak memory, CPU, OOM kills, run and activity. |
| `runs.js` | k6: creates what's missing, applies every install, then runs the plans. |
| `step.sh` | One step at one N, ending in one results row. |
| `sample-pod.sh` | Samples the executor's, Floci's, Postgres's and Temporal's cgroups every 2 s. |
| `runs.sql` | The runs' step times from openplan's database. |
| `summarize.mjs` | Joins a step's files into its row. |

## Before the first series

You need a cluster made by the `examples/openplan-proxmox` `cluster` and
`dependencies` templates, with no openplan installed on it. On the machine
that drives the test you need `kubectl` pointed at that cluster, Helm 4, k6
and Node. The commands run from the repository root, in the `openplan`
namespace.

1. **Pick the bench node and keep everything else off it.** The executor runs
   alone on one node. Check what already runs where:

   ```sh
   kubectl get pods -A -o wide
   ```

   The scheduler spreads the dependencies over both nodes, so neither is
   empty, and a local volume pins Postgres and MinIO each to the node it
   started on. Pick the node that isn't the k3s server (it runs the control
   plane too), then label and taint it:

   ```sh
   kubectl label node <node> openplan.run/loadtest=executor
   kubectl taint node <node> openplan.run/loadtest=executor:NoSchedule
   ```

   On a cluster whose `dependencies` aren't installed yet, do this first:
   every dependency, Postgres too, then lands on the other node and the
   bench node stays empty.

   A taint doesn't move pods that are already there. Delete every other
   dependency pod on the bench node (Dex, Valkey, Traefik: those without a
   volume), and its Deployment starts it again on the other node. Postgres
   stays, capped at 500m CPU, so the executor can have the other 3500m of a
   4-CPU node. What's left should be the executor, Postgres and Traefik's
   service load balancer:

   ```sh
   kubectl get pods -A -o wide --field-selector spec.nodeName=<node>
   ```

2. **Start Floci and create the state bucket.** k6 can't reach Floci, so the
   bucket is made from inside the cluster:

   ```sh
   kubectl -n openplan apply -f scripts/loadtest/floci.yaml
   kubectl -n openplan rollout status deploy/floci
   kubectl -n openplan run lt-bucket --rm -i --restart=Never --image=curlimages/curl:8.11.1 -- \
     curl -s -X PUT http://floci:4566/openplan-loadtest
   ```

3. **Install openplan with the post-renderer.** `api.rootSubject` is the
   `dependencies` template's `root_subject` output. The chart is any published
   `develop` chart:

   ```sh
   helm plugin install scripts/loadtest/helm-plugin
   helm upgrade --install openplan oci://ghcr.io/openplanhq/charts-develop/openplan \
     --version <0.0.0-develop.N> -n openplan \
     -f scripts/loadtest/values.yaml --set api.rootSubject=<root_subject> \
     --post-renderer openplan-loadtest
   ```

   Check that the executor landed on the bench node:
   `kubectl -n openplan get pod -l app.kubernetes.io/component=executor -o wide`.

4. **Sign in.** Open `https://openplan.dev.home.arpa` in a browser, sign in,
   and copy the `openplan_session` cookie's value from the developer tools.
   The machine needs to trust the environment's CA (the `dependencies`
   template's `ca_certificate` output). If it doesn't, set
   `K6_INSECURE_SKIP_TLS_VERIFY=true` for k6.

## A series

A series is one executor size, run at increasing N.

1. **Set the executor's size.** Always set requests and limits together, so
   the pod stays Guaranteed and gets exactly what it is given:

   ```sh
   helm upgrade openplan oci://ghcr.io/openplanhq/charts-develop/openplan --version <same> -n openplan \
     -f scripts/loadtest/values.yaml --set api.rootSubject=<root_subject> --post-renderer openplan-loadtest \
     --set executor.resources.requests.cpu=3500m --set executor.resources.limits.cpu=3500m \
     --set executor.resources.requests.memory=4608Mi --set executor.resources.limits.memory=4608Mi
   ```

2. **Run the steps.** Stop at the first step with failed runs or heavy
   throttling:

   ```sh
   export OPENPLAN_URL=https://openplan.dev.home.arpa OPENPLAN_SESSION=<cookie> SERIES=2026-12-02-3.5cpu-4.5gi
   for n in 1 2 4 8; do scripts/loadtest/step.sh $n || break; done
   ```

   `K` (default 3) is how many plans each of the N users runs in turn.
   `NS` (default `openplan`) is the namespace.

Each step does three things:
- **Prepares:** creates and applies up to N installs. This runs before the
  measured window, so it isn't counted.
- **Restarts the executor**, so its peak starts clean. It deletes the pod
  rather than rolling it, because the bench node has room for only one.
- **Measures:** runs the N × K plans while sampling.

Start a series only while nothing else is busy on the Proxmox host: no Claude
session working, and nothing applying on the cluster.

Keep the machine that runs k6 awake. A Mac that sleeps mid-step can wake
with a new address, and the broken poll ends the step; run each step under
`caffeinate -i`, with the lid open. A step also needs a session used within
the hour: openplan ends an idle session after one.

## Reading results.csv

Times are in seconds and memory in MiB. "med" is the median over the step's
runs or sandboxes, and "max" is the largest.

| Column | Meaning |
|---|---|
| `n`, `k` | Plans at once, and plans per user. |
| `k6_exit` | k6's exit status. Not 0 means a check failed or the test aborted; read `n<N>/measure-k6.log`. |
| `runs_ok`, `runs_failed` | Plans that completed, and ones that didn't. Any failure ends the series. |
| `run_s_med`, `run_s_max` | Start to finish, server side. |
| `wait_s_max` | Longest wait for a free session slot. Above 0 means the session cap queued runs, which a series shouldn't do. |
| `fetch_s_med` | Fetching the template's source. |
| `init_s_med`, `init_s_max` | `tofu init`. There's no provider cache, so every init downloads the AWS provider. |
| `plan_s_med`, `plan_s_max` | The plan itself, refresh included. Watch these against the Floci column. |
| `init_peak_mib_max` | Peak memory of the `init` sandbox. |
| `plan_peak_mib_med`, `plan_peak_mib_max` | Peak memory of the plan sandbox. |
| `run_peak_mib_max` | The largest sandbox peak of any run: what one run needs from the sandbox limit (1536 MiB by default). |
| `run_cpu_s_med` | CPU time one run used, over all its sandboxes. |
| `sandbox_oom_kills` | Sandboxes killed for memory. Above 0 means the sandbox limit is too small. |
| `pod_peak_mib` | Peak memory of the whole executor pod (the executor and every sandbox) since the restart. |
| `n_x_run_peak_mib` | N × `run_peak_mib_max`. Not a ceiling for `pod_peak_mib`: a sandbox's page cache outlives it, so the provider files `init` wrote (about 850 MiB) stay charged to the pod while the same run plans, until its workspace is deleted. The gap above this is mostly that cache; the executor's own process holds 15–30 MiB between runs. |
| `pod_cpu_throttled_pct` | Share of CPU periods in which the pod was throttled. Rising throttling is where runs start to slow down. |
| `pod_oom_kills`, `executor_restarts` | The pod's container was killed for memory: the pod is too small for N. |
| `floci_throttled_pct`, `floci_peak_mib` | Floci at its 1 CPU / 1 GiB limit. When it throttles, `plan_s` grows without the executor being the cause. Raise its limit in `floci.yaml`. |
| `postgres_throttled_pct`, `temporal_throttled_pct` | The same for the control plane. Blank when the pod has no CPU limit. |

Two cautions:
- **`memory.peak` includes page cache.** That is file data the kernel can
  reclaim, such as the provider binary `init` just downloaded, so the memory
  columns are upper bounds. `init` peaks highest for exactly that reason.
- **CPU numbers describe this host only.** Memory per run carries over to any
  machine.

Each step's raw files stay in `results/<series>/n<N>/`, which git ignores:
- `prepare-*` and `measure-*`, k6's output and console lines (one
  `loadtest-run` line per plan)
- `usage.ndjson`, the executor's usage lines
- `samples.csv`, the cgroup samples
- `steps.csv`, the step times
- the pod's peak

## Afterwards

```sh
helm -n openplan uninstall openplan
kubectl -n openplan delete -f scripts/loadtest/floci.yaml
kubectl taint node <node> openplan.run/loadtest=executor:NoSchedule-
kubectl label node <node> openplan.run/loadtest-
helm plugin uninstall openplan-loadtest
```

The `loadtest` stack and its installs live in openplan's database. The next
install against the same `dependencies` reuses them.
