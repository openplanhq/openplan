# openplan instances on the Proxmox cluster

A homelab deployment, not a supported topology. [`instance`](instance) is a
Helm chart for one openplan instance on the k3s cluster that
[`examples/openplan-proxmox`](../../examples/openplan-proxmox) builds. Argo
CD deploys it once for prod and once for each preview.

## What an instance is

Each instance has one name: `prod`, or `pr<N>` for a preview. It gets:

- **The namespace `openplan-<name>`,** with:
  - openplan's api, executor and web, from openplan's own chart at the same
    commit, which this chart wraps;
  - its own Temporal, Valkey and Dex, which nothing outside the namespace
    can reach (Dex also takes Traefik);
  - the Secret `openplan-instance`, which holds every password and key the
    instance uses.
- **On the shared Postgres:** the role `openplan_<name>`, and the databases
  `openplan_<name>`, `temporal_<name>`, `temporal_visibility_<name>` and
  `dex_<name>`.
- **On the shared MinIO:** the user and the bucket `openplan-<name>`.
- **Its address:** `https://<host>`, signed in through Dex at
  `https://<host>/dex`. Traefik's `*.live.openplan.run` certificate serves
  it.

## Before the first instance

Apply these from `examples/openplan-proxmox`:

- `traefik` and `dns`;
- `argocd`;
- `postgres` and `minio`;
- then `provisioning`, which gives the setup Jobs their credentials and
  service account.

Argo CD's AppProject must allow two things:

- hooks in the namespace `openplan-provisioning`;
- for previews, Namespace resources.

## What the Application passes

The destination namespace is `openplan-<name>`. Prod's Application needs no
`CreateNamespace`: the setup Job creates the namespace before anything is
put in it. The Helm values:

| Value | prod | a preview, PR 7 |
|---|---|---|
| `instance` | `prod` | `pr7` |
| `preview` | `false` (the default) | `true` |
| `openplan.image.tag` | the release's tag | the PR's image tag |
| `openplan.ingress.host` | `live.openplan.run` | `pr7.live.openplan.run` |
| `openplan.oidc.issuerURL` | `https://live.openplan.run/dex` | `https://pr7.live.openplan.run/dex` |
| `openplan.s3.bucket` | `openplan-prod` | `openplan-pr7` |

The rest is in [`values.yaml`](instance/values.yaml) and is the same for
every instance. The render fails, naming the value, if:

- the name isn't lowercase letters and digits;
- the namespace, bucket or issuer doesn't follow the name;
- the image tag is empty;
- a preview isn't named `pr<N>`, or its host doesn't start with its name.

## What a sync does

1. **Wave -2, previews only:** the Namespace. Deleting the Application
   deletes the Namespace with it.
2. **Wave -1:** the Job `openplan-<name>-setup`, a Sync hook in
   `openplan-provisioning`. It does three things:
   - creates the role, the databases, the MinIO user and the bucket;
   - generates any password or key the Secret doesn't have yet;
   - writes the Secret.

   On a later sync it reuses the Secret's values, so nothing rotates.
   Every step can run again, so a setup that failed halfway finishes on the
   next sync. An automated sync retries a failed one: Argo CD v3.5 tried
   five times with no `syncPolicy.retry` set. After that, a failed setup
   waits for the next commit or a manual sync.
3. **Wave 0:** Temporal, Valkey, Dex and openplan.

A preview also gets the PostDelete hook `openplan-<name>-cleanup`. Once
Argo CD has deleted the Application, it drops the databases, the role, the
bucket, the MinIO user and its policy. An error from Postgres or MinIO
fails the Job, which stays in `openplan-provisioning` to be looked at,
instead of leaving the data behind unseen. Prod has no cleanup: deleting
prod's Application leaves its namespace, its Secret and its data.

## Signing in

Sign in as `admin@openplan.local`, openplan's first administrator. Read
its password with:

```bash
kubectl -n openplan-<name> get secret openplan-instance -o jsonpath='{.data.dex-admin-password}' | base64 -d
```

## Limits

- **No backups.** Every instance's databases and bucket sit on the shared
  Postgres and MinIO, each on one node's disk.
- **Nothing reserves CPU or memory.** The instances sit idle, so they share
  the nodes. Under memory pressure, any pod can be killed, prod's included.
- **A preview's hooks run the PR's code with the cluster's admin
  credentials.** Its setup and cleanup Jobs render from the PR. They run as
  a service account that can read every Secret, and they hold the Postgres
  `provisioner` login and MinIO's root. Previews must not be turned on
  until this is settled.
- **Temporal reaches Postgres without TLS,** inside the cluster.
- **Untested here: running a plan.** The executor runs plans in its
  AppArmor sandbox, which only the real cluster can test.

## Tests

`test.sh` renders the chart and checks what every instance must get:

```bash
docker run --rm --user "$(id -u):$(id -g)" -e HOME=/tmp -v "$PWD":/w -w /w \
  --entrypoint sh alpine/helm:4.1.1 deploy/proxmox/instance/test.sh
```

CI's helm job runs it, and so does `make check`.
