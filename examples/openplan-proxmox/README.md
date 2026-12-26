# openplan on Kubernetes on Proxmox, built by openplan

A homelab example, not a supported topology. These OpenTofu modules are
registered as openplan templates. An openplan instance uses them to build a
k3s cluster on a Proxmox host, and everything the openplan instances on that
cluster share. Argo CD deploys the instances themselves, from git
([`deploy/proxmox`](../../deploy/proxmox)). The modules are also openplan run against
real infrastructure, so what they need that openplan can't do yet is the
point.

## The stack

One stack holds every template, installed in this order:

| Template | What it installs |
|---|---|
| [`cluster`](cluster) | A k3s cluster of Debian VMs on one Proxmox host |
| `cert-manager` | cert-manager, and a `letsencrypt` ClusterIssuer that proves domains through Cloudflare DNS |
| `tailscale-operator` | Tailscale's operator, which puts cluster Services on your tailnet |
| `traefik` | Traefik, reachable on the tailnet only as the device `openplan`, serving one certificate for `live.openplan.run` and `*.live.openplan.run` |
| `dns` | Two Cloudflare records, `live.openplan.run` and `*.live.openplan.run`, at Traefik's tailnet address; and the same names inside the cluster, through k3s's CoreDNS |
| `postgres` | CloudNativePG and one Postgres cluster, with a `provisioner` role that can create roles and databases but isn't a superuser |
| `minio` | MinIO, one pod, with generated root credentials |
| `provisioning` | The namespace `openplan-provisioning`, where each instance's setup runs: copies of the `postgres` and `minio` admin credentials, and the service account the setup runs as |
| `argocd` | Argo CD, at `https://argocd.live.openplan.run`, and the root Application that deploys whatever [`deploy/proxmox/argocd/apps`](../../deploy/proxmox/argocd/apps) holds, prod first. Last, because prod comes up from it and needs everything above |

Register each folder as a template from `openplanhq/openplan`, with the
folder as its root path, for example `examples/openplan-proxmox/traefik`.
[`modules/cluster`](modules/cluster) is a child module, not a template:
every template but `cluster` reads the cluster's connection through it, from
the cluster template's state.

## Before the first apply

These are done by hand, outside any template:

- **Proxmox.** The host setup, credentials and settings `cluster` needs are
  in [its README](cluster).
- **Tailscale.**
  - In the tailnet policy file, let the operator own the tags its devices
    get:
    ```json
    "tagOwners": {
      "tag:k8s-operator": [],
      "tag:k8s": ["tag:k8s-operator"]
    }
    ```
  - Create an OAuth client (Settings → OAuth clients; newer admin consoles
    call the page Trust credentials) with write on Devices → Core and Keys →
    Auth Keys, each with `tag:k8s-operator`. Tailscale's install guide also
    asks for General → Services, which only its ProxyGroups use; nothing here
    does. The client's ID and secret are two of the credentials below.
- **Cloudflare.** Create an API token with Zone → Zone → Read and Zone → DNS
  → Edit on the `openplan.run` zone. cert-manager and the `dns` template both
  look the zone up by name, which needs Zone Read.
- **Leftovers from the old layout.** If this cluster ran the earlier
  `dependencies` and `openplan` templates, destroy `openplan`, then
  `dependencies`, first. They owned the `traefik` namespace and release and
  k3s's `coredns-custom`, which the `traefik` and `dns` templates create.

## Credentials

Set these on the stack, not on an installed template. A credential's value is
a single line.

