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
  - its own Temporal, Valkey and Dex. Only pods in the namespace can reach
    them, except Dex, which Traefik also reaches, to serve it to browsers;
  - the Secret `openplan-instance`, which holds every password and key the
    instance uses.
- **On the shared Postgres:** the role `openplan_<name>`, and the databases
  `openplan_<name>`, `temporal_<name>`, `temporal_visibility_<name>` and
  `dex_<name>`.
- **On the shared MinIO:** the user and the bucket `openplan-<name>`, and a
  policy that lets the user reach that bucket alone.
- **Its address:** `https://<host>`, signed in through Dex at
  `https://<host>/dex`. Traefik's certificate for `live.openplan.run` and
  `*.live.openplan.run` serves it.

## Before the first instance

Apply the whole [`examples/openplan-proxmox`](../../examples/openplan-proxmox)
stack, in the order its README gives, `argocd` last.
`provisioning` gives the setup Jobs their credentials and service account,
and `argocd` brings prod up. Applied earlier, prod's setup fails until the
rest is there, and its sync retries every few minutes until then.

Argo CD's `default` AppProject allows both things the Applications need:
hooks in the namespace `openplan-provisioning`, and, for previews, Namespace
resources. A narrower project must allow both too.

## What the Application passes

Prod's is [`argocd/apps/prod.yaml`](argocd/apps/prod.yaml) (see Prod), and
each preview's comes from [`argocd/apps/previews.yaml`](argocd/apps/previews.yaml)
(see Previews). Each one needs:

- **The destination namespace `openplan-<name>`.** Prod's needs no
  `CreateNamespace`: the setup Job creates the namespace before anything is
  put in it.
- **For a preview, the finalizer `resources-finalizer.argocd.argoproj.io`.**
  Without it, deleting the preview's Application leaves its namespace, and
  its cleanup never runs. Prod's has none, on purpose.
- **These Helm values:**

| Value | prod | a preview, PR 7 |
|---|---|---|
| `instance` | `prod` | `pr7` |
| `preview` | `false` (the default) | `true` |
| `openplan.image.tag` | the synced commit's images, `sha-$ARGOCD_APP_REVISION` (see Prod) | the PR's images, `pr7-<head commit>` |
| `openplan.ingress.host` | `live.openplan.run` | `pr7.live.openplan.run` |
| `openplan.oidc.issuerURL` | `https://live.openplan.run/dex` | `https://pr7.live.openplan.run/dex` |
| `openplan.s3.bucket` | `openplan-prod` | `openplan-pr7` |
| `openplan.api.firstAdminIDs` | empty: nobody | not passed: the two in `values.yaml` (see Sign in with GitHub) |
| `openplan.api.workloadIdentityIssuer` | prod's folder in a public R2 bucket (see Signing in to AWS) | not passed: its own `/oidc`, which AWS can't reach |

The rest is in [`values.yaml`](instance/values.yaml) and is the same for
every instance. The render fails, naming the value, if:

- the name isn't a lowercase letter, then up to 30 lowercase letters and
  digits;
- the namespace or bucket doesn't follow the name;
- the host is empty, or the issuer isn't `https://<host>/dex`;
- the image tag is empty;
- a preview isn't named `pr<N>`, or its host doesn't start with its name.

## Prod

The `argocd` template installs one root Application, `openplan-proxmox`. It
deploys whatever [`argocd/apps`](argocd/apps) holds on `develop`, and
[`prod.yaml`](argocd/apps/prod.yaml) there is prod's Application.

**Prod follows `develop`** (owner, 2026-12-19). When a commit lands on
`develop`, Argo CD syncs prod to it within a few minutes. It uses the
instance chart at that commit and the images `publish.yml` builds from it,
`sha-<commit>`. Argo CD puts the commit into the image tag itself
(`sha-$ARGOCD_APP_REVISION`), so the chart and the images always match.

