# openplan Architecture

openplan's trust boundaries, roles, failure contracts, audit trail, secrets
and threat model are in the [security architecture](security-architecture.md).

This document describes openplan's current MVP product model, system architecture, execution workflows, persistence boundaries, security posture, and deferred design topics. For setup and local development, see the [project README](../README.md).

## Goals

- Let users register Terraform templates from GitHub repositories.
- Let users create stacks and add templates to those stacks.
- Let users configure Terraform variables from the UI, with sensitive ones set as Environment secrets.
- Run Terraform `plan`, `apply`, and `destroy` from the UI.
- Use a Go workflow engine to orchestrate long-running operations.
- Start every Terraform run in a fresh empty working directory.
- Persist product metadata, activity history, run state, logs, and artifacts.
- Use a stable Terraform workspace per installed stack template.
- Keep the MVP fast by running Terraform in executor activity processes, not Kubernetes Jobs.

## Non-Goals For MVP

- Managed Terraform backend provisioning.
- Automatic data sharing between templates in a stack.
- Secret Terraform variable collection in the UI.
- Full RBAC or approval policy engine.
- Multi-provider Git integrations beyond GitHub.
- Kubernetes Job based Terraform execution.
- Persisting binary Terraform plan files for exact approved-plan apply.

## Architecture

The MVP uses Temporal OSS as the durable workflow engine, Postgres as the application product database, S3-compatible object storage for logs/artifacts, Valkey to carry a running command's output to the UI. Execution credentials are stored in Postgres, encrypted with the api's credential key (see Credentials). Temporal also has its own persistence database for workflow history, timers, task queues, signals, and retry state.

The architecture also defines a pluggable `EventBus` interface for system events and future pub/sub needs, which can start as a no-op and later swap in Redis, NATS JetStream, Kafka, or another broker without changing API or workflow semantics. Live log output does not go through it: Valkey carries it between processes (see Logs).

The system is split into a control plane and a data plane. The API process is the control plane: it serves HTTP, owns the database and every key, runs the queue loop that turns committed intents into workflow starts, and polls Temporal's `control` task queue for workflow tasks and the activities that write product state. The executor process is the data plane: it polls only the `execution` task queue and runs workspace preparation, source checkout, and Terraform. It holds no database URL and no encryption key, only its artifact store and Valkey credentials. Neither process calls the other; every exchange goes through Temporal, except a running command's output, which the executor appends to Valkey for the API to read (see Logs). [Apply run sequence](apply-run-sequence.md) walks an apply through every round trip.

```text
UI --> openplan-api  (control plane)                      Temporal Server
         HTTP                                                 ^       ^
         queue loop ---------- start workflow ----------------+       |
         worker on "control" -- poll / respond ---------------+       |
           workflows, status and log writes,                          |
           template sync, credential sealing                          |
              |                                                       | poll / respond
              v                                                       | "execution"
         App Postgres                                                 |
           product state, work_queue                    openplan-executor  (data plane)
                                                          PrepareWorkspace (run key)
                                                          FetchSource, RunTerraform --> tofu
                                                          no database, no keys
                                                                      |
                                                                      v
                                              artifact store, Valkey, cloud APIs, state backends
```

## Core Boundaries

The platform has three important boundaries:

```text
Stack         = composition boundary
StackTemplate = Terraform state boundary
TemplateRun   = execution boundary
```

A `Stack` groups templates and stack-level metadata. A `StackTemplate` represents one template installed into one stack and owns a stable Terraform workspace. A `TemplateRun` represents one `plan`, `apply`, or `destroy` execution against one `StackTemplate`.

`StackRun` exists only for coordinated multi-template operations. The main MVP use case is destroying a whole stack in a controlled order.

## Major Components

### UI

The UI supports:

- Connecting a tenant to GitHub.
- Registering templates from GitHub repository, ref, and path.
- Creating stacks.
- Adding tags to stacks as key-value pairs.
- Adding templates to stacks.
- Entering template input values, and the Environment secrets that set sensitive ones.
- Triggering `plan`, `apply`, and `destroy`.
- Viewing run lifecycle, activity events, and live logs.
- Pressing a dummy approval button for apply operations.

### API Server

The API server is responsible for:

- Validating requests.
- Using mock user identity for MVP.
- Creating and reading product records in Postgres.
- Atomically creating queued template runs and their Postgres workflow-outbox entries.
- Starting template-sync workflows directly in Temporal.
- Starting the workflows that plan and apply runs.
- Serving UI-facing run, stack, template, and log endpoints.
- Exposing live log streams to the UI.

The API does not execute Terraform and does not communicate directly with the executor; both talk only to Temporal.

### Temporal

Temporal is the execution coordinator. It owns workflow durability, task queues, retries and timers. It doesn't hold approval waits: a plan waiting for approval is a database row, and no workflow runs while it waits.

Work is split across two task queues, named by constants in `internal/domain`:

```text
control     workflow tasks and control activities; polled by the API
execution   workspace, source, and Terraform activities; polled by executors
```

Operation type is represented in run metadata:

```text
plan | apply | destroy
```

Every executor replica enables Temporal Session Workers. A `TemplateRun` is
carried by up to two workflows, `TemplatePlanWorkflow` and
`TemplateApplyWorkflow` (`internal/workflows/template_run.go`), and each opens
a session of its own for its filesystem-dependent work, so workspace
preparation, source checkout, and Terraform activities stay on the same
executor replica within that phase. The plan's session ends with the plan: an
apply or destroy run's plan with changes is saved, encrypted, to the artifact
store, and the plan workflow ends there, releasing its executor while the run
waits for approval. Approving starts the apply workflow, whose session usually
lands on a different executor: it fetches the same commit again, restores the
saved plan and its lock file, runs init, and applies that plan. An
auto-approved apply has only the apply workflow, which plans and applies in
one session. Each session has a 10-minute creation timeout, which is how long
a phase waits for a free executor, and a 24-hour execution timeout, which
bounds that phase. Status activities can run independently. Run metadata and
status are persisted in Postgres, while completed logs and saved plans are
uploaded to the configured artifact store. The live workspace and phase-log
spool remain executor-local until the activity completes, so an executor crash
can lose in-flight local output.

Each Terraform command inside that session is bounded separately by
`OPENPLAN_TERRAFORM_TIMEOUT` (default 45 minutes), read by the API and stamped
onto the workflow input when the run is dispatched, so the budget a run started
with stays visible in its history. The ceiling is per command, not per run: a
run issues `init`, workspace selection, and then `plan`, `apply`, or `destroy`,
and each gets the full budget. While a command runs, the executor heartbeats
every 20 seconds, and Temporal fails the activity if two minutes pass without
one -- six intervals of slack, because a Terraform command is not retried and a
heartbeat lost to a pause should not kill a run mid-apply. The heartbeat
carries no payload: Temporal reads only its arrival, so what keeps the activity
alive is that one came, not what it said.

### Valkey

Valkey (or any server speaking the Redis protocol) carries each running command's output from the executor that runs it to whichever API replica a viewer is on. It is required: the API and the executor both refuse to start without it. It holds only live output, in memory, with no persistence and `maxmemory-policy noeviction`; finished logs come from the artifact store. Each process signs in as its own user, and the executor's can only append. See Logs.

### Executors

