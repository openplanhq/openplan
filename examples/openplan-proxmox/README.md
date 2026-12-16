# openplan on Kubernetes, deployed by openplan

A homelab example, not a supported topology. These OpenTofu modules are
registered as openplan templates, and an openplan instance uses them to stand
up another openplan on a Kubernetes cluster: its dependencies first, then
openplan itself. They're also openplan run against real infrastructure, so
what they need that openplan can't do yet is the point.

| Module | What it installs | Once per |
|---|---|---|
| [`cluster/`](cluster) | A k3s cluster of Debian VMs on one Proxmox host | cluster |
| [`platform/`](platform) | Traefik and k3s's `coredns-custom` ConfigMap, which every environment on the cluster shares | cluster |
| [`dependencies/`](dependencies) | An environment's namespace, Postgres, Temporal, Dex, Valkey and MinIO, its CA and TLS certificate, openplan's keys, and the DNS entry that lets openplan reach Dex | environment |
| [`openplan/`](openplan) | openplan itself, from its published Helm chart | environment |

The dependencies are the evaluation harness's (`deploy/helm/evaluation`) as
a module: single pods with no replication or backups inside the cluster.

## One cluster, many environments

An environment is one openplan (`prod`, `dev`, `bench`): its own namespace
(`openplan-<environment>`), database, Dex, keys, CA and hosts
(`openplan.<environment>.<domain>`, `dex.<environment>.<domain>`). Every
environment on a cluster shares the cluster's Traefik, which routes by host.

- **The cluster's stack** installs `cluster`, then `platform`. It's named
  for the cluster, by the cluster's `environment` variable, which names its
  VMs (`openplan-<name>-<index>`).
- **One stack per environment** installs `dependencies`, then `openplan`,
  each with `cluster_workspace` set to the cluster template's workspace, so
  they reach the cluster from its state.

Destroy in reverse: an environment's `openplan`, then its `dependencies`;
`platform` and `cluster` only once no environment is left on the cluster.
Destroying `platform` deletes `coredns-custom` with every environment's
rewrite in it, and destroying `cluster` deletes every environment's VMs and
data.

### Sizing

Every pod but openplan's web has requests equal to its limits, so it is
scheduled only where a node has room for what it reserves, and never takes
more than that from the pods beside it. What an environment reserves:

| | CPU | Memory |
|---|---|---|
| Postgres, Temporal, Dex, Valkey, MinIO | 1450m | 2496Mi |
| openplan at the chart's defaults (api and one executor, 2 CPUs and 2Gi each) | 4 | 4Gi |
| openplan with `api_resources = { cpu = "1", memory = "1Gi" }` and `executor_resources = { cpu = "1", memory = "2Gi" }` | 2 | 3Gi |

So an environment takes 5.45 CPUs and about 6.4Gi at the chart's defaults,
or 3.45 CPUs and about 5.4Gi at the smaller size; each executor replica
adds its own. The cluster adds Traefik (200m, 128Mi) and k3s's own pods. At
the `cluster` module's default size, three nodes of 4 CPUs and 6Gi hold
`prod` at the chart's defaults and one smaller environment. For more, raise
`cores` and `memory_mib` on `cluster` (check that the plan updates the VMs
in place rather than replacing them; they restart to take it) or add a node
to `addresses`, within what the Proxmox host has. A single pod also has to
fit on one node: the api and the executor each need 2 free CPUs at the
chart's defaults.

## Registering and installing

Register each module as a template from `openplanhq/openplan` with its folder
as the root path, for example `examples/openplan-proxmox/dependencies`.

On a new cluster:

1. Make a stack for the cluster and install `cluster`, then `platform` with
   `cluster_workspace` and `state_bucket`. Leave `adopt_existing` off.
2. For each environment, make a stack and install `dependencies`, then
   `openplan`, with the cluster template's `cluster_workspace` and
   `state_bucket`. Give each a different `environment`. A `dependencies`
   applied before `platform` fails with `The ConfigMap "coredns-custom"
   does not exist`.

