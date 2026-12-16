# openplan

openplan itself, from its published Helm chart at one version, on a cluster
the `dependencies` template has set up: its values name the Secrets and
Services that template makes. The chart version picks the images too, since
each chart runs the build it was published with, so `chart_version` is the
one thing to change for an upgrade. The session and credential keys come
from `dependencies`, which holds the database they encrypt.

Install it after `dependencies`, on the same stack, and destroy it first.
The sizes are what lets several environments share a cluster; the
example's README works out what fits.

## Variables

| Variable | Default | |
|---|---|---|
| `environment` | | as in `dependencies`: openplan is served at `https://openplan.<environment>.<domain>` |
| `chart_version` | | one exact chart version: a release (`0.5.0`) or a develop build (`0.0.0-develop.146`). Changing it upgrades openplan in place. Ranges are refused, since they move under a quiet stack |
| `chart_repository` | `oci://ghcr.io/openplanhq/charts` | the release charts; set `oci://ghcr.io/openplanhq/charts-develop` for develop builds |
| `root_subject` | | the `dependencies` template's `root_subject` output, shown in its apply log |
| `cluster_workspace`, `state_bucket` | | as in `dependencies`: read the connection from the cluster template's state |
| `domain` | `home.arpa` | as in `dependencies` |
| `namespace` | `openplan-<environment>` | as in `dependencies`: its `namespace` output |
| `executor_replicas` | `1` | each executor runs one Terraform run at a time |
| `api_resources` | the chart's, 2 CPUs and 2Gi | the api pod's `{ cpu, memory }`, its requests and limits alike, such as `{ cpu = "1", memory = "1Gi" }` |
| `executor_resources` | the chart's, 2 CPUs and 2Gi | each executor pod's `{ cpu, memory }`, its requests and limits alike. Memory is at least `2Gi`: the run's 1536 MiB sandbox and the executor's 512 MiB are counted in the pod |

Without `cluster_workspace`, the connection comes from the same
`TF_VAR_kube_*` credentials as `dependencies`.

## Output

`url`, where openplan is served.