**Each sync waits for its images.** CI publishes a commit's images about 10
minutes after it lands, so every sync starts with a gate (see below). Until
the images exist, nothing is touched, and prod keeps running its previous
version. A failed build leaves prod there until the next commit that builds.
The setup Job keeps prod's Secret on every sync, so its data stays readable.
openplan's migrations only run forward, so a bad commit can't be undone by
going back to an older one.

**Holding prod on one commit** means setting `targetRevision` in
`prod.yaml` to that commit's 40-character sha. Its images follow, but only a
commit on `develop` has `sha-` images. Set it back to `develop` to follow
again. `test.sh` accepts these two forms only.

**Prod's first deploy needs this chart on `develop`.** Until then, `develop`
has no `argocd/apps` for the root to read, and no commit there has the
chart.

**Argo CD never deletes prod.** Prod's Application has no finalizer, so if
it goes, Argo CD stops managing prod and deletes nothing: its namespace,
Secret, databases and bucket stay. Deleted by hand, it comes straight back,
because the root puts it back. Only removing `prod.yaml` from git, or the
root itself, takes it away, and `test.sh` fails a branch without
`prod.yaml`.

**Trying a branch** means setting the `argocd` template's `apps_revision`
to it. Then the branch's `prod.yaml` is prod's. A branch that follows an
older commit downgrades prod. Do it on a throwaway cluster, or only with a
branch whose `prod.yaml` matches `develop`'s, and set it back to `develop`
afterwards.

## Previews

**Label a PR `preview`, and it gets its own openplan** at
`pr<N>.live.openplan.run`, with its own data, from the PR's own code.

- **It comes up within a few minutes of its images.** The ApplicationSet in
  [`previews.yaml`](argocd/apps/previews.yaml) checks GitHub every 2
  minutes for open PRs with the label, and creates the Application
  `openplan-pr<N>` for each. `preview-images.yml` builds the PR's images
  (`pr<N>-<commit>`) on each push, and the images gate holds the sync until
  they exist.
- **A push to the PR updates its preview** to the new commit, the same way.
  If the preview was waiting for a commit whose build failed or was
  cancelled, that sync has to end first, which takes about 20 minutes.
- **Closing or merging the PR, or removing the label, deletes the preview**
  within a few minutes: its namespace, databases, role, bucket and user. It
  waits for a running sync in the same way.