| Credential | Sensitive | Used by | Value |
|---|---|---|---|
| `TF_CLI_ARGS_init` | no | all | `-backend-config=bucket=<bucket>` |
| `AWS_ENDPOINT_URL_S3` | no | all | `https://<account-id>.r2.cloudflarestorage.com` |
| `AWS_ACCESS_KEY_ID` | yes | all | the R2 token's access key |
| `AWS_SECRET_ACCESS_KEY` | yes | all | the R2 token's secret |
| `TF_VAR_cloudflare_api_token` | yes | `cert-manager`, `dns` | the Cloudflare token above |
| `TF_VAR_tailscale_oauth_client_id` | yes | `tailscale-operator` | the OAuth client's ID |
| `TF_VAR_tailscale_oauth_client_secret` | yes | `tailscale-operator` | the OAuth client's secret |
| `TF_VAR_admin_password` | yes | `provisioning` | optional: the password for `admin@openplan.local` on every openplan instance, and for `member@openplan.local`, which has no role, on each preview; at least 16 characters, so agents can sign in ([`deploy/proxmox`](../../deploy/proxmox)) |
| `TF_VAR_github_client_secret` | yes | `provisioning` | optional: the client secret of the GitHub OAuth app that every openplan instance signs in with ([`deploy/proxmox`](../../deploy/proxmox)) |
| `TF_VAR_github_token` | yes | `argocd` | optional: a fine-grained GitHub token with read access to `openplanhq/openplan`'s pull requests, which the previews list PRs with ([`deploy/proxmox`](../../deploy/proxmox)) |

`cluster` has its own credentials too; see [its README](cluster).

## Configuration

Every template but `cluster` takes the same two settings:

- `cluster_workspace`: the cluster template's workspace, which its run logs
  name on the line where tofu says it switched to workspace `"<name>"`;
- `state_bucket`: the bucket in `TF_CLI_ARGS_init`.

A mistyped or not-yet-applied `cluster_workspace` fails the plan with a
message that names it.

