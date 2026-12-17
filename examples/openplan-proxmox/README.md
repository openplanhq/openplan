# openplan on Kubernetes on Proxmox, built by openplan

A homelab example, not a supported topology. These OpenTofu modules are
registered as openplan templates. An openplan instance uses them to build a
k3s cluster on a Proxmox host, and everything the openplan instances on that
cluster share. Argo CD then deploys the instances themselves, from git. The
modules are also openplan run against real infrastructure, so what they need
that openplan can't do yet is the point.

## The stack

One stack holds every template, installed in this order:

| Template | What it installs |
|---|---|
| [`cluster`](cluster) | A k3s cluster of Debian VMs on one Proxmox host |
| `cert-manager` | cert-manager, and a `letsencrypt` ClusterIssuer that proves domains through Cloudflare DNS |
| `tailscale-operator` | Tailscale's operator, which puts cluster Services on your tailnet |
| `traefik` | Traefik, reachable on the tailnet only as the device `openplan`, serving one certificate for `live.openplan.run` and every name under it |
| `dns` | Two Cloudflare records, `live.openplan.run` and `*.live.openplan.run`, at Traefik's tailnet address; and the same names inside the cluster, through k3s's CoreDNS |
| `argocd` | Argo CD, at `https://argocd.live.openplan.run` |
| `postgres` | CloudNativePG and one Postgres cluster, with a `provisioner` role that can create roles and databases but isn't a superuser |
| `minio` | MinIO, one pod, with generated root credentials |

Every template but `cluster` reads the cluster's connection from the
cluster template's state, through [`modules/cluster`](modules/cluster).

What to expect on a first apply:

- **`traefik` waits for its tailnet address.** Its apply finishes only once
  the operator has given Traefik's Service an address. An apply that times
  out after five minutes means the operator couldn't: check its logs
  (`kubectl -n tailscale logs deploy/operator`), usually for the OAuth client
  or the tags.
- **The certificate comes a minute or few after `traefik`'s apply.** Until
  cert-manager has it, Traefik serves a self-signed certificate.
  `kubectl -n traefik get certificate` shows Ready when it's there.
- **`postgres` waits until the `provisioner` role can sign in,** up to 15
  minutes: a cold node pulls Postgres's image first, which took about 7
  minutes on this host.
- **`dns` needs that address.** Planned too early, it fails naming
  `tailscale-operator`, instead of writing an empty record. The records
  follow Traefik's address only when `dns` is applied: if Traefik's tailnet
  device is re-created (a re-applied `traefik` or operator), apply `dns`
  again.

Destroy in reverse order. Two parts of that order matter most:

- **`traefik` before `tailscale-operator`.** The operator puts a finalizer
  on Traefik's Service and removes its tailnet device. With the operator
  gone first, the Service never finishes deleting, the `traefik` namespace
  stays Terminating, traefik's destroy times out, and the device stays in
  the tailnet.
- **`cluster` last.** Every other template needs it to plan a destroy.

## Before the first apply

These are done by hand, outside any template:

- **Tailscale.**
  - In the tailnet policy file, let the operator own the tags its devices
    get:
    ```json
    "tagOwners": {
      "tag:k8s-operator": [],
      "tag:k8s": ["tag:k8s-operator"]
    }
    ```
  - Under Settings → OAuth clients, create a client with the Devices Core
    and Auth Keys write scopes, tagged `tag:k8s-operator`. Its ID and secret
    are two of the credentials below.
- **Cloudflare.** Create an API token with Zone → DNS → Edit on the
  `openplan.run` zone.
- **Leftovers from the old layout.** If this cluster ran the earlier
  `dependencies` and `openplan` templates, destroy `openplan`, then
  `dependencies`, first. They owned a Traefik release, k3s's
  `coredns-custom` and an `openplan` namespace, which collide with the
  templates here.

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

`cluster` takes its Proxmox credentials too; see [its README](cluster).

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
| `dns` | `zone`: the Cloudflare zone `domain` is in | `openplan.run` |
| `postgres`, `minio` | `storage_size` | `20Gi` |

## Reaching it

- **Only on the tailnet.** The records are public but point at a 100.x
  address, so they connect only from a device on your tailnet.
- **Home routers.** One with DNS-rebinding protection may refuse a public
  name that resolves to a private address. If `live.openplan.run` won't
  resolve at home, allow the domain in the router.
- **Inside the cluster,** the same names land on Traefik's Service, so a pod
  uses the URL a browser does.
- **Argo CD** signs in as `admin`. Read its first password with:
  ```bash
  kubectl -n argocd get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d
  ```

## Shared data services

Each openplan instance gets its own database and bucket from these. The
instance's setup (outside these templates) creates them with:

- **Postgres:** the `provisioner` role, whose password is the Secret
  `postgres/provisioner`. Its server is `postgres-rw.postgres.svc.cluster.local`.
- **MinIO:** the root credentials, in the Secret `minio/minio-root`. Its
  endpoint is `http://minio.minio.svc.cluster.local:9000`.

## Limits

- **CRDs outlive a destroy.** Traefik's, cert-manager's and CloudNativePG's
  CRDs stay on the cluster, and Helm never upgrades Traefik's CRDs when its
  chart version changes.

- **No backups.** Postgres and MinIO keep their data on one VM's local disk.
  Lose that disk, and every instance loses its databases and buckets.
- **One Proxmox host,** which every node depends on.
- **Let's Encrypt allows 5 duplicate certificates a week.** Rebuilding
  `cert-manager` and `traefik` more often than that leaves the site
  without a valid certificate until the week is up.

## State

Every module keeps its state in one S3-compatible bucket (the example uses
Cloudflare R2), each under its own key. openplan gives every installed
template its own Terraform workspace, so one bucket holds every stack. The
backend settings that are yours come from the stack's credentials, because a
backend block can't read variables.

## Tests

CI doesn't run these. Run a module's tests in a container:

```bash
docker run --rm -v "$PWD":/w -w /w/examples/openplan-proxmox/<template> --entrypoint sh \
  ghcr.io/opentofu/opentofu:1.12 -c 'tofu init -backend=false && tofu test'
```