- **Sign in** as `admin@openplan.local`, with the shared admin password
  (see Agents), or else the preview's own: `kubectl -n openplan-pr<N> get
  secret openplan-instance -o jsonpath='{.data.dex-admin-password}' |
  base64 -d`.
- **To see what someone without a role sees,** sign in as
  `member@openplan.local`, with the same password. Only previews have this
  account. A role you give it stays until you take it away or the preview
  goes.

**Only label PRs from people you'd trust with the cluster** (owner,
2026-12-20). A preview runs its PR's own chart, hooks included: its images
gate, setup and cleanup Jobs, the last two holding the cluster's database
and storage admin credentials. **Never label a fork's PR:** Argo CD would
run the fork's own chart, gate and hooks included, with those credentials.
Nothing removes the label automatically; on a public repository, GitHub
blocks the trigger a workflow would need to edit a fork's PR.

**The GitHub token.** The ApplicationSet lists PRs with the `argocd`
template's `github_token`: a fine-grained token with read access to this
repo's pull requests. It's optional. Without it, the template stores an
empty one, which Argo CD reads as unauthenticated. GitHub then allows 60
requests an hour from the cluster's address, and polling uses half of
them.

**Argo CD never prunes the ApplicationSet** (`Prune=false`). Pruning it
would delete every preview and drop its data, as a branch without
`previews.yaml` tried through `apps_revision` would. To retire previews,
take the label off every PR, then delete the ApplicationSet by hand.

**A few at a time.** Nothing reserves CPU or memory, so previews share the
nodes with prod. Remove the label from previews you're done with.

**Destroying the `argocd` template removes previews' cleanups with it.** A
preview's Application waits on its finalizer, which needs Argo CD running.
Remove the `preview` label from every open PR first, and wait for the
previews to go.

## What a sync does

1. **Before the sync (PreSync):** the Job `openplan-<name>-images`, in
   `openplan-provisioning`. It waits, up to 30 minutes on prod and 10 on a
   preview, until the api, executor and web images at the instance's tag are
   published. Past that, it fails, and the sync's retry starts it again.
   Nothing below runs until it passes.
2. **Wave -2, previews only:** the Namespace, so deleting the Application
   deletes the Namespace and everything in it.
3. **Wave -1:** the Job `openplan-<name>-setup`, a Sync hook in
   `openplan-provisioning`. In order, it:
   - generates any password or key the Secret doesn't have yet;
   - creates the role and the databases on Postgres, and the bucket, the
     user and its policy on MinIO;
   - writes the Secret.

   On a later sync it reuses the Secret's values, so nothing rotates.
   Every step can run again, so a setup that failed halfway finishes on the
   next sync. Prod retries a failed sync until it succeeds. A preview
   retries it once, then waits for the PR's next commit or a manual sync.
4. **Wave 0:** Temporal, Valkey, Dex and openplan.

**Argo CD deletes nothing while a sync runs.** If a preview outlives its PR,
look for a sync that doesn't end, and end it with Terminate on
`openplan-pr<N>` in Argo CD. The deletion then goes ahead by itself, cleanup
included.

A preview also gets the PostDelete hook `openplan-<name>-cleanup`. Once
Argo CD has deleted the Application's resources, the hook drops the
databases, the role, the bucket, the MinIO user and its policy. An error from
Postgres or MinIO fails the Job, and Argo CD deletes it and runs it again
until it succeeds, so the preview's Application stays in deletion and the
data isn't left behind unseen. Each attempt's logs go with its Job: read
them while it runs (`kubectl -n openplan-provisioning logs
job/openplan-<name>-cleanup`). To give up on a cleanup that can't succeed,
remove the Application's finalizers, then drop the preview's databases,
role, bucket and user by hand:

```bash
kubectl -n argocd patch application openplan-<name> --type json -p '[{"op":"remove","path":"/metadata/finalizers"}]'
```

Prod has no cleanup: deleting prod's Application leaves its namespace, its
Secret and its data.

## Signing in

Sign in as `admin@openplan.local`: an admin on every preview, a viewer on
prod. Its password is the shared admin password, when the `provisioning` template has
one (see Agents). Otherwise each instance has its own, which this reads:

```bash
kubectl -n openplan-<name> get secret openplan-instance -o jsonpath='{.data.dex-admin-password}' | base64 -d
```

Or sign in with GitHub, once it's set up.

## Sign in with GitHub

Dex offers GitHub next to the password (#956) whenever `values.yaml` has
`github.clientID`. Until the `provisioning` template has the app's secret,
signing in with GitHub fails and the password still works. One GitHub OAuth
app serves prod and every preview.

**Setting it up, once:**
1. Create a GitHub OAuth app (GitHub: Settings, Developer settings, OAuth
   Apps). Homepage `https://live.openplan.run`, callback
   `https://live.openplan.run/dex/callback`.
2. In the app, **turn on wildcard matching for that callback.** It's what
   lets each `pr<N>.live.openplan.run` use the same app. GitHub warns that it
   lets an authorization code go to any subdomain of the callback's host;
   every `*.live.openplan.run` name is this cluster's, and only on the
   tailnet.
3. Put the client ID in `values.yaml`, as `github.clientID`. It's public:
   every sign-in URL carries it.
4. Generate a client secret. Set it as the stack credential
   `TF_VAR_github_client_secret`, marked sensitive, and apply the
   `provisioning` template. Each instance takes it on its next sync, and its
   Dex restarts.