Executors are Go processes that poll the `execution` task queue and run the activities that sit next to tenant Terraform. They open no database connection and parse no key. Secrets a run needs, the repository token and the credential environment, are sealed on the control plane to an X25519 key the executor generates for that run in `PrepareWorkspace` (`internal/runseal`), so Temporal history holds only a public key and ciphertext. Results, including uploaded log metadata, return to the control plane through Temporal. Their one new route outside Temporal, beside the artifact store and GitHub, is to Valkey, as a user that can only append live output (see Logs).

The queue loop runs in the API. Multiple API replicas can safely run it because claims use short Postgres leases and `FOR UPDATE SKIP LOCKED`; no database transaction remains open during the Temporal RPC.

For MVP, executors use a local process runner:

```text
LocalTerraformRunner
```

Each Terraform-compatible activity uses the OpenTofu CLI (`tofu`) and:

- Creates a fresh temporary working directory.
- Clones the template GitHub repository.
- Checks out the selected ref.
- Changes into the template root path.
- Reads `template.yaml` as metadata when needed.
- Runs `tofu init`.
- Selects or creates the assigned Terraform workspace.
- Runs `tofu plan`, `tofu apply`, or `tofu destroy`.
- Streams redacted logs.
- Persists redacted logs.
- Cleans up the temporary working directory.

The runner should be implemented behind an interface so a future `KubernetesJobRunner` or sandboxed runner can be added without changing workflow semantics.

### Runner Security

Terraform code is untrusted. A template is arbitrary code: OpenTofu/Terraform providers, provisioners, external data sources and `local-exec` run anything inside the executor pod, with access to the run's injected credentials. Publishing templates is limited to editors, but that only limits who can write a template, not what its code can do. Every executor-side design must assume the template is hostile.