The cluster template's workspace is in its run logs, on the line where
tofu says it switched to workspace `"<name>"`.

### An environment from before `platform`

Until `platform` existed, the one environment on a cluster installed
Traefik and wrote `coredns-custom` from its `dependencies`, in the
namespace `openplan`. To move it to the shared layout in place, keeping its
data:

1. Sync its templates and register `platform`.
2. Set `namespace = "openplan"` on its `dependencies` and `openplan`. The
   default is now `openplan-<environment>`; without this, the plan replaces
   the namespace, and the database with it.
3. Install `platform` on the cluster's stack with `adopt_existing = true`.
   Its plan imports the Traefik release, its namespace and
   `coredns-custom`, and changes at most the release in place.
4. Plan the environment's `dependencies`. It forgets Traefik and
   `coredns-custom` without deleting them, and takes over its own key in
   `coredns-custom`. Nothing is destroyed: if the plan destroys anything,
   stop.
5. Plan its `openplan`: no changes.

The other environments then go on as on a new cluster, step 2. An
environment that holds nothing worth keeping can be destroyed and installed
again instead.

A moved environment's key in `coredns-custom` stays co-owned by the
`coredns_custom` resource that first wrote it, so destroying the
environment later leaves its rewrite behind. It does no harm (its Dex host
then reaches Traefik, which serves nothing for it), and this takes it out
(here for `dev`):

```bash
kubectl -n kube-system patch configmap coredns-custom --type json -p '[{"op": "remove", "path": "/data/openplan-dev.override"}]'
```

### Running prod here

What `prod` has here that a supported install wouldn't:

- **No backups.** Postgres and MinIO are single pods on local volumes on
  one VM each. openplan's keys are backed up in `dependencies`'s state, in
  the versioned bucket, but the database they encrypt is not: lose the VM's
  disk and `prod` loses its templates, stacks, credentials and run history.
- **One Proxmox host.** It's every node's single point of failure.
- **The environments share nodes.** Requests equal to limits keep one from
  slowing another's pods, but not from taking the room another needed to be
  scheduled. Keep the sizes so every environment fits at once.
- **The openplan that applies `prod`** follows `develop` on Docker Desktop
  (`deploy/docker-desktop/argocd`), and a merge to `develop` during an apply
  kills the apply.

## State

Every module keeps its state in one S3-compatible bucket (the example uses
Cloudflare R2). openplan gives each installed template its own Terraform
workspace, so one bucket holds every stack. The backend settings that are
yours come from the stack's credentials, because a backend block can't read
variables.

## Credentials

Set these on each stack, not on an installed template: the cluster's
stack and every environment's stack need the state bucket's four, and
either `cluster_workspace` or the `TF_VAR_kube_*` ones. A credential's value
is a single line, so certificates are base64, as kubeconfig holds them
(`certificate-authority-data`, `client-certificate-data`, `client-key-data`).

| Credential | Sensitive | Value |
|---|---|---|
| `TF_CLI_ARGS_init` | no | `-backend-config=bucket=<bucket>` |
| `AWS_ENDPOINT_URL_S3` | no | `https://<account-id>.r2.cloudflarestorage.com` |
| `AWS_ACCESS_KEY_ID` | yes | the R2 token's access key |
| `AWS_SECRET_ACCESS_KEY` | yes | the R2 token's secret |
| `TF_VAR_kube_host` | no | the cluster's API server URL, unless `cluster_workspace` is set |
| `TF_VAR_kube_cluster_ca_data` | no | the cluster CA, base64, unless `cluster_workspace` is set |
| `TF_VAR_kube_client_certificate_data` | no | a cluster-admin client certificate, base64, unless `cluster_workspace` is set |
| `TF_VAR_kube_client_key_data` | yes | its key, base64, unless `cluster_workspace` is set |
| `TF_VAR_kube_tls_server_name` | no | only when the API's address isn't in its certificate |
| `TF_VAR_dex_admin_password_hash` | yes | an environment's stack only: a bcrypt hash of its administrator's password |

Make the hash with:

```bash
htpasswd -BnC 10 admin | cut -d: -f2
```