**Who can sign in.** Any GitHub account that reaches the tailnet. Without a
grant it can't read or do anything.

**Who is an admin.** On a preview, two accounts from its first start:
`admin@openplan.local`, for agents, and the owner's GitHub account.
`openplan.api.firstAdminIDs` in `values.yaml` names them. It counts only while
nobody is an admin, so whoever is removed on Access stays removed. Prod names
nobody (`argocd/apps/prod.yaml`): its admins are the ones on its Access page.
The way back in, for whoever may run commands in the cluster:

```bash
kubectl -n openplan-prod exec deployment/openplan-prod-api -- openplan-api make-admin <id>
```

**Rotating the secret:** each instance takes a new secret only on its next
sync, so keep the old one working until they all have. GitHub lets an OAuth
app hold more than one client secret: generate the new one, set it and apply
`provisioning`, let each instance sync, then delete the old one in the app.
**Removing the credential doesn't revoke it:** each instance keeps the last
one. Deleting a secret in the GitHub app revokes it everywhere.

## Signing in to AWS

Prod's runs can sign in to AWS without static keys
([workload identity](../../docs/workload-identity.md)). AWS has to fetch
openplan's issuer documents, and it can't reach the tailnet, so prod's issuer
is the folder `prod` at the public address of the R2 bucket `openplan-oidc`,
set in [`prod.yaml`](argocd/apps/prod.yaml). Previews keep their own address
as issuer, so they can't sign in to AWS this way.

**One folder for each instance** (owner, 2027-01-02). Every instance signs
with a key of its own, and AWS always reads `<issuer>/.well-known/`, so an
instance's name goes in its issuer, never in a file's name.

**Publishing the documents.** Nothing copies them to the bucket by itself. Do
it once prod serves the issuer, and again whenever prod's database is
recreated, which makes a new signing key. From the tailnet, signed in to
Cloudflare:

```bash
issuer=https://pub-fc2be57f49d84f7b88107a28b90317f7.r2.dev/prod
dir=$(mktemp -d)
for doc in openid-configuration jwks.json; do
  curl -fsS "https://live.openplan.run/oidc/.well-known/$doc" -o "$dir/$doc"
done
if grep -qF "\"issuer\":\"$issuer\"" "$dir/openid-configuration"; then
  for doc in openid-configuration jwks.json; do
    cf r2 objects put "prod/.well-known/$doc" --bucket-name openplan-oidc \
      --file "$dir/$doc" --content-type application/json
  done
  # No output: AWS sees the key prod signs with.
  curl -fsS "$issuer/.well-known/jwks.json" | diff "$dir/jwks.json" -
else
  echo "prod doesn't serve this issuer yet: nothing copied"
fi
```

- **Keep the address.** Every AWS role's trust policy names it, so a new one
  means creating every identity provider and trust policy again. Cloudflare
  rate-limits `r2.dev` addresses and means them for development. When it
  refuses a fetch, a run can fail to sign in.
- **Keep write access to yourself.** Whoever can write to the bucket decides
  which tokens AWS accepts, in every folder. No stack's R2 token may reach
  it, the one for Terraform state included.

## Agents

An agent, such as a Claude session or a Playwright run, signs in the way a
person does: it opens the instance, posts Dex's login form, and keeps the
session cookie. openplan has no API tokens yet. So an agent needs two
things: a place on the tailnet, and the admin password.

**One password for every instance** (owner, 2026-12-20).
- Set the stack credential `TF_VAR_admin_password`, 16 to 72 characters,
  marked sensitive, and apply the `provisioning` template.
- Each instance takes it on its next sync, replacing its own: prod on the
  next `develop` commit, or now with Sync on `openplan-prod` in Argo CD; a
  preview when it's created, or on its next push.
