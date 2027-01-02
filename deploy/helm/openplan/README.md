# openplan Helm chart

Installs openplan on a Kubernetes cluster you already run: the api, the
executor that runs every plan and apply in its own gVisor sandbox, and the
web UI behind an Ingress. You bring the services it depends on.

The chart runs openplan in production mode. It refuses plain HTTP, the
published example keys and the example passwords, so a working install needs
real TLS, real keys and an OIDC provider reachable over HTTPS.

## Before you start

### The cluster

- **cgroup v2 on the nodes.** The executor puts each sandbox in its own
  cgroup under its container's private cgroup namespace. On cgroup v1, or a
  host cgroup namespace, it refuses to start.
- **A namespace that allows privileged pods.** The executor runs as root with
  seven added capabilities and no seccomp or AppArmor profile, and an init
  container turns on IP forwarding with `privileged: true`. Pod Security
  `baseline` and `restricted` reject both. The chart doesn't create the
  namespace; you label it (step 1 below).
- **Nodes you control.** GKE Autopilot and EKS Fargate don't allow the
  executor's security settings, so the chart doesn't work there. Use standard
  node pools.
- **An ingress controller** with an IngressClass, and a TLS certificate for
  the host you serve openplan on. The chart creates a standard Ingress with
  no controller-specific annotations, so any controller that serves one
  works. Don't start on ingress-nginx: Kubernetes retired it in March 2026,
  and it gets no more releases or security fixes.

### The services you bring

| Service | What openplan needs from it |
|---|---|
| Postgres | A database the api owns. The api migrates it at startup. |
| Temporal | A frontend address both the api and the executor reach, and a namespace (default `default`). |
| Dex | An OAuth client for openplan with redirect URL `https://<host>/v1/auth/callback`, at an HTTPS issuer URL that resolves the same way from the browser and from the api pod. Other identity providers connect through Dex. |
| S3 | A bucket for run logs and plans, with an access key. Any S3-compatible store works (`s3.endpoint`, `s3.forcePathStyle`). |
| Valkey | Two ACL users: `api`, and `executor`, which may only append. The `valkey` service in `docker-compose.release.yaml` has the exact rules. Turn the default user off. |

**S3 is required.** The filesystem artifact store doesn't work in this chart:
the executor writes logs and plans and the api reads them, and the two run in
separate pods with no shared volume.

## Install

All commands use the namespace `openplan` and the release name `openplan`.

**1. Create the namespace and allow privileged pods in it.**

```sh
kubectl create namespace openplan
kubectl label namespace openplan pod-security.kubernetes.io/enforce=privileged
```

**2. Put the credentials in Secrets.** Every setting is a value (step 4)
except the credentials, because values are stored in the release and usually
committed to git. The Postgres and Valkey URLs are credentials too, since
each carries its password. Values name each credential by the Secret and the
key holding it, so the Secrets can have any names, and a credential your
cluster already holds (a database URL from an operator, say) can be used where
it is. For example:

```sh
kubectl -n openplan create secret generic openplan-credentials \
  --from-literal=database-url='postgres://openplan:<password>@<host>:5432/openplan?sslmode=require' \
  --from-literal=valkey-api-url='redis://api:<password>@<host>:6379/0' \
  --from-literal=valkey-executor-url='redis://executor:<password>@<host>:6379/0' \
  --from-literal=s3-access-key-id=<key id> \
  --from-literal=s3-secret-access-key=<secret key> \
  --from-literal=oidc-client-secret=<openplan's client secret in Dex> \
  --from-literal=session-encryption-key=$(openssl rand -hex 32) \
  --from-literal=credential-encryption-key=$(openssl rand -hex 32)
```

The executor reads only its Valkey URL and the S3 key, whichever Secret
they're in. It never gets the database URL, the encryption keys or the OIDC
secret. A password inside a URL must be URL-escaped: `@ / : % #` and spaces
break it as they are. `openssl rand -hex 32` makes one that needs no escaping.

**3. Create the TLS Secret for your host.**

```sh
kubectl -n openplan create secret tls openplan-tls --cert=tls.crt --key=tls.key
```

If Dex's certificate comes from an internal CA, put that CA in a Secret too.
The api trusts it in addition to the public roots:

```sh
kubectl -n openplan create secret generic openplan-trusted-ca --from-file=ca.crt=internal-ca.crt
```

**4. Write a values file.** This one sets every required value; "Values"
below lists the rest.