## dependencies

| Variable | Default | |
|---|---|---|
| `environment` | | names the hosts: `openplan.<environment>.<domain>`, `dex.<environment>.<domain>` |
| `domain` | `home.arpa` | |
| `namespace` | `openplan-<environment>` | one per environment, so several share a cluster |
| `dns_mode` | `k3s` | `k3s` writes this environment's key into `coredns-custom`, which `platform` makes; `none` leaves CoreDNS alone |
| `dex_admin_email` | | the administrator's sign-in email |
| `dex_admin_user_id` | derived from the issuer | the administrator's Dex userID, which fixes `root_subject` |
| `cluster_workspace` | | the workspace of the `cluster` template, on the cluster's stack; set, the connection comes from its state and no `TF_VAR_kube_*` credential is needed |
| `state_bucket` | | with `cluster_workspace`: the bucket in `TF_CLI_ARGS_init` |

openplan can't pass one template's outputs to another, and a sensitive
output (the cluster's client key) never shows in a log to be copied, so on a
cluster this example made, `dependencies` reads the cluster template's state
instead, from whichever stack installed it.

It also makes openplan's session and credential keys (Secret
`openplan-keys`), beside the database the credential key encrypts: destroying
this template destroys every credential that openplan stored, and its state,
in a versioned bucket, is the key's backup.

Its outputs are what the machine you open openplan from needs, and what
openplan's own module takes: `openplan_host`, `dex_issuer_url`,
`oidc_client_id`, `root_subject`, `namespace` and `ca_certificate`.

After an apply, on the machine you'll open openplan from:

- save the `ca_certificate` output as `ca.pem` and trust it (macOS:
  `sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain ca.pem`).
  Every environment has a CA of its own, so trust each one;
- point both hosts at Traefik in `/etc/hosts`: any node's address, since
  k3s's load balancer answers on every node, or `127.0.0.1` on Docker
  Desktop. For `prod` on a node at `10.10.10.10`:

  ```
  10.10.10.10 openplan.prod.home.arpa dex.prod.home.arpa
  ```

### On Docker Desktop

Tear the evaluation harness down first
(`deploy/helm/evaluation/teardown.sh`): its Traefik, namespace and CoreDNS
rewrite would collide with these.

- From inside openplan's executor the API server is
  `https://host.docker.internal:6443`, which isn't a name in its
  certificate, so also set `TF_VAR_kube_tls_server_name` to
  `kubernetes.docker.internal`. The certificates come from the
  `docker-desktop` user in `~/.kube/config`.
- Install `platform` before `dependencies`, with `adopt_existing` off: it
  installs Traefik.
- Install `platform` and `dependencies` with `dns_mode = "none"`. Docker
  Desktop's CoreDNS has no import hook, and writing its whole Corefile from
  a module would delete it on destroy, so add each environment's rewrite
  once by hand, as `setup.sh` does (here for `environment = "local"`). It
  does nothing if the rewrite is already there:

```bash
name=dex.local.home.arpa
kubectl -n kube-system get configmap coredns -o jsonpath='{.data.Corefile}' > /tmp/Corefile
grep -q "$name" /tmp/Corefile || {
  awk -v n="$name" '{ print } NR == 1 { print "    rewrite name exact " n " traefik.traefik.svc.cluster.local answer auto" }' /tmp/Corefile > /tmp/Corefile.new
  kubectl -n kube-system create configmap coredns --from-file=Corefile=/tmp/Corefile.new --dry-run=client -o yaml | kubectl apply -f -
  kubectl -n kube-system rollout restart deployment/coredns
}
```

After destroying the stack, take it out again:

```bash
name=dex.local.home.arpa
kubectl -n kube-system get configmap coredns -o jsonpath='{.data.Corefile}' | grep -v "$name" > /tmp/Corefile.new
kubectl -n kube-system create configmap coredns --from-file=Corefile=/tmp/Corefile.new --dry-run=client -o yaml | kubectl apply -f -
kubectl -n kube-system rollout restart deployment/coredns
```