- Give the agent the same value as `OPENPLAN_ADMIN_PASSWORD`.
- Changing the credential works the same way: on each instance's next sync,
  the setup Job writes the new password and restarts Dex. Sessions already
  signed in keep working.
- **Removing the credential doesn't revoke the password:** each instance
  keeps the last one as its own. To revoke it, set a new one.

**On the tailnet.** Instances answer only there.
1. In the tailnet policy, let your admins own the tag `tag:agent`
   (`"tag:agent": ["autogroup:admin"]` under `tagOwners`).
2. Let the tag reach Traefik on 443, under `grants`. It reaches nothing else
   only if the policy has no allow-all rule; the default policy has one.
   ```json
   {"src": ["tag:agent"], "dst": ["tag:k8s"], "ip": ["tcp:443"]}
   ```
3. Join the agent's machine with that tag: `sudo tailscale up
   --advertise-tags=tag:agent`.

**Signing in from a script.**

```bash
host=https://pr7.live.openplan.run   # or https://live.openplan.run
jar=$(mktemp)
auth=$(curl -sS -c "$jar" -b "$jar" -o /dev/null -w '%{redirect_url}' "$host/v1/auth/login")
form=$(curl -sS -c "$jar" -b "$jar" -o /dev/null -w '%{url_effective}' -L \
  "$(printf '%s' "$auth" | sed 's#/dex/auth?#/dex/auth/local?#')")
printf '%s' "$OPENPLAN_ADMIN_PASSWORD" | curl -sS -c "$jar" -b "$jar" -o /dev/null -L \
  --data-urlencode login=admin@openplan.local --data-urlencode password@- "$form"
curl -sS -b "$jar" "$host/v1/me"   # 200: signed in
```

The first request is openplan sending the browser to Dex, which asks which
way to sign in. The second skips that question: `/dex/auth/local` is the
password, and it lands on Dex's login form. Posting the form ends on openplan
with the `openplan_session` cookie in the jar, and every `/v1` call takes it.
The password goes to curl on stdin, so it never shows in a process list.
With Playwright, open the instance, choose Sign in, then "Log in with
Email", and fill in the form. On a preview, `member@openplan.local` signs in
the same way, with the same password and no role.

**Which commit is live.** `curl -sS -b "$jar" "$host/v1/version"` answers with
the commit the instance runs, on prod and on a preview alike. The runbook has
[a loop that waits for one](../../docs/operations.md#which-version-is-running).

**Change things in previews, not prod.** The admin can create stacks and
apply real infrastructure. On prod, an agent should only look.

## Limits

- **No backups.** Every instance's databases and bucket sit on the shared
  Postgres and MinIO, each on one node's disk.
- **Nothing reserves CPU or memory.** The instances sit idle, so they share
  the nodes. Under memory pressure, any pod can be killed, prod's included.
- **A preview's hooks run the PR's code with the cluster's admin
  credentials.** Its setup and cleanup Jobs render from the PR. They run as
  a service account that can read every Secret, and they hold the Postgres
  `provisioner` login and MinIO's root. Accepted (owner, 2026-12-20) while
  only trusted people can push; see Previews.
- **Temporal reaches Postgres without TLS,** inside the cluster.
- **Running a plan is untested on this cluster.** The executor runs each
  plan in gVisor and sets `appArmorProfile: Unconfined`. Whether a k3s node
  on Debian honours that is unproven (see openplan's chart
  [README](../helm/openplan/README.md)). The end-to-end run started the
  executor but ran no plan.

## Tests

`test.sh` renders the chart and checks what every instance must get. It
builds the wrapped chart into the chart's folder, so run it on a copy, as
`make check` does:

```bash
docker run --rm -v "$PWD:/src:ro" --entrypoint sh alpine/helm:4.1.1 \
  -c 'mkdir /w && cp -r /src/deploy /w && cd /w && sh deploy/proxmox/instance/test.sh'
```

CI's helm job runs it, and so does `make check`.