Every executor activity that touches tenant content runs in a gVisor sandbox of its own (#245), started by the executor with runsc: `FetchSource`, each `RunTerraform` command, `UploadLog`, `UploadPlan` and `DownloadPlan`. The Temporal worker stays outside every sandbox, with its connection to Temporal and the run keys. A sandbox boots a read-only guest root (tofu, git, CA certificates and the executor binary) and runs the activity's body as `openplan-executor activity <name>`. `internal/sandbox` holds the mechanism; `internal/activities` splits each activity into a worker-side shim and the body.

| Mechanism | What it stops | Where |
|---|---|---|
| A fresh gVisor sandbox per activity, with its own kernel (gVisor's Sentry) and process space | A run reading another run's processes, files or credentials, or the executor's; a kernel exploit reaching the executor's kernel | `runsc.go`, `bundle.go` |
| Credentials only over stdin; tofu's sandbox gets only the run's cloud credentials; storage access and the plan key only in sandboxes that run no tenant code | Template code holding the artifact store's keys, the plan key or the Temporal identity | `internal/activities/template_run.go`, `bodies.go` |
| An environment built from scratch | The executor's own environment reaching a sandbox | `env.go` |
| A network namespace per sandbox, wired to the executor's network through a bridge and NAT; its port on the bridge isolated, and traffic between sandboxes dropped; DNS through a relay in the executor | A run reaching another run's sandbox over the network; a sandbox taking the executor's own address, which runsc would do in the executor's namespace | `network.go`, `dns.go` |
| Memory (with no swap), CPU and process limits per sandbox, or no sandbox | One run starving the others | `bundle.go`, `cgroup.go` |
| The worker never opens a path a sandbox wrote, and our code inside a sandbox reads tofu's files as regular files only, without following links out | A planted symlink turning the worker, or a storage sandbox, against its own secrets | `frame.go`, `files.go` |
| With `EXECUTOR_WORKSPACE_MIB` set (off by default), each run's workspace on a tmpfs of that size, with inodes in proportion; the executor refuses to start unless `EXECUTOR_MAX_SESSIONS` of them fit in its memory | One run filling the disk, or the inodes, for the others; a run that fills its own failing with a bare I/O error | `workspace.go`, `internal/config` |
| The log spool outside the workspace, capped at 64 MiB per command | tofu editing its own log; one run filling the disk through its output | `internal/activities/spool.go` |
| Sandbox user 70000, no capabilities, `no_new_privs` | Template code holding any privilege inside its sandbox | `bundle.go` |

What it does not cover:

- Egress: a sandbox reaches whatever the executor reaches, through NAT. tofu reaches Temporal, the api, Postgres, Valkey and the cloud metadata address. Block the metadata address outside openplan (on AWS, require IMDSv2 with a PUT response hop limit of 1, since a hop limit alone doesn't block IMDSv1; a NetworkPolicy on Kubernetes).
- Temporal has no access control yet (#246).
- The run's own cloud credentials: tofu needs them, so a template's author can use or copy the credentials of whoever runs it. With [workload identity](workload-identity.md) those are a token that lives one command's budget and a role per phase, so plan, which runs before approval, can be given a role limited to reading (and writing its own state).
- Disk, unless `EXECUTOR_WORKSPACE_MIB` is set: the runs on an executor share its run root, and one that fills it fails the others.
- Escaping gVisor: code that escapes lands as root in the executor container, which runs with `SYS_ADMIN` and with Docker's seccomp and AppArmor profiles off.

[SECURITY.md](../SECURITY.md) lists these gaps with openplan's others.

MVP executor deployments should use the following guardrails:

- Run the executor as `docker-compose.yaml` does: root with `cap_drop: [ALL]`, `cap_add: [SYS_ADMIN, SETUID, SETGID, SETFCAP, CHOWN, NET_ADMIN, NET_RAW]`, `no-new-privileges`, `seccomp=unconfined`, `apparmor=unconfined`, `net.ipv4.ip_forward=1`, a private cgroup namespace, and the run root (mounted `exec`, since providers run from it) and sandbox state on tmpfs. On Kubernetes that takes the Pod Security level "privileged" and an allowed `net.ipv4.ip_forward` sysctl. The executor refuses to start without any of these.
- Keep the sandboxes' subnet (`EXECUTOR_SANDBOX_SUBNET`, default `10.237.0.0/24`) clear of every network tofu must reach: addresses inside it route to the sandboxes' bridge.
- Avoid host mounts and shared writable volumes beyond the artifacts volume.
- Inject only the credential sets required for the target stack or template run, and prefer short-lived credentials: on AWS, [workload identity](workload-identity.md) instead of a static key.
- Avoid persisting secret values to Postgres, object storage, Temporal payloads, or logs; known values are redacted before a log is spooled.
- Separate executors by task queue or deployment if future tenants, templates, or credential sets require stronger trust boundaries.

Further isolation, such as a Kubernetes Job per run, remote runners, or per-tenant runner pools, remains a deferred design topic. `sandbox.Runner` is the seam: a backend that runs a job somewhere else needs no change to the activities.

## Go Package Layout

The Go implementation should keep product concepts, application use cases, adapters, and execution orchestration separated by package boundaries.

```text
cmd/
  api/
  executor/

internal/
  domain/
  app/
  api/
  auth/
  postgres/
  dispatch/
  temporal/
  workflows/
  activities/
  runner/
  terraform/
  githubapp/
  secrets/
  artifacts/
  events/
  logsink/
  locks/
  config/
```

Package ownership:

- `cmd/api`: control plane boot: config loading, dependency wiring, HTTP server, the queue loop, and the Temporal worker on the `control` queue. With words after its name it runs one command instead, `make-admin`.
- `cmd/executor`: data plane boot: Temporal worker on the `execution` queue with the execution activities. No database, no keys.
- `internal/domain`: the product's core entities and shared contracts, including IDs, statuses, operation types, validation helpers, entities such as `Tenant`, `Template`, `Stack`, `StackTemplate`, `TemplateRun`, `StackRun`, and `Credential`, plus Temporal workflow payloads, signal names, query names, and constants. Keep this package focused on stable cross-boundary data contracts; concrete behavior and side effects belong in the packages that own them.
- `internal/app`: application use cases such as creating stacks, registering templates, adding templates to stacks, starting runs, approving runs, discarding plans, listing runs, and fetching log metadata. This package owns use-case interfaces for persistence, workflow dispatch, events, locks, artifacts, and secrets; concrete adapters implement those interfaces outside `app`.
- `internal/api`: HTTP handlers, request and response DTOs, routing, SSE endpoints, API validation, and mapping API input into app commands.
- `internal/authorization`: embedded OpenFGA and the only authorization package. It owns the model, in-process store and model bootstrap, `Can`/`CanAll`/`ListGrants` checks, and `Grant`/`Revoke` tuple writes that join the caller's Postgres transaction. `app` calls it directly; there is no provider port. See [Authorization](#authorization).
- `internal/postgres`: Postgres repositories, transactions, SQL queries, persistence models, workflow-outbox operations, and migration helper code.
- `internal/temporal`: Temporal client adapter that implements `app` workflow-dispatch interfaces and is wired in `cmd`. API and app code should depend on interfaces, not on this adapter package directly.
- `internal/workflows`: deterministic Temporal workflow definitions such as `TemplatePlanWorkflow`, `TemplateSyncWorkflow`, and future `StackRunWorkflow`.
- `internal/activities`: Temporal activities that perform side effects such as cloning repositories, parsing templates, acquiring locks, running the OpenTofu CLI for Terraform-compatible operations, persisting logs, and writing activity events.
- `internal/runner`: the OpenTofu-backed `LocalTerraformRunner` and the `LocalGitRunner`, which build their commands and start them through the shared `CommandExecutor`.
- `internal/githubapp`: GitHub App integration, installation token generation, repository clone helpers, and ref-to-commit resolution.
- `internal/artifacts`: object storage adapter, redacted log artifact writes, plan summary artifacts, and artifact key generation.
- `internal/logsink`: a command's output from where it is written to where it is read: the spool file on the executor (its name and the sink that opens it in the run's logs directory), and live output through Valkey: the stream key and entry format, the executor's flusher that publishes the spool as it grows, and the api's registry of tailers that feeds the SSE endpoint.
- `internal/config`: environment and config structs, default values, and config validation.

Temporal workflows should stay thin and deterministic. Workflows decide sequence; activities perform side effects through interfaces.

Workflow code may import `domain` and Temporal SDK packages, but it should not import concrete adapters such as `postgres`, `githubapp`, `secrets`, `artifacts`, or `logsink`.

Package dataflow:

```text
                   core entities and shared contracts
                      +----------------------+
                      | internal/domain      |
                      +----------+-----------+
                                 ^
                                 |
cmd/api                         |                   cmd/executor
  config + wiring                |                     config + wiring
        |                        |                           |
        v                        |                           v
+----------------+        +------+-------+          +--------------------+
| internal/api   +------->+ internal/app |          | internal/workflows |
| HTTP/SSE DTOs  |        | use cases    |          | deterministic      |
+-------+--------+        +------+-------+          +---------+----------+
        |                        ^                            |
        |                        | app-owned interfaces       |
        |                        |                            v
        |              +---------+----------+       +--------------------+
        |              | concrete adapters  |       | internal/activities|
        |              +---------+----------+       | side effects       |
        |                        |                  +---------+----------+
        |                        |                            |
        |                        v                            v
        |              postgres, temporal,          runner, terraform,
        |              events, artifacts,           githubapp, secrets,
        |              secrets, locks               artifacts, events,
        |                                             logsink, locks,
        |                                             postgres
        |
        v
internal/auth
tenant/user context
```

The API composition path additionally wires `internal/postgres` as the durable work queue, `internal/queue` as the claim/retry loop, and `internal/temporal` as the workflow starter, assembled in `cmd/api`.

## Template Model

Templates are GitHub sourced in MVP.

```text
Template
  tenant_id
  github_installation_id
  repo_owner
  repo_name
  default_ref
  root_path
  metadata from template.yaml
  inferred Terraform variables
```

Template source is identified by:

```text
repo_owner/repo_name
ref
path
```

`template.yaml` is intentionally metadata-only:

```yaml
name: vpc
description: Creates a VPC
tags:
  - network
  - aws
```

It does not define input schema, secret schema, dependency schema, or backend config.

## Template Registration Workflow

Template registration and refresh run as background Temporal workflows.

A refresh starts when someone presses Sync, and on its own when a template's branch moves
(#963). A Temporal Schedule, `template-poll`, starts `TemplatePollWorkflow` every
`OPENPLAN_TEMPLATE_POLL_INTERVAL` (5 minutes by default). Its one activity lists every template,
asks each repository once where its templates' branches point (`git ls-remote`, through
`internal/githubrepo`, the one place openplan reaches a template's repository), and queues an
ordinary sync for each template whose branch names a commit it has neither synced nor tried. The
repositories are asked one at a time and the syncs start 2 seconds apart (a delay on their queue
rows), so a push that moves a monorepo's every template doesn't clone it that many times at once; the
schedule's jitter, up to a fifth of the interval, keeps installs from polling GitHub in step. The poll
heartbeats as a Terraform command does, so one lost with its api delays the next by two minutes. The
sync carries that commit as its `resolved_commit_sha` from the start, and keeps it if it fails, so a
commit that fails validation is tried once, not every interval. Only branches are polled, and only
each template's own ref. A new revision moves no stack: nothing is planned or applied until someone
changes a stack's revision.

A commit is a new revision only when it changes the template (#1043); otherwise every commit to a
repository that templates share would read as an update to all of them. A template is everything in
its folder and in the folders of the modules it uses by a relative path, directly or through one
another (`internal/activities/template_folders.go`). When it may read something else, such as a path
with `..` in a string, a module whose source isn't written out, or a symbolic link out of those
folders, the whole repository counts, since a missed update is worse than a false one. Git keeps a
hash of every folder in a commit, so the sync hashes those of the template's folders
(`template_revisions.content_hash`), from its shallow clone and without reading a file. A sync of the
template's own ref whose hash is the latest revision's, on the same ref, makes no revision: it ends
up to date, on the latest one, and keeps the commit it read, which the poll compares the branch with.
Every sync locks the template's row before it compares or writes, so two at once take turns. A
revision synced before the hash was kept has none, which is never the same as any other.

A template can hold revisions from other refs than its own, and a stack can run one. Once that branch
is merged, following the template loses nothing, but the revision still names the branch it was first
synced from. So a sync of a template that has such revisions also fetches a history, commits only and
no files, and records on each whether that history has it (`template_revisions.in_latest_history`,
#978). The history is that of the last commit a sync found to be the latest revision, which can be
far past the revision's own: a merge that leaves the template alone makes no revision, and is a merge
all the same. The answer is null, not known, for the template's own ref,
from the moment latest moves until a sync answers again, and when the history can't be fetched, which
never fails the sync. A squash or rebase merge rewrites commits, so a branch merged that way reads as
not contained.

```text
TemplateSyncWorkflow
  -> generate GitHub App installation token
  -> clone repo/ref into fresh temp dir
  -> in a process of its own, limited in memory and time (template_reader.go):
  -> validate root path exists
  -> read template.yaml
  -> parse Terraform root module files
  -> extract variable metadata
  -> find the folders the template is made of
  -> back in the api: hash those folders
  -> persist template metadata and inferred variables, unless the hash is the latest revision's
  -> for revisions from other refs: is each in the branch's history?
  -> mark template active or invalid
```

The UI can show states such as:

```text
pending_validation
validating
active
invalid
```

Terraform variable parsing should use HashiCorp HCL/Terraform parsing libraries, not regex.

Inferred variable metadata includes:

- name
- type expression
- description
- required status
- default presence
- sensitive flag
- validation presence

A variable is considered required when the Terraform variable block has no `default`.

## Stack Model

A stack is a logical infrastructure composition.

```text
Stack
  tenant_id
  name
  slug
  tags
```

Stack tags are key-value pairs.

```text
environment = production
team        = payments
region      = us-east-1
```

### Deleting A Stack

A stack can be deleted once each template installed in it is destroyed, or is
one no apply ever started on (`domain.DeleteBlockReason`, #990). Whether one
started is read from its runs, not from its last apply alone, which a first
apply that failed part way doesn't set: a run that reached its `applying` step
may have changed something, however it ended, and so may one that recorded no
step at all, as runs from before migration 0029 didn't. An unfinished run is in
the way too. Whether it is destroyed is what its destroy reported, which can
[leave something running](operations.md#what-a-delete-can-leave-running).

The stack's row is marked, with who deleted it and when, not removed. What
goes and what stays:

| Goes | Stays |
|---|---|
| The stack, from every list and read | Its row, its installed templates, their runs, plan changes and logs |
| Its Environment entries and AWS connections, and its templates' | The audit trail |
| Its last activity | |
| Every role on it, and its link to the platform | The roles made in AWS for a connection |
| Its hold on its slug, and its templates' on the registry's | The registry's templates |

What stays is history that no route can read, since nobody can view the stack.
[Operations](operations.md#a-deleted-stacks-history) says how to read it with SQL.

The row is also the lock (`internal/postgres/delete_stack.go`). A delete takes
it `for update`, then looks at what is in the stack. Every write to what is in
a stack, an install or its configuration, a run's start, a role, an Environment
entry or an AWS connection, takes it `for key share` first, in its own
transaction, and finds no stack once a delete has won. So a delete either sees
what was written, and is refused or takes it too, or the write is `404`. A
change of the stack's own name, slug or tags takes it `for no key update`: it
waits for another change and for a delete, and holds up none of those writes.

## StackTemplate Model

A `StackTemplate` is one installed template inside one stack.

```text
StackTemplate
  stack_id
  key
  template_id
  desired_template_revision_id
  desired_config_json
  installed_config_json
  workspace_name
  pending_plan_run_id, pending_plan_at
  last_applied_run_id, last_applied_at
  lifecycle
```

"StackTemplate State" below says what these mean together.

The `StackTemplate` is the Terraform state boundary.

Each `StackTemplate` gets one stable, unique Terraform workspace name when it is created. That workspace remains attached to the `StackTemplate` for its full lifecycle.

Example:

```text
Stack: prod-payments
  vpc      -> workspace mtp_acme_prod_payments_vpc_a13f9c
  eks      -> workspace mtp_acme_prod_payments_eks_b47d21
  postgres -> workspace mtp_acme_prod_payments_postgres_91aa0e
```

The workspace name is:

- generated by the platform
- unique per `StackTemplate`
- stable across all runs
- not user-editable after creation
- included in run metadata and audit logs
- injected into every Terraform run

MVP requires workspace-compatible templates. The runner fails early if it cannot select or create the assigned Terraform workspace.

## StackTemplate State

What an installed template reports about itself is derived in one place,
`internal/domain/stack_template.go`, from its own row and the runs it points
at. People decide to apply from it, so it fails closed: anything it can't
verify reads as work still to do.

### Lifecycle

Whether the template can run at all (`StackTemplateLifecycle.CanRun`):

| Lifecycle | Runs it allows | Written by |
|---|---|---|
| `active` | any | the install |
| `destroying` | none | a destroy run's `destroying` event |
| `destroyed` | none; it lets go of its template, which can then be deleted | the `destroyed` event, or deleting the stack of a template no apply ever started on |
| `failed` | a destroy, which plans what is left (#576, #901) | a destroy run that fails after `destroying` |
| `orphaned` | none | nothing yet: the value is allowed, not written |

The app checks `CanRun` before it starts a run, and the store checks it again
in the transaction that inserts the run, with the template's row locked, so
no run is stored on a template a destroy has just ended (#907). At most one
unfinished run exists per template: the unique index
`template_runs_in_flight_idx` (migration 0021) refuses a second.

### Snapshots

Every state is the distance between two of three `(revision, config)` pairs:

- **desired**: `desired_template_revision_id` and `desired_config_json` on the
  row, what the next run will use;
- **the pending plan**: the run `pending_plan_run_id` names, an apply or
  destroy run whose plan has changes and waits for approval. `FinishPlan`
  sets it; any way that run ends clears it, along with the saved plan's key
  (`releaseRunPlan`). A plan run never becomes the pending plan;
- **the last apply**: the run `last_applied_run_id` names. An apply run's
  `applied` event sets it, and so does a plan or apply run whose plan found
  nothing to change, since what is live already matches it. A destroy never
  does.

The pending plan's and the last apply's revision and config are their runs'
own, read by primary key (migration 0055, #825), and both pointers are
foreign keys that keep the run from being deleted (0054). Each write is
idempotent: a control activity retried after a lost acknowledgement (#902)
keeps when the plan became pending or the run went live.

### Plan state and live state

Every stack template the API returns carries both:

- **`plan_state`**, the gate on apply: `none` with no pending plan, `matches`
  while the pending plan's revision and config equal desired, `stale` once
  either has moved. Approving refuses anything but `matches`
  (`409 plan-stale`). Configs compare the way jsonb compares them: by key,
  with numbers by exact value (#693).
- **`live_state`**: `never` with no last apply, `matches` while the last
  apply's revision and config equal desired, `differs` once either has
  moved. It gates nothing.

### Known limits

What the states deliberately don't say. None is a bug; each is a boundary to
know before building on them (from #187).

1. **They don't say whether a run is in flight.** Nothing the states read
   looks at a run's status. The web client gets that from the runs query, and
   the in-flight index keeps anything from starting on top of a running run,
   but something that reads only the states, such as a scheduler, sees
   `live: matches` while an apply is running.
2. **`live: matches` is a claim about intent, not about the
   infrastructure.** It means the last apply, or a plan that found nothing to
   change, ran with the desired revision and config. A change made outside
   openplan, in a cloud console say, moves no snapshot. Even a plan run that
   shows such a change leaves `live_state` as it was: it records its counts
   and nothing else. Knowing what is really there takes a refresh and
   somewhere to record it, which is the drift work (#150, #139, #140).

## Terraform Backend

MVP does not manage Terraform backend infrastructure.

Templates must bring their own backend configuration. The platform does not provision state buckets, state tables, encryption keys, or backend config files.

The platform still enforces workspace selection:

```text
tofu init
tofu workspace select -or-create=true <workspace>
```

The isolation contract is:

```text
backend owned by user/template
workspace owned by platform
```

MVP templates should use workspace-compatible remote backends. Backend state locking is required where the selected backend supports it, because the platform lock prevents concurrent openplan runs but does not replace Terraform's backend-level state lock.

Unsupported or risky backend configurations should fail validation or receive an explicit warning before execution. Examples include:

- local backends
- backends that do not support workspaces
- remote backends without state locking when locking is available
- backend configuration that changes unexpectedly between runs

Each run should record backend identity metadata, such as backend type and a normalized backend configuration hash when it can be safely derived without storing secrets. If backend identity changes between runs for the same `StackTemplate`, the system should emit an activity event and surface a warning in the UI.

## Inputs And Secrets

Template input schema is not declared in `template.yaml`.

The platform infers Terraform variables from root module `.tf` files and lets users enter their values from the UI.

Values are stored per `StackTemplate`:

```text
StackTemplate.config_json
```

At runtime, these values are rendered into Terraform variable input, such as:

```text
terraform.tfvars.json
```

That config is stored in the clear and returned to everyone who can view the stack, so it never holds the value of a variable marked `sensitive = true`: config validation refuses one with issue `sensitive`. A sensitive variable's value comes from an Environment secret named `TF_VAR_<name>`, on the stack or on the installed template. Secrets are encrypted, write-only and blanked in run logs; the config goes as `-var-file`, which outranks `TF_VAR_`, and since config never names a sensitive variable the secret is what Terraform reads, unless the template's own `terraform.tfvars` or `*.auto.tfvars` sets it: Terraform ranks those above `TF_VAR_` too.

Runner secrets are execution credentials, not template input values. Examples:

- Vault credentials
- cloud provider credentials
- GitHub App installation token

These are resolved on the control plane, sealed to the run's executor key, and opened only inside the executor for the Terraform subprocess environment. Known secret values are redacted from logs before streaming or persistence.

## Credentials

A credential is one environment entry for Terraform: a variable name and its encrypted value, owned by a stack or by one of its installed templates (`internal/domain/credential.go`).

```text
Credential
  tenant_id
  stack_id | stack_template_id
  name
  ciphertext
  sensitive
```

A run gets its stack's credentials with its installed template's on top: a template credential with the same name overrides the stack's.

A credential only ever supplies a credential. Credentials come last in a command's environment, where they win, so saving one under a reserved name is refused with a field error on its name (`app.reservedCredentialName`):

- `TF_LOG` and `TF_LOG_*`: Terraform's debug log writes values redaction can't catch, such as STS tokens and request signatures, into a log stack viewers can read.
- `TF_CLI_ARGS` and `TF_CLI_ARGS_<command>`: they add arguments to the commands openplan runs. `TF_CLI_ARGS_init` is the exception, as the way a stack passes its state backend's `-backend-config` ([workload identity](workload-identity.md)).
- What openplan sets itself: `PATH`, `HOME`, `TMPDIR`, `TF_IN_AUTOMATION`, the proxy and CA variables the executor forwards (`HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` in either case, `SSL_CERT_FILE`, `SSL_CERT_DIR`), `TF_WORKSPACE` (openplan selects the workspace, and tofu refuses to select one while it is set), and the AWS variables workload identity sets (`AWS_ROLE_ARN`, `AWS_ROLE_SESSION_NAME`, `AWS_WEB_IDENTITY_TOKEN_FILE`).

`TF_VAR_*` stays allowed: it is how a sensitive variable gets its value. A credential saved under a reserved name before the rule existed keeps working until it is deleted.

When those turn on AWS workload identity (`OPENPLAN_AWS_PROVIDER_AUTH=true`), the control plane also mints a token for each Terraform command in `SealRunCredentials` (`internal/activities/workload_identity.go`). The token is a JWT signed with openplan's signing key, which is kept in Postgres encrypted with the credential key and never leaves the api. Its `sub` names the stack, the installed template and the phase; it lives the command's Terraform timeout plus a minute. It crosses Temporal sealed with the rest of the run's credentials, and the runner writes it to a file in the sandbox's own `/tmp`, named by `AWS_WEB_IDENTITY_TOKEN_FILE`; the control plane sets `AWS_ROLE_ARN` to the phase's role. The token is redacted from the run's log and errors like any secret. The api publishes the issuer's discovery document and public keys at `/oidc/.well-known/`. See [workload identity](workload-identity.md).

GitHub source access is not modeled as a stack credential. GitHub source access uses the tenant's GitHub App installation.

## GitHub Integration

MVP supports GitHub only.

Tenants connect GitHub by installing a GitHub App. The platform stores installation metadata, not long-lived Git credentials.

```text
GitHubIntegration
  tenant_id
  installation_id
  account_login
  account_type
  status
```

As of the private-repository work (#239) no `GitHubIntegration` row exists yet. The API holds
the App's id and private key in configuration and resolves the installation covering a repository
on demand via `GET /repos/{owner}/{repo}/installation`, then mints a repository-scoped read-only
token for the clone. Nothing is persisted, so no schema or lifecycle has to stay in sync with
GitHub, and one App installed on several organizations works without additional configuration.

The table above becomes real with the installation-lifecycle work, where it serves as a cache and
an allowlist in front of that same resolver, governed by the `github_integration` OpenFGA type
(#144). Until it exists, any principal who can publish a template can cause a clone from any
repository the App was installed on.

Resolving that token is best effort, and deliberately so. The installation endpoint 404s both for
a private repository nobody granted access to and for a public one nobody ever needed to install
the App on, and those two are indistinguishable from the API; a 503 says nothing about the
repository at all. So a failed resolution never fails the fetch. The clone proceeds with no
credential, which is exactly right for a public repository and fails at git for a private one,
carrying the reason it was unauthenticated.

What that failure means then depends on the cause. A missing installation is permanent once git
reports the repository not found: the sync activity fails with a non-retryable `InvalidTemplate`
error, which the workflow records as an invalid registration for the user to act on. A transient
API failure is a plain error, so Temporal retries it under `syncRetryPolicy` rather than burning
the registration on an outage, and so is a clone that fails for a cause git's output does not name,
such as the network. Every other way a sync can fail is sorted the same way, by the error it
returns: the sync activity has no second channel for failures.

The installation token reaches git through `GIT_CONFIG_*` environment variables carrying an
`http.https://github.com/.extraheader` header, never through the clone URL or argv, so it is not
written into the run workspace's `.git/config` — the directory Terraform then executes from.

Not covered: repositories using git-LFS, and Terraform module sources of the form
`source = "git::https://github.com/org/private-module"`, which Terraform fetches itself without
the credential.

During template registration the API mints a short-lived GitHub App installation token and clones the repository itself. During a run the API mints the token and seals it to the run's executor key; the executor opens it and clones over HTTPS.

Selected refs are resolved to immutable commit SHAs during template sync and every run. A `TemplateRun` stores both the user-selected ref and the resolved commit SHA. For apply operations, the post-approval apply uses the same resolved commit SHA that produced the displayed plan unless the user starts a new run.

## Reliable Template Run Dispatch

Starting a template run uses a transactional outbox, the `work_queue` table (`internal/queue`), instead of an API-side Postgres/Temporal dual write. Approving a plan and syncing a template start their workflows the same way:

```text
API request
  -> Postgres transaction
       -> insert queued template_runs row
       -> insert work_queue row
  -> commit and return

API queue loop
  -> lease one pending row
  -> start the Temporal workflow
  -> mark the row processed, or schedule a retry
```

The queue row's key and the Temporal workflow ID are both deterministic:

```text
run:{tenant_id}/{run_id}              queue key
template-run/{tenant_id}/{run_id}     workflow ID (/apply appended for the apply)
```

Temporal is configured to use an existing running execution and reject a duplicate completed execution. Consequently, dispatch is at least once but workflow creation is idempotent: the queue loop can safely retry after a timeout, crash, or successful Temporal start followed by a failed Postgres completion update.

Dispatchers poll Postgres for eligible rows, claim with `FOR UPDATE SKIP LOCKED`, and store a short lease before calling Temporal. The claim transaction ends before the network call. A failed start clears the lease and defers the next attempt; an abandoned lease becomes claimable after it expires. This lets multiple API replicas drain the same table without a separate message broker or a long-running database transaction.

A failed start is retried forever with capped backoff; the [operations runbook](operations.md#work-waiting-in-the-queue) says how to see what is waiting. Replaying a run that was already submitted to Temporal is safe because it targets the same deterministic workflow ID.

## TemplatePlanWorkflow

`TemplatePlanWorkflow` is the main execution workflow.

A run's `status` is its lifecycle state; what it is doing while `running` is
its `step`, written as each step starts and kept when the run ends.

Plan run:

```text
queued → running → completed
```

Apply or destroy run:

```text
queued → running → waiting_approval → approved → running → completed
```

An auto-approved apply goes `queued → running → completed`. Any non-terminal
run can end `failed`, and a plan waiting for approval, or approved but not yet
claimed by its apply, can be discarded, which ends it `canceled`.

Steps, in order: `waiting_for_executor`, `preparing_workspace`,
`fetching_source`, `restoring_plan` (approved apply only), `initializing`,
`selecting_workspace`, then `planning` and `saving_plan` in the plan phase or
`applying` in the apply phase. An auto-approved apply has only the apply
phase, and plans in it: `planning`, then `applying` that plan.

What a run does to its stack template is recorded as an event, not a status:
`applied` makes the run the template's live state, and a destroy records
`destroying` before it destroys and `destroyed` once it has.

If a destroy run fails after recording `destroying`, its associated
`StackTemplate` lifecycle transitions from `destroying` to `failed`. This does
not roll back infrastructure changes, and what the destroy didn't reach is
still up, so a failed template can run one thing: another destroy, which plans
what is left and, once approved, removes it (#576). It moves the template
through `destroying` to `destroyed` as a first destroy does, or back to
`failed`; one that fails before it begins destroying leaves it `failed`. Plan
and apply stay refused until it is destroyed.

A run in flight cannot be stopped. A plan waiting for approval can be
discarded, which in one transaction ends the run `canceled`, drops the saved
plan's key and records an audit event naming who discarded it; nothing is
running at that point, so there is nothing to unwind.

Only one unfinished run can target a `StackTemplate` at a time: the unique index `template_runs_in_flight_idx` refuses a second.

## Approval

An apply or destroy run applies exactly the plan someone approved.

- The plan workflow runs `tofu plan -out=tfplan`. A plan with changes is saved:
  the plan file and the dependency lock file are packed and encrypted
  (`internal/planbundle`) under a key of the run's own, stored encrypted in
  Postgres, and uploaded to the artifact store. The run moves to
  `waiting_approval` as its template's pending plan, and the workflow ends.
- The UI shows the plan's log and the resources it changes.
- Approving takes `can_approve` on the stack. The API refuses it with `409`
  unless the run is waiting for approval, is its template's pending plan, and
  that plan still matches the template's desired configuration and revision.
  The approval, its audit event and the queued start of
  `TemplateApplyWorkflow` commit in one transaction.
- The apply workflow claims the run, fetches the same resolved commit, restores
  the saved plan and its lock file, runs init, and runs
  `tofu apply ... tfplan` (`internal/runner/terraform.go`). Nothing is planned
  again: what was approved is what runs, and tofu refuses the saved plan if the
  state has moved since it was written. The run's end drops its plan key, so
  the uploaded plan can't be opened again.

An auto-approved apply has no approval step: its apply workflow plans, records
the plan's changes, and applies that plan in one session. A destroy is never
auto-approved. [security-architecture.md](security-architecture.md#approval)
has the rules an approval follows.

A plan's resource changes are what a reviewer reads before approving (#420). The plan's sandbox reads `tofu show -json` with `internal/planchanges` (on HashiCorp's `terraform-json`, which reads OpenTofu's plans too), replaces every value the plan marks sensitive with `(sensitive)` and every value the run's log masks with `******` wherever it appears (#920), puts `(sensitive, changed)` where that would make a value the plan changes read as unchanged, sorts the changes removals first, and cuts them to `domain.MaxPlanResourceChanges` and `MaxPlanChangesBytes`. Only that list leaves the sandbox, in its result frame; the JSON, with its variable values and prior state, never does. RunTerraform's worker writes it beside the command's log, `UploadLog`'s storage sandbox puts it in the artifact store with the log, and `FinishPlan` checks it again (it came from the sandbox that ran the template's code) and stores it in `template_run_resource_changes` in the transaction that records the plan's counts. Nothing passes through Temporal's history, and the workflow's commands are unchanged. A list that can't be read, such as a plan format major version other than 1, is recorded as unavailable and never fails the plan: the plan log still has every change. `GET .../template-runs/{run_id}/changes` serves the list; the run's `plan_changes` says whether it is complete, truncated or unavailable.

## Logs

Each Terraform command's output is one log. While the command runs, the run
page follows it live through Valkey; once the command ends, the copy stored in
the artifact store (S3) is the log, and Valkey's copy expires. The two never
mix: a viewer reads a log from one source or the other, chosen when it opens
the log.

```text
EXECUTOR                                  STORES       API (any replica)                     BROWSER
tofu (sandbox) -> redaction -> 64 MiB cap
  -> spool file
     flusher, ~1 s -------- XADD -------> Valkey ----- XREAD --> tailer, one per live log
                                                                   -> GET .../logs/{name}/events -> live
UploadLog, after tofu exits -- PUT -----> S3 --------- GET ----> GET .../logs/{name} ----------> complete
  result via Temporal -------------------------------------------> run workflow
                                          Postgres <-- 1. row: complete | lost --+
                                          Valkey   <-- 2. end entry, expire -----+
```

**Writing.** `RunTerraform` writes tofu's output to a spool file on the
executor, outside the workspace, already redacted (exact credential values
replaced) and capped at 64 MiB. A flusher in the executor process tails that
file about once a second and appends what is new to the log's Valkey stream,
in pieces of at most 1 MiB, each carrying its first byte's offset so the api
can drop bytes a viewer already holds. A piece never ends inside a multi-byte
UTF-8 sequence, so each decodes as text on its own. It tails the file rather than sitting in
tofu's path, so a slow or unreachable Valkey costs the live view, never the
command: the spool absorbs the delay and the next flush carries more. When
tofu exits, `UploadLog` PUTs the whole spool to S3, tried up to five times.
Nothing stored is ever rebuilt from Valkey.

**Valkey** holds one stream per live log, keyed `runlog:{<run_id>}:<name>`.
The braces are a cluster hash tag, so every stream of a run lands on one
shard. It keeps them in memory only, with no persistence, because nothing
depends on them surviving a restart: the stored log comes from the spool. It
runs with `maxmemory-policy noeviction`, because an evicted stream would look
like a log that never ends; a full Valkey refuses new output instead. Size
`maxmemory` at the live cap (below) times the most commands that run at once,
plus headroom. A stream gets a 24 hour expiry, as the safety net for a log
nobody ends, from the first flush that appends to it while it has none, so a
stream Valkey lost to a restart gets it back and a live one is never extended.
It is shortened to 60 seconds once the log ends, long enough for a viewer that
is reconnecting to see the end.

Valkey is required. The api and the executor read `VALKEY_URL` (`redis://`, or
`rediss://` for TLS) and refuse to start without a reachable server. There is
no in-memory fallback, because the two are separate processes and memory in
one is invisible to the other.

**The executor's one new route outside Temporal** (it already reaches the
artifact store and GitHub) is to Valkey, for live output only. Its Valkey user
can sign in, `PING`, append to `runlog:*` streams and set their expiry, and
nothing else; it cannot read a stream. Status, results and every row still
travel through Temporal. tofu's sandbox gets an environment built from
scratch, so it never sees `VALKEY_URL`; it can reach Valkey's port (see
Runner Security), which is why Valkey must require authentication. One
Valkey user serves every tenant's runs on an executor, as its S3 credential
does, so a compromised executor can corrupt what viewers see of any live log.
The same append right lets it forge an end entry, which ends live views early
but changes nothing stored: the row, its state and its object key are written
on the control plane only.

**The row.** Postgres holds each log's metadata in `template_run_logs`, never
its body. A row moves `live -> complete | lost`, and only the run workflow
moves it, except when an operator ends a run (below):

- It writes `live` before `RunTerraform`, so the run page can open the log
  while the command runs. The page learns of the new command by refetching the
  log list whenever the run's status or step moves, as it does when each
  command starts.
- After `UploadLog`, `RecordTemplateRunLog` sets `complete` (with the object
  key, size and content type) or `lost`, then appends the end entry to the
  stream and shortens its expiry. The row comes first, so once a viewer can
  see the log ended, its end entry is on the way.

A lost log does not fail the run: the command's own result stands, and only
its output is missing. The row says why:

- `upload_failed`: `UploadLog` failed every attempt, or found no spool, which
  no retry would find either.
- `executor_gone`: the executor that ran the command died, and its spool with
  it.
- `run_terminated`: the workflow was stopped before it could record the log.
  Either the row is still `live` but its run is `canceled`, or an operator
  ended the run (End run) because its workflow was gone.
- `record_failed`: the row is still `live` but its run is `completed` or
  `failed`: the commands ran to the end, so the workflow reached the log's
  final record and every attempt at it failed.

The api derives these two from the run's status when it reads a `live` row,
which needs no reconciler. The one exception is a run ended by hand: it reads
`failed`, which would derive `record_failed`, so ending it marks its `live`
rows `lost` with `run_terminated` in the same transaction. The stream, if any,
expires on its own. A run whose workflow is terminated outside openplan (by
hand in Temporal, or by a workflow timeout) keeps its status, and its live
rows read `live`, until an operator ends it.

**Reading.** The viewer picks its source once, when it opens a log, from the
row's state:

- `live`: `GET /v1/tenants/{tenant_id}/template-runs/{run_id}/logs/{name}/events`,
  a Server-Sent Events stream. It sends the log from the stream's start as
  `log` events, then each piece as it arrives, then one `log_end` with the
  row's final state, and closes. Every 20 seconds it checks that the
  viewer's session is still live and re-reads the row as they would, so a
  viewer who logged out or lost access stops receiving the log, and a row
  that ended without its end entry landing still ends the stream; then it
  writes a comment, so proxies keep a quiet stream open.
- `complete`: `GET .../logs/{name}` returns the body from S3, once; it never
  changes.
- `lost`: nothing to show; the row gives the reason.

The page never asks for the body of a log that is not complete. The body
endpoint answers `log-live` (409) for a live log and `log-lost` (404) for a
lost one, for anyone scripting the API.

Nothing switches mid-stream. A live viewer keeps the output it has already
shown rather than swapping to the stored copy, which would mean resuming S3 at
a byte offset. A reconnect is a fresh choice: the browser resumes from its
last event id, and the api sends none of the bytes the browser already
holds, so the page appends every event as it comes. If the row has ended by
then, the endpoint sends `log_end` at once and the page offers the stored
log.

Each api replica runs one tailer per live log that has a viewer on it, which
blocks on `XREAD` and fans entries out to that replica's viewers, so a log
watched by many browsers costs one Valkey read per replica, and viewers add no
load to the executor or S3. Each viewer's check every 20 seconds is a few
Postgres reads and an OpenFGA check, the same as reading the log's row once.
A replica follows at most 256 live logs
at once. A viewer it cannot follow, because it is full or Valkey failed, still
gets a stream: one that asks the browser to reconnect in three seconds.

**The live cap.** A stream carries at most 8 MiB of a log, because Valkey
holds every live log in memory at once. Past it the flusher appends one
truncated entry and stops publishing; the viewer gets `log_truncated`, and the
page says live output stops there and, once the command ends, offers "Load the
full log" from S3. The spool keeps going to its own 64 MiB cap, so the stored
log is the whole one.

Object storage keys should be tenant and run scoped:

```text
tenants/{tenant_id}/runs/{run_id}/logs/{phase}.log
```

Each log is named for its run phase and its number among that phase's
logs, counting from 1:

```text
plan-1.log    tofu init
plan-2.log    tofu workspace select
plan-3.log    tofu plan
apply-1.log   tofu init
apply-2.log   tofu workspace select
apply-3.log   tofu apply
```

The name says nothing about the command. What wrote the log, its run phase,
number and command, is recorded beside it, and the run page shows the
command under its phase. The workflow numbers its own commands as it runs
them, so a plan and the apply that follows it a day later never have to agree
on a count, a retry or replay keeps the same name, and a command run twice in
a phase gets a log each time. The control plane derives the object key from
the run and the name, so an executor never chooses which object a run's log
points at. Postgres derives the name from the run phase and number rather
than storing it beside them, and the API checks only its shape (one
lowercase path segment).

## Activity Logs

Activity logs capture user and system actions.

Examples:

- template registered
- template validation failed
- stack created
- template added to stack
- run queued
- lock acquired
- plan completed
- approval submitted
- apply completed
- destroy completed
- lock released

Activity records include actor metadata:

```text
actor_user_id
actor_display_name
actor_email
tenant_id
timestamp
resource_type
resource_id
action
metadata
```

Auth is mocked in MVP, but actor fields are real so the system can adopt proper auth later.

## Persistence

Postgres stores product metadata and queryable state:

- tenants
- mock users
- GitHub integrations
- templates
- template versions or sync attempts
- inferred template variables
- stacks
- stack tags
- stack templates
- workspace names
- credential set references
- template runs
- stack runs
- approvals
- activity events
- log metadata
- durable workflow-outbox entries and their dispatch state

Run records should capture the selected template ref, resolved commit SHA, operation type, trigger source, trigger actor, workspace name, backend identity metadata, lifecycle status, started/completed timestamps, and error summary.

One table is kept by the database, not by Go code: `stack_activity`, when each
stack was last active and whether it ran, changed or was only created. It is
for the order of the list of stacks. Three triggers write it (migration 0066):
on a new stack, on a run that is created or gets another status, and on an
installed template that is added or given other variables or another revision.
So a new place that writes a run's status is covered without anyone remembering
to. The same activity within a second is written once, which keeps a stack with
hundreds of runs from locking one row. A later migration that changes a status,
variables or a revision marks those stacks as active too, unless it disables
the triggers.

Object storage stores:

- redacted run logs
- future artifacts

Secret store stores:

- cloud provider execution credentials
- Vault execution credentials
- other runtime credential material

Temporal stores:

- workflow execution history
- timers
- signals
- task queue state
- retry/cancellation state

Postgres remains the product source of truth for the UI.

## Scaling

Executors scale horizontally as Kubernetes deployments.

A run's phase holds one session on one executor, and each executor caps the
sessions it holds at once with `MaxConcurrentSessionExecutionSize`, set from
`EXECUTOR_MAX_SESSIONS` (default 20; the Helm chart's `executor.maxSessions`,
default 1). Total execution capacity is:

```text
executor replicas * EXECUTOR_MAX_SESSIONS
```

A plan or apply phase that finds every session taken shows "waiting for
executor" and waits up to the 10-minute session creation timeout for a free
one; past that, the run fails. A run waiting for approval holds no session.
Separate workflow runs may be assigned to different replicas while all replicas
continue polling the shared `execution` task queue. No shared filesystem is
required for the session's executor-private `EXECUTOR_RUN_ROOT` live workspace while
the session owner remains available. If the session-owning executor crashes,
Temporal fails the session and the run; this design does not automatically
re-establish a session or reconstruct its local workspace on another replica.

HPA can be added using metrics such as:

- Temporal task queue backlog
- schedule-to-start latency
- active Terraform activity count
- CPU and memory as secondary signals

`EXECUTOR_RUN_ROOT` is an executor-private local root for each run's temporary
workspace and local phase-log spool. It is not a shared-volume configuration:
another replica cannot use the path to recover an interrupted session. Durable
recovery would require rehydrating the workspace from durable inputs before a
new session can continue.

## Deferred Design Topics

### Data Sharing Within A Stack

Automatic output-to-input wiring is deferred.

Future design should answer:

- how outputs from one `StackTemplate` are persisted
- how secret outputs are classified
- how secret outputs are stored
- how downstream templates reference upstream outputs
- whether dependencies are explicit or inferred from references

### Stronger Runner Isolation

MVP uses local subprocess execution inside executor pods for speed. 1.0 adds a gVisor sandbox per session (#245).

Future options:

- Kubernetes Job per `TemplateRun`
- remote execution workers
- per-tenant runner pools

### Authorization

Authorization is OpenFGA, embedded in the API process. There is no OpenFGA
service to run and nothing to provision: the API applies OpenFGA's migrations to
the application database, then adopts or creates its store and model from
`internal/authorization/authorization-model.fga` at startup. The executor does no
authorization work and embeds nothing.

`internal/authorization` is the whole boundary. It exposes `Can`, `CanAll`,
`ListGrants`, `Grant` and `Revoke` directly, with no provider-neutral port in
front of it, because no other provider is planned. A check returns
`(bool, error)`: denial is `false, nil`, and any error means the answer could not
be determined. Only a denial becomes `ErrForbidden`; a failure surfaces as a
500, never as a 403.

Tuple writes are transactional with domain writes. OpenFGA's datastore opens and
commits its own transaction, so `internal/authorization/write.go` replaces its
`Write` with a transcription that runs on the caller's `pgx.Tx`. Creating a
stack writes the stack row, its audit event, and its owner, parent and template
catalog tuples in one commit, and role changes do the same, so there is no queue between a domain
change and the grant it implies.

That transcription mirrors upstream deliberately and will drift silently if
upstream changes its schema. `differential_test.go` compares its rows with
upstream's, column for column; it needs a real database, so run
`make differential-test` after every OpenFGA upgrade.

Still deferred: approval policies, and separate permissions for plan, apply,
destroy, and template registration.

### Managed Backends

MVP requires templates to bring their own Terraform backend.

Future versions may support managed backend profiles for S3, GCS, AzureRM, or Terraform Cloud.

### Log Retention And Access Rules

The MVP persists redacted logs and log metadata, but detailed retention and access policy design is deferred.

Future design should answer:

- how long run logs are retained
- how object storage log encryption is configured
- how tenant isolation is enforced for log reads
- how max log size and truncation are handled
- how redaction failures are handled
- whether discovered-after-the-fact secrets require log rewriting or deletion

### Variable Input Limits

The MVP infers Terraform variables and supports UI-entered values, with sensitive ones set as `TF_VAR_` secrets, but advanced variable editing rules are deferred.

Future design should answer:

- how complex types such as `object`, `map`, `list`, `set`, and `tuple` are edited
- whether unsupported complex values require raw JSON input
- how nullable values are represented
- how Terraform validation metadata is surfaced

### Observability

The MVP identifies useful scaling metrics, but a full observability contract is deferred.

Future design should answer:

- which structured log fields are required across API, executor, and workflow code
- which run and phase duration metrics are emitted
- how cancellation, failure, and approval wait time are measured
- whether traces connect API requests, Temporal workflows, activities, and log streams

### StackTemplate Lifecycle States

The lifecycle's states, and the runs each allows, are in
[StackTemplate State](#stacktemplate-state). Future design should answer:

- whether destroyed templates retain workspace names and history
- how deletion differs from infrastructure destroy

### Drift And Refresh Behavior

The MVP supports user-triggered plan, apply, and destroy. Dedicated drift detection and refresh behavior are deferred (#150, #139, #140). What the state model can't say about drift is under "Known limits" in [StackTemplate State](#stacktemplate-state).

Future design should answer:

- whether normal plan runs are enough for MVP drift visibility
- whether latest plan status should be stored on `StackTemplate`
- whether scheduled drift checks are needed
- how drift findings appear in activity history and the UI

### Monorepo Template Layouts

A repository holding several templates under `templates/` alongside shared
modules under `modules/`, where templates source those modules with relative
paths such as `../modules/vpc`, already executes correctly. The runner performs
a full shallow clone and runs Terraform from the configured root path, so paths
referenced outside that root remain present on disk.

Which of its commits are an update to a template, shared modules included, is under
[Template Registration Workflow](#template-registration-workflow).

Future design should answer whether the cost of a full clone for each run justifies a sparse
checkout, now that sync knows which folders a template is made of.

## MVP Summary

The recommended MVP is the minimal local platform architecture:

```text
Temporal OSS + Go SDK
Postgres
S3-compatible object storage
Vault/secret store
GitHub App integration
Go API server
Go Temporal workers
LocalTerraformRunner
```

It prioritizes fast feedback and a clean product model while leaving room for stronger runner isolation and richer governance later.