| Template | Setting | Default |
|---|---|---|
| `cert-manager` | `acme_email`: where Let's Encrypt sends notices | (required) |
| `traefik`, `dns`, `argocd` | `domain` | `live.openplan.run` |
| `argocd` | `apps_revision`: the git revision the root Application reads `deploy/proxmox/argocd/apps` from (see `deploy/proxmox`'s README before changing it) | `develop` |
| `dns` | `zone`: the Cloudflare zone `domain` is in | `openplan.run` |
| `postgres`, `minio` | `storage_size`, with a unit (`Mi`, `Gi` or `Ti`); a bare number fails the plan | `20Gi` |

Give `traefik`, `dns` and `argocd` the same `domain`. `storage_size` counts at
the first apply only: a local-path volume doesn't grow.

## What a first apply waits for

Each chart's apply waits up to 15 minutes for its pods, because a cold node
pulls the images first. A node pulling several images at once took almost 5
minutes for one 40 MB image here.

**A chart whose apply failed must be cleared before the next one.** The helm
provider doesn't record a release that failed, but the release stays on the
cluster, so the next apply fails with "cannot re-use a name that is still in
use". Delete the failed release's record, and the next apply takes over what
is already running:

```bash
kubectl -n <namespace> get secrets -l owner=helm
kubectl -n <namespace> delete secret -l owner=helm,name=<release>,status=failed
```

| Template | Namespace | Releases |
|---|---|---|
| `cert-manager` | `cert-manager` | `cert-manager`, `letsencrypt-issuer` |
| `tailscale-operator` | `tailscale` | `tailscale-operator` |
| `traefik` | `traefik` | `certificate`, `traefik` |
| `argocd` | `argocd` | `argocd` |
| `postgres` | `cnpg-system`, then `postgres` | `cnpg`, then `postgres` |

In apply order:

- **`traefik` waits for its tailnet address.** Its apply finishes only once
  the operator has given Traefik's Service an address. An apply that times
  out after 15 minutes means the operator couldn't: check its logs
  (`kubectl -n tailscale logs deploy/operator`), usually for the OAuth client
  or the tags.
- **The certificate arrives one to three minutes after `traefik`'s apply.**
  Until cert-manager has it, Traefik serves a self-signed certificate.
  `kubectl -n traefik get certificate` shows Ready when it's there.
- **`dns` needs Traefik's tailnet address.** Planned too early, it fails
  naming `tailscale-operator`, instead of writing an empty record. The
  records follow Traefik's address only when `dns` is applied: if Traefik's
  tailnet device is re-created (a re-applied `traefik` or operator), apply
  `dns` again.
- **`postgres` waits until the `provisioner` role can sign in,** up to 15
  minutes: a cold node pulls Postgres's image first, which took about 7
  minutes on the Proxmox host this was tested on.
- **`provisioning` needs `postgres` and `minio`.** It reads their Secrets at
  plan, so planned before either is applied, it fails naming the template
  to apply first.

## Reaching it

- **Only on the tailnet.** The records are public but point at a 100.x
  address, so they connect only from a device on your tailnet that the
  policy file lets reach `tag:k8s` on ports 80 and 443 (the default policy
  allows all).
- **Home routers.** One with DNS-rebinding protection may refuse a public
  name that resolves to a private address. If `live.openplan.run` won't
  resolve at home, allow the domain in the router.
- **Inside the cluster,** the same names land on Traefik's Service, so a pod
  uses the URL a browser does.
- **kubectl** runs on the server node: `ssh debian@<the first of cluster's
  addresses>` (with the key whose public half is `cluster`'s
  `ssh_authorized_key`), then `sudo k3s kubectl …`. Every `kubectl` command
  here works there as written, after `sudo k3s`.
- **Argo CD** signs in as `admin`. Read its first password with:
  ```bash
  kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d
  ```

## Shared data services

Each openplan instance gets its own database and bucket from these. The
instance's setup (outside these templates) creates them with:

- **Postgres:** the `provisioner` role, with its username and password in
  the basic-auth Secret `postgres/provisioner`. Sign in to its own database,
  `provisioner`: CloudNativePG lets no role but its own connect to
  `postgres`. The server is
  `postgres-rw.postgres.svc.cluster.local`.
- **MinIO:** the root credentials, in the Secret `minio/minio-root`. Its
  endpoint is `http://minio.minio.svc.cluster.local:9000`.

The setup runs in the namespace `openplan-provisioning`, and a pod reads
Secrets only from its own namespace, so `provisioning` copies both there:

- **`postgres-provisioner`** holds `username`, `password` and `host`.
- **`minio-root`** holds `user`, `password` and `endpoint`.
- **The service account `openplan-provisioner`** runs the setup. It can get,
  create, update, patch and delete Secrets, and get and create namespaces,
  in every namespace: that's how each instance's Secret reaches the
  instance's own namespace. It's broad, and accepted for a homelab: only
  Argo CD's hooks run in `openplan-provisioning`.

The copies are as fresh as `provisioning`'s last apply. A `postgres` or
`minio` destroyed and applied again has new credentials: apply
`provisioning` again after it.

## Destroying

Destroy in reverse order, so `provisioning` goes before `minio` and
`postgres`. Three things to know:

- **Destroying `postgres`, `minio` or `cluster` deletes the data.** Every
  instance loses its databases or buckets; there are no backups.
- **`traefik` before `tailscale-operator`.** The operator puts a finalizer
  on Traefik's Service and removes its tailnet device. With the operator
  gone first, the Service never finishes deleting, the `traefik` namespace
  stays Terminating, traefik's destroy times out, and the device stays in
  the tailnet.
- **The operator's own device stays.** Destroying `tailscale-operator`
  leaves its device, `openplan-k8s-operator`, in the tailnet: remove it in
  the admin console.

`cluster` goes last: every other template needs it to plan a destroy.

## Limits

- **No backups.** Postgres and MinIO each keep their data on one node's
  local disk. Lose that disk, and every instance loses its databases or
  buckets.
- **One Proxmox host,** which every node depends on.
- **Let's Encrypt issues at most 5 certificates for the same names in 7
  days.** Each fresh `traefik` (after a destroy, or on a rebuilt cluster)
  requests one. Past the limit, Traefik serves its self-signed certificate
  until Let's Encrypt allows another, one every 34 hours.
- **CRDs outlive a destroy.** Traefik's, cert-manager's and CloudNativePG's
  CRDs stay on the cluster, and Helm never upgrades Traefik's CRDs when its
  chart version changes.

## State

Every module keeps its state in one S3-compatible bucket (the example uses
Cloudflare R2), each under its own key. openplan gives every installed
template its own Terraform workspace, so one bucket holds every stack. The
backend settings that are yours come from the stack's credentials, because a
backend block can't read variables.

## Tests

CI doesn't run these. Run a module's tests in a container, where `<module>`
is a template's folder or `modules/cluster`:

```bash
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD":/w \
  -w /w/examples/openplan-proxmox/<module> --entrypoint sh \
  ghcr.io/opentofu/opentofu:1.12 -c 'tofu init -backend=false && tofu test'
```