```yaml
temporal:
  address: temporal-frontend.temporal:7233
postgres:
  urlSecret: {name: openplan-credentials, key: database-url}
valkey:
  api:
    urlSecret: {name: openplan-credentials, key: valkey-api-url}
  executor:
    urlSecret: {name: openplan-credentials, key: valkey-executor-url}
s3:
  bucket: openplan-artifacts
  region: us-east-1
  accessKeyIDSecret: {name: openplan-credentials, key: s3-access-key-id}
  secretAccessKeySecret: {name: openplan-credentials, key: s3-secret-access-key}
oidc:
  issuerURL: https://dex.example.com/dex
  clientID: openplan
  clientSecretSecret: {name: openplan-credentials, key: oidc-client-secret}
api:
  sessionEncryptionKeySecret: {name: openplan-credentials, key: session-encryption-key}
  credentialEncryptionKeySecret: {name: openplan-credentials, key: credential-encryption-key}
  trustedCASecret: openplan-trusted-ca   # only for an internal CA
executor:
ingress:
  className: <your-ingress-class>   # kubectl get ingressclass; omit for the cluster default
  host: openplan.example.com
  tlsSecretName: openplan-tls
```

**5. Install the chart.** The chart version is the openplan version, and it
runs the images of that version.

```sh
helm install openplan oci://ghcr.io/openplanhq/charts/openplan \
  --version <version> --namespace openplan -f values.yaml
kubectl -n openplan rollout status deployment/openplan-api
kubectl -n openplan rollout status deployment/openplan-executor
```

`helm install` succeeds before any pod is up. Wait for the executor too: if
it can't be scheduled or refuses to start, the UI still works, but every plan
and apply waits ten minutes for an executor and then fails.

**6. Sign in** at `https://<host>` and make yourself an admin. (Chart 0.5.0 and
earlier still want `api.rootSubject` instead: follow the README of the version
you install.) Nobody is one yet. The page you get has the line to run under "I run the server openplan is
on", with your id in it. It is the one `helm install` printed:

```sh
kubectl -n openplan exec deployment/openplan-api -- openplan-api make-admin <id>
```

Then reload the page. [Make someone an admin](../../../docs/operations.md#make-someone-an-admin)
has the same for where nobody may run commands in pods.

## Values

Every setting the chart passes to openplan is here. A key ending in `Secret`
names a credential as `{name, key}`: the Secret in the release namespace and
the key in it.

| Key | Default | What it does |
|---|---|---|
| `image.registry` | `ghcr.io/openplanhq` | Where the `openplan-api`, `openplan-executor` and `openplan-web` images come from. Point it at a mirror in a network without internet access. |
| `image.tag` | the chart's version | Override only to test a build that isn't a release. |
| `image.pullPolicy` | Kubernetes' default | `Always` for a tag that moves, such as `main`; otherwise a node keeps running the image it pulled first. |
| `temporal.address` | required | The Temporal frontend, `host:port`. |
| `temporal.namespace` | `default` | The Temporal namespace openplan's workflows run in. |
| `postgres.urlSecret` | required | The api's database URL, password included. |
| `valkey.api.urlSecret` | required | Valkey as the `api` user, password included: `redis://api:<password>@<host>:6379/0`, or `rediss://` for TLS. The database must be 0. |
| `valkey.executor.urlSecret` | required | The same Valkey as the `executor` user. |
| `s3.bucket`, `s3.region` | required | The bucket for run logs and plans. |
| `s3.endpoint` | AWS | The endpoint of an S3-compatible store other than AWS. |
| `s3.forcePathStyle` | `false` | Address the bucket by path, which most stores other than AWS need. |
| `s3.accessKeyIDSecret`, `s3.secretAccessKeySecret` | required | The bucket's access key. |
| `oidc.issuerURL` | required | Dex's issuer, `https://...`. |
| `oidc.clientID` | required | openplan's client ID in Dex. |
| `oidc.clientSecretSecret` | required | openplan's client secret in Dex. |
| `api.firstAdminIDs` | none | For automation: the ids of people who become admins at a start where nobody is one, as a list or a string with spaces between them. Quote each id: YAML can read a long number as a float. One that can't be an id, such as an email, stops the api, after the old one is gone; a mistyped one becomes an admin nobody can sign in as, and uses the setting up. Take the setting out once someone is an admin. |
| `api.sessionEncryptionKeySecret` | required | 32 random bytes as hex (`openssl rand -hex 32`) that seal sign-in sessions. |
| `api.credentialEncryptionKeySecret` | required | 32 random bytes as hex, different from the session key, that encrypt stored credentials. |
| `api.terraformTimeout` | openplan's default | The longest one Terraform command may run, as a duration such as `90m`. |
| `api.templatePollInterval` | openplan's default, `5m` | How often openplan checks each template's branch for new commits and syncs it when it moved, as a duration such as `10m`; `0` turns polling off. |
| `api.workloadIdentityIssuer` | `https://<ingress.host>/oidc` | The OIDC issuer template runs' AWS workload identity tokens name; a cloud must reach its two `.well-known` documents. Set it to a public bucket's URL for an install a cloud can't reach. Chosen once: every trust policy names it. |
| `api.githubApp.id`, `api.githubApp.privateKeySecret` | none | A GitHub App that clones private template repositories. Set both or neither. |
| `api.trustedCASecret` | none | A Secret whose `ca.crt` the api trusts, for Dex behind an internal CA. |
| `api.metrics.enabled` | `false` | Serve the api's [Prometheus metrics](../../../docs/operations.md#metrics) on a port of their own, named `metrics` on the api pod and on its Service, for the cluster's Prometheus to scrape. Never on the Ingress. |
| `api.metrics.port` | `9464` | That port. |
| `api.resources` | 2 CPU, 2Gi, requests equal to limits | Requests and limits for the api container. Override requests and limits together. Reading a template can take 330 MiB of the memory, beside what the api itself takes. |
| `executor.replicas` | `1` | Executors. Each runs `executor.maxSessions` runs at once, one by default, so this is how many runs go at once. |
| `executor.resources` | 2 CPU, 2Gi, requests equal to limits | Requests and limits for the executor container. Override requests and limits together; see "Sizing the executor". |
| `executor.maxSessions` | `1` | Runs at once on one executor, each in its own sandbox. |
| `executor.workspaceMiB` | `0` (off) | A size, in MiB, for each run's workspace, so a run that fills it can't fail the others. Held in memory; see "Sizing the executor". |
| `executor.sandbox.memoryMiB` | `1536` | Memory per sandbox, in MiB. See "Sizing the executor" before you raise it. |
| `executor.sandbox.cpus`, `executor.sandbox.pids` | `2`, `1024` | CPUs and processes per sandbox. |
| `executor.sandbox.subnet` | `10.237.0.0/24` | The IPv4 subnet the sandboxes' addresses come from, `/29` or larger. Move it if it collides with your pod or service CIDR. |
| `executor.runRoot.sizeLimit` | `8Gi` | Disk for the workspaces of the runs in flight on one executor. |
| `ingress.className` | the cluster default | The IngressClass. |
| `ingress.host` | required | The host openplan is served on. The api's public URL is `https://<host>`. |
| `ingress.tlsSecretName` | the controller's default certificate | The `kubernetes.io/tls` Secret for the host. Leave it empty only when the controller's default certificate is valid for the host (a wildcard, say): most controllers' own default is self-signed, and Contour serves no HTTPS for a host without a Secret. |

A required value that is missing fails `helm install` with a message naming
the key.

## Sizing the executor

By default each executor pod gets 2 CPU and 2 GiB, reserved on its node
(requests equal limits, so Kubernetes runs it as `Guaranteed`), and runs one
plan or apply at a time in a 1536 MiB sandbox. The other 512 MiB is for the
executor itself.

**More runs at once: add replicas.** Set `executor.replicas` to the number of
runs you want going at the same time. Each replica needs another 2 CPU and
2 GiB on some node.

**When runs outnumber executors**, a new run shows "waiting for executor" and
waits for a free one, up to 10 minutes, whether it's a plan or an apply. If
none frees up in that time, the run fails and you start it again.

**A heavy module: give each run more memory.** If a run's sandbox runs out of
memory, the run fails, and an apply can stop halfway and leave the state
locked. Raise `executor.sandbox.memoryMiB`, and raise the executor's memory
with it, so that memory is at least `executor.maxSessions` ×
`executor.sandbox.memoryMiB` + 512Mi. Set requests and limits together: Helm
merges the map, so setting only `limits.memory` keeps the 2Gi request and the
pod is no longer `Guaranteed`. For 3072 MiB per run:

```yaml
executor:
  sandbox:
    memoryMiB: 3072
  resources:
    requests:
      cpu: "2"
      memory: 3584Mi
    limits:
      cpu: "2"
      memory: 3584Mi
```

The run root holds the checked-out template and providers of every run in
flight. When it passes `executor.runRoot.sizeLimit`, the kubelet evicts the
executor pod, and every run on it fails.

**Runs that mustn't break each other's: size each workspace.** With one run per
executor, the default, a run that fills the disk fails only itself. With
`executor.maxSessions` above 1, set `executor.workspaceMiB` to give each run's
workspace a size of its own: a run that fills it fails with "the run's
workspace ran out of space", and the runs beside it carry on. The space is a
tmpfs, so it is memory in this pod rather than disk. Raise the executor's
memory to at least `executor.maxSessions` × (`executor.sandbox.memoryMiB` +
`executor.workspaceMiB`) + 512Mi; the executor refuses to start when the
workspaces alone don't fit. Installed, the AWS provider takes 777 MiB, azurerm
219 MiB and google 135 MiB, so 2048 is a fair start.

## Running it

- **A rollout of the executor kills its in-flight runs.** A run's sandbox and
  its key live in the executor pod, so `helm upgrade`, a node drain or a
  crash fails the runs on that pod. Upgrade when nothing is running.
- **Coming from v0.5.0 or earlier,** give yourself the admin role on Access
  while the old version still runs, then delete `api.rootSubject` from your
  values: the chart doesn't render until it is gone. The
  [runbook](../../../docs/operations.md#from-v050-or-earlier-root-is-gone) has
  every step.
- **The api runs one replica** and is replaced, not rolled, on upgrade, so
  the UI is down for the seconds the new api takes to start and migrate.
- Neither the run root nor the sandbox state survives a restart. Logs and
  plans of finished runs are in S3.

## Security

- **Block the cloud metadata endpoint on the nodes.** In 1.0 a run's network
  is not filtered: Terraform code can reach the cluster network and the
  node's metadata endpoint (169.254.169.254), and with it the node's cloud
  credentials (#504). On AWS, require IMDSv2 with a hop limit of 1; on GKE,
  use metadata concealment or Workload Identity. Treat every template as
  untrusted code.
- The executor needs a privileged namespace, so keep other workloads out of
  that namespace.

## Troubleshooting

- **The executor restarts at startup.** Its log names what it refused. The
  usual causes: cgroup v1 or a host cgroup namespace on the node; a run root
  mounted `noexec`; `executor.maxSessions` workspaces of
  `executor.workspaceMiB` that don't fit in its memory limit; IP forwarding
  off because the init container was blocked by Pod Security.
- **The api restarts at startup.** It checks its configuration and fetches
  Dex's discovery document at startup, and its log names what failed. If Dex can't be reached, check that `oidc.issuerURL` resolves from
  inside the pod, and that the api trusts Dex's certificate (set
  `api.trustedCASecret` for an internal CA).

## What has been tested, and what hasn't

The chart has run on two clusters:

- Docker Desktop's Kubernetes (cri-dockerd, cgroup v2, arm64), where it is
  tested.
- A two-node k3s cluster of 4 vCPU / 6 GiB VMs, with the executor alone on
  one node, for the executor load test (#776): chart `0.0.0-develop.238`
  held up to 16 plans at once on one executor pod, with no failures, no OOM
  kills and no executor restarts.

Neither proves:

- containerd's handling of the cgroup namespace on managed clusters
- AppArmor or SELinux enforcement (GKE's Container-Optimized OS,
  Bottlerocket). The chart sets `appArmorProfile: Unconfined` on the
  executor; Docker Desktop's kernel has no AppArmor, so whether a node
  honours that field is unproven.
- storage across several nodes, or clusters of more than two
- amd64 nodes
- real DNS and TLS

A node with cgroup v1 or a host cgroup namespace fails closed: the executor
refuses to start rather than running without a sandbox. The first install on
a managed cluster is the real test; if you make it, please open an issue with
how it went.

## On Docker Desktop

`deploy/docker-desktop/` in the repository sets up everything above on
Docker Desktop's Kubernetes, so you can run the chart without your own
services: single-pod Postgres, Temporal, Dex, Valkey and MinIO, Traefik,
a certificate from [mkcert](https://github.com/FiloSottile/mkcert)'s local CA,
fresh keys and the credentials Secret. It is not a production setup: one replica
of everything, no backups, no persistence you should trust.

From a checkout, with Docker Desktop's Kubernetes on and selected and mkcert
installed (`brew install mkcert` on macOS):

```sh
./deploy/docker-desktop/setup.sh
helm install openplan deploy/helm/openplan -n openplan -f deploy/docker-desktop/values.yaml \
  --set image.tag=sha-$(git rev-parse HEAD)
```

A chart from a checkout carries a placeholder version (`0.0.0-dev`) with no
images behind it. `sha-<commit>` are the images `publish.yml` builds for
`develop`, a few minutes after a push. It skips a commit when a newer one
lands meanwhile, so if the pull fails, check out a newer one. Without the
`--set`, `values.yaml` there runs
`main`'s latest build, which can be older than the chart. For the release you
checked out, set `image.tag` to its version without the `v`, such as `1.0.0`.

Then open `https://openplan.localhost`, sign in as
`admin@openplan.local` / `admin-local-only`, and make it an admin with the
line on the page, as in step 6 above. `setup.sh` runs `mkcert -install`,
which adds mkcert's CA to the system trust store (asking for your password the
first time), so the browser trusts the site without a warning. This setup
runs the chart's defaults, which fit in Docker Desktop's VM of about 8 GiB: one
run at a time, and a second run waits for the first. To remove everything:

```sh
./deploy/docker-desktop/teardown.sh
```

To have Argo CD install the same thing and keep it on `develop` instead, see
[`deploy/docker-desktop/argocd/`](../../docker-desktop/argocd/README.md).
