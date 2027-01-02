# Operations runbook

What an operator does when something goes wrong. Each section says how to
recognise the case, what is and isn't at risk, and the steps that recover
from it. Setting openplan up for a team is in [deployment.md](deployment.md).

## Is openplan healthy?

The api answers two probes, and neither needs a session:

- `GET /healthz` is liveness. It answers `200` while the process is up and
  checks nothing else, so a database outage never restarts the api.
- `GET /readyz` is readiness. It checks Postgres, Temporal and Valkey at
  once, gives each 2 seconds, and says which ones answered:

  ```json
  {"status": "degraded", "dependencies": {"postgres": "up", "temporal": "down", "valkey": "up"}}
  ```

  | `status` | HTTP | What it means |
  | --- | --- | --- |
  | `ok` | `200` | Everything answers. |
  | `degraded` | `200` | Postgres answers, so every page loads, but Temporal or Valkey doesn't. Without Temporal no run or template sync starts or moves on; without Valkey a running command's output stops streaming. The api stays in service. |
  | `unavailable` | `503` | Postgres doesn't answer, so the api can't serve any request, and a load balancer takes it out of service until it does. |

  The body never says why a check failed. The api's log does, on a line
  whose message is `readiness: dependency is down` (see [Logs](#logs)).

The web server doesn't proxy `/readyz`, so it can't be reached through
openplan's public address; ask the api itself.

- **Kubernetes.** The chart's readiness probe is `/readyz` and its
  liveness probe `/healthz`, so `kubectl -n openplan get pods` shows the
  api `0/1` ready while Postgres is unreachable, and
  `kubectl -n openplan describe pod` shows the failing probe. For the body,
  `kubectl -n openplan port-forward deployment/openplan-api 8081` (the
  deployment has another name when the release is called something else: see
  [Make someone an admin](#make-someone-an-admin)), then
  `curl -s localhost:8081/readyz`.
- **Compose.** The release compose file's api health check is `/readyz`, so
  `docker compose ps` shows the api `unhealthy` while Postgres is
  unreachable. For the body,
  `docker compose exec api wget -qO- http://127.0.0.1:8081/readyz`. The
  image's `wget` prints no body for a `503`, only
  `server returned error: HTTP/1.1 503`, which means Postgres is down.

## Which version is running?

- **In the app,** beside openplan's name at the top of every page. It is the
  version when the page loaded, so reload to see an upgrade.
- **From a script,** `GET /v1/version`, which answers `{"version": "v0.6.0"}`.
- **In the logs,** `version` on the first line each process writes:
  `openplan API starting` and `openplan executor starting`. It is there even
  when the start then fails.

| It says | What is running |
| --- | --- |
| `v0.6.0` | That release. |
| `6aea832e...` | A build of that commit, from `develop`, `main` or a pull request. The app shows its first 7 characters, as GitHub does; the API and the logs say all 40. |
| `dev` | A build made anywhere else: `docker compose up --build`, `go run`. Nothing records which commit it was. An image you publish yourself says what you pass as `--build-arg OPENPLAN_VERSION=...`. |

The version is part of the image, so no setting changes it, and neither does
the tag the image runs under.

**The app and the API give the api's own version.** The api, the executor and
the web server are three images of one version, and differ only in the middle
of an upgrade, or when one of them can't start: Kubernetes then keeps the old
one running, and the app still shows the new version. So after an upgrade, see
that every pod is ready too. The executor's log has its own version, and the
image tag is the only record of the web server's: anyone can fetch its files without signing
in, so they don't say. For the same reason the api gives its version only to
someone signed in.

**To wait for a version to be live,** ask openplan's address (`$host`) with a
signed-in session's cookie, here in curl's cookie jar `$jar`. The api is down
for a moment while it is replaced, which the loop sits through. Give it a
limit in a pipeline: a version that never arrives, or a session that ends,
keeps it waiting.

```bash
want=v0.6.0   # or the full commit
until [ "$(curl -sf -b "$jar" "$host/v1/version" | jq -r .version)" = "$want" ]; do sleep 10; done
```

## Logs

The api and the executor write their log lines to stderr: `docker compose
logs api`, or `kubectl -n openplan logs deployment/openplan-api` (for a
release called something else, see
[Make someone an admin](#make-someone-an-admin)). With `OPENPLAN_ENVIRONMENT=production` each
line is one JSON object, for a log pipeline to parse; otherwise it is
`key=value` text, for a person at a terminal. Debug lines (each request the
api serves, credential requests, the Temporal SDK's detail) are left out
unless `OPENPLAN_DEBUG=true`.

```json
{"time":"2026-12-18T10:04:05.1Z","level":"WARN","msg":"api: live log stream: follow","log":"plan-1","error":"dial tcp 10.0.0.7:6379: connection refused","request_id":"6f1c0b9e2d4a4c1f8e3b7a5d9c2e1f04","tenant_id":"default","run_id":"run_0f5d6c1e9a7b4c3d8e2f1a4b5c6d7e8f"}
```

Every line has `time`, `level` (`DEBUG`, `INFO`, `WARN` or `ERROR`) and
`msg`, which names what happened and never changes with the values, so it
is what to search for. `error` holds the error, when there is one. Three lines
do carry a person's id in `msg`, since a person has to act on them:
`Made <id> an admin: ...`, `OPENPLAN_FIRST_ADMIN_IDS names <id>, ...` and
`<id> was root. ...`, which is the only record of who lost that role. A line
also carries the fields of the place that logged it:

| Field | On | What it is |
| --- | --- | --- |
| `request_id` | every line a request to the api logs | the request's id: its response's `X-Request-Id`, and an error body's `request_id`, so the id a person quotes finds every line about their request. The api always mints it |
| `inbound_request_id` | every line a request to the api logs, when the request arrived with a plain `X-Request-Id` (letters, digits, `.`, `_` and `-`, at most 128 characters) | the id a proxy in front of the api gave the request, to join its logs to the api's. A caller can set it to anything plain, so it identifies nothing on its own |
| `tenant_id`, `stack_id`, `stack_template_id`, `template_id`, `run_id` | every line a request to a tenant route logs, each where the route's path names it; `tenant_id` on a queue item's lines too | the tenant and what the request acted on |
| `queue_kind`, `queue_item_id`, `queue_key` | every line about a queue item, the workflow start it carries included | the item; its key names the run (`run:<tenant id>/<run id>`) or the template sync (`sync:<tenant id>/<sync id>`) it starts |
| `Namespace`, `TaskQueue`, `WorkflowType`, `WorkflowID`, `RunID`, `ActivityType`, `ActivityID`, `Attempt`, `Error` | the Temporal SDK's lines, in either binary, and what workflows log | Temporal's own fields, in its own casing. A run's `WorkflowID` is `template-run/<tenant id>/<run id>` (`/apply` added for its apply), so it names the openplan run; `RunID` is the Temporal workflow execution's, not the openplan run's |

No log line holds a credential's value, a token, a key or a password.

## Metrics

The api serves Prometheus metrics when `OPENPLAN_METRICS_ADDRESS` names an
address to listen on (`:9464`, say): `GET /metrics` there, in Prometheus'
text format, needs no session. Empty, the default, serves none. It is a
listener of its own, never a route on the public port, so whatever is in
front of the api doesn't proxy it: give the address to your Prometheus on the
api's own network and publish it nowhere. Both compose files set `:9464` and
publish no port for it; the dev stack's Prometheus
(`docker compose --profile metrics up -d`) scrapes it as the `api` job. The
Helm chart leaves it off: `api.metrics.enabled: true` sets it to
`api.metrics.port` (9464), a `metrics` port of the api pod and its Service
for the cluster's Prometheus, and never of the Ingress. The release file
ships no Prometheus: put yours on the stack's network (`openplan_default`,
as an external network in its own compose file, or
`docker network connect openplan_default <container>`) and scrape
`api:9464`. To look by hand,
`docker compose exec api wget -qO- http://127.0.0.1:9464/metrics`.

What is there, with no tenant, user or stack in any label:

| Family | What it is |
| --- | --- |
| `pgxpool_*`, labelled `pool="api"` | The api's Postgres pool, which everything it does goes over, permission checks included. `pgxpool_max_conns` is the 10 of [Postgres connections](#postgres-connections); `pgxpool_acquired_conns` how many are in use now; `pgxpool_empty_acquire` how many times a request found none free and waited, and `pgxpool_empty_acquire_wait_time_ns` how long, in all. A pool that is often empty is the one to make bigger, or to ask fewer things of. |
| `openfga_*` | The embedded OpenFGA, which answers every permission check on that pool. `openfga_request_duration_ms` is each check (`grpc_method`) by how many datastore queries it took, in buckets; `openfga_datastore_query_count` a check's queries; `openfga_iter_query_duration_ms` each query a check makes, on its own; `openfga_check_result_count` checks by answer; `openfga_write_duration_ms` each change to who holds a role. A family appears with the first request of its kind. |
| `go_*`, `process_*` | The api process: goroutines, memory, open file descriptors, CPU. |

## A run stuck in progress

A run that says `queued` or `running` and never moves. Its page shows the
same step for far longer than any Terraform command should take, nothing
new reaches its logs, and the template refuses every other run with
"Run #N is still running" (or "Run #N is queued").

A run is carried by a Temporal workflow, and only that workflow moves the
run on. So a stuck run is one of two things, and the Temporal UI tells
them apart. With the Compose stack it is at http://localhost:8080 under
`docker compose --profile debug up -d`; look up the workflow by id:

- `template-run/<tenant id>/<run id>` carries the run's plan, and
- `template-run/<tenant id>/<run id>/apply` carries its apply.

The run's page is addressed by its number; its id comes from the API:
`GET /v1/tenants/{tenant_id}/stack-templates/{stack_template_id}/runs/{run_number}`
returns it as `id`.

### The workflow is still running

Temporal shows the workflow as Running. The run is not lost; something it
is waiting for is not happening.

- **No control worker is polling.** The api runs the control worker. If
  the api was down or restarting, the workflow resumes on its own when it
  is back, and the run catches up. Nothing to do but start the api; see
  "When the control worker is down" in [apply-run-sequence.md](apply-run-sequence.md).
- **No executor is available.** The run sits at `waiting for an executor`.
  A plan or an apply waits ten minutes for an executor before it fails on
  its own; if the executor is down, start it.
- **The Terraform command itself hangs**, waiting on a provider or a lock.
  Each command has a timeout (`OPENPLAN_TERRAFORM_TIMEOUT`, 45 minutes by
  default) after which the run fails on its own. If you cannot wait,
  terminate the workflow in the Temporal UI (Terminate, with a reason).
  That stops the workflow without letting it record anything, so the run
  stays in progress: it is now the second case below, and you end it there.

Do not end a run whose workflow is running: openplan refuses it anyway
(`409 run-workflow-running`), because the workflow would write over your
end.

### The workflow is gone

Temporal has no workflow under the run's id, or shows it as Completed,
Failed, Terminated or Timed out while openplan still says the run is
running. This happens after:

- a restore of Temporal's database from before the run started, or a crash
  that lost it: the workflow is gone;
- a restore of openplan's Postgres from before the run finished, while
  Temporal kept running: the workflow finished, but this database never
  heard;
- a workflow you terminated in the Temporal UI (above).

Nothing will ever move this run, so end it:

1. Open the run's page. Someone with operator access on the stack (or a
   platform admin) sees **End run** in the run's header. Press it,
   read the question, and confirm. From a script, it is
   `POST /v1/tenants/{tenant_id}/template-runs/{run_id}/end` with an
   optional `{"reason": "..."}` body; see [the API reference](openapi.yaml).
2. The run ends `failed`. Its summary says an operator ended it and what
   Temporal held of its workflow: "was not found in Temporal", or "had
   already ended in Temporal (completed)" and so on. A log its command was
   still writing ends lost ("the run was stopped"). Its saved plan, if it
   had one, can no longer be applied, and the template accepts a new run.
3. **Plan again before trusting the stack.** Ending a run undoes nothing
   it did. If its apply had started, some of the resources may have been
   created or changed before the workflow was lost, and Terraform's state
   may or may not know. The next plan shows what is real; read it before
   applying anything.

If End run answers `503 workflows-unavailable`, openplan could not ask
Temporal and changed nothing. Check that the api can reach Temporal
(`TEMPORAL_ADDRESS`) and try again.

## One run filled the disk for the others

The runs on an executor share its run root (8 GiB in Compose and the chart), so
a template that fills it, by accident or on purpose, fails every run beside it
with "no space left on device". On Kubernetes the kubelet may evict the
executor instead.

To contain that, set `EXECUTOR_WORKSPACE_MIB` on the executor (the chart's
`executor.workspaceMiB`). Each run's workspace, where its template, modules and
providers are installed, then has that much space and no more. It is off by
default because the space is memory:

- **Memory.** The executor refuses to start unless `EXECUTOR_MAX_SESSIONS`
  workspaces fit in its memory: its container's limit, or the machine's without
  one, as in Compose. With 2048 MiB workspaces, Compose's default of 20
  sessions needs 40 GiB, so lower `EXECUTOR_MAX_SESSIONS` with it. The
  executor's message names both settings.
- **Size.** Installed, the AWS provider takes 777 MiB, azurerm 219 MiB and
  google 135 MiB. What a run writes also counts against its sandbox's memory
  (`EXECUTOR_SANDBOX_MEMORY_MIB`) while the command that wrote it runs.

A run that outgrows its workspace fails with "the run's workspace ran out of
space (limit 2048 MiB)", and the runs beside it carry on. A plan that failed
this way changed nothing: raise the limit and plan again. An apply can have
stopped halfway, with the state still locked: raise the limit, then plan again
and read what the plan says is real before applying anything, as after a run
you ended (above).

## Templates sync themselves

Every 5 minutes the api asks GitHub where the branch each template follows
points, and syncs a template whose branch moved, as if someone had pressed
Sync. It is one small request per repository; nothing is cloned unless a
branch moved, and no stack moves to the new revision on its own. Templates on
a tag are not polled, and Sync still checks a template at once.

A commit makes a revision of a template only when it changes a file in the
template's folder, or in that of a module it uses by a relative path, such as
`../modules/vpc`. A module taken by a git address doesn't count, even from the
same repository. After any other commit the template's page says it is up to
date, and no stack is told of an update. To get a revision of such a commit all
the same, change any file in the template's folder.

Revisions synced by v0.5.0 or earlier don't say what the template was. So the
first commit after the upgrade makes one more revision of each template,
whatever it changed, and a stack on an older one says update available until
someone moves it.

When openplan can't tell what a template reads, every change in the repository
counts as a change to it. The api then logs `can't tell which files the
template reads, so the whole repository counts`, with the template's id and the
reason, such as `modules/vpc/main.tf:12: a path with ".."`. Look for it when a
template shows updates that changed nothing in it.

The load on GitHub is spread out. Each poll starts at a random moment in the
first fifth of its interval (up to a minute late at the default), repositories
are asked one at a time, and when several templates moved, their syncs start 2
seconds apart: 30 templates of one repository take about a minute to start.

The polling is a Temporal Schedule named `template-poll`, which the api
creates or updates at startup. Pause it, or trigger a poll now, from the
Temporal UI's Schedules page. A repository the api can't reach (the GitHub App
not installed on a private repository, a deleted repository, GitHub down) is
logged as `template poll could not ask a repository where its branches point`
and tried again next time; the other repositories are polled as usual. A
template whose branch is gone is skipped without a log line, as a template on
a tag is.

`OPENPLAN_TEMPLATE_POLL_INTERVAL` sets the interval (at least `1m`); `0` turns
polling off and deletes the schedule at the api's next start.

A template's files are read by a process that the api starts for each sync,
`openplan-api read-template`, one at a time. It takes some 40 MiB for a usual
template and up to 330 MiB, beside what the api itself takes: leave room for it
if you lower the api's memory. A template that needs more, or takes over 10
seconds, is invalid, as is one with more than 10 MiB of Terraform files. Its
page says so, and for the first two the api logs `a template stopped the process
reading it`, with the template's id and how it ended. Out of memory, that can
read `SIGSEGV`. A single file of over 2 MiB can be too much: split it, and sync
again.

## Work waiting in the queue

Starting a run, approving a plan and syncing a template each write a row to
the `work_queue` table, in the same transaction as the run or sync itself.
The api's queue loop then starts the Temporal workflow that carries it
(`internal/queue`). A row's `kind` is `start_template_plan`,
`start_template_apply` or `start_template_sync`, and its `resource_key` names
what it starts: `run:<tenant id>/<run id>` or `sync:<tenant id>/<sync id>`.

A start that fails is tried again, after a wait that doubles from a second
up to five minutes, and never given up: the row stays pending, with its
`attempts` and its `last_error`. Until the start goes through, its run
stays `queued` (`approved`, for an approved plan's apply), and its sync
`syncing`, then `stalled` after 30 minutes. Starting is idempotent on the
workflow id, so a start that is repeated finds the workflow it started.
Delivered rows are deleted a day after delivery.

To see what is waiting:

- **Anyone** sees the work they queued, with each item's state, attempts
  and last error, at `GET /v1/tenants/default/queue`
  ([API reference](openapi.yaml)).
- **An operator** sees all of it in Postgres. Under the release compose,
  `docker compose exec postgres psql -U openplan -d openplan`; on
  Kubernetes, the database in `postgres.urlSecret`:

  ```sql
  select id, kind, resource_key, attempts, last_error, created_at, available_at
  from work_queue
  where processed_at is null
  order by created_at;
  ```

openplan doesn't log a failed start; `last_error` is the record of it. It
usually says the api can't reach Temporal: check `temporal` in `/readyz`
([Is openplan healthy?](#is-openplan-healthy)). Once Temporal answers, the
next try starts the workflow, within five minutes.

Before you end a `queued` run as one whose workflow is gone (above), look
for its row here: a run whose start is still pending has no workflow yet,
and gets one when the start goes through. Don't delete a pending row to
clear it: nothing else would start its run or sync.

## What a delete can leave running

openplan deletes a stack once each template that was applied in it is
destroyed, and it takes the destroy's word for that. A destroy that finds
nothing to remove counts. That is right when there is nothing there, and wrong
when the template has lost its state: one with no remote backend does after
every run (#573), and one whose backend settings changed since the apply reads
another state. What it created stays up, and deleting the stack then erases
openplan's copy of the credentials that could clean it up.

Before you delete a stack that was really applied, open each destroy's log. One
that says `No changes` after an apply that added something removed nothing. The
log of the last apply lists what to look for in the cloud account; after the
delete, find it as below.

## A deleted stack's history

Deleting a stack keeps its runs and their logs, but nothing in openplan shows
them, since nobody has access to the stack any more. An operator can read them
in Postgres (above says how to get there). Find the stack, then its runs:

```sql
select id, name, slug, deleted_by, deleted_at
from stacks
where deleted_at is not null
order by deleted_at desc;

select st.key, r.run_number, r.operation, r.status, r.trigger_actor, r.created_at, log.object_key
from stack_templates st
join template_runs r on r.stack_template_id = st.id
left join template_run_logs log on log.run_id = r.id
where st.stack_id = '<stack id>'
order by st.key, r.run_number, log.seq;
```

`object_key` is where the log is in the artifact store. Who had access to the
stack, and who deleted it, is in `security_audit_log` under the same
`stack_id`. Its Environment entries and AWS connections are erased, and can't be
brought back.

## Postgres connections

Postgres refuses a connection past its `max_connections`, 100 unless you
raised it. A request to openplan that needed it fails, and the api logs
`too many clients already`. Count what shares the server:

- **Each api opens at most 10.** Everything it does goes over those,
  permission checks included, and when all are busy a request waits its turn.
  It opens a few more for a moment while it starts and migrates.
- **Temporal, if it is on the same server, opens more than openplan.** An
  idle `temporalio/auto-setup`, which the release compose file runs, holds
  about 40 at its defaults. `SQL_MAX_CONNS`, `SQL_MAX_IDLE_CONNS`,
  `SQL_VIS_MAX_CONNS` and `SQL_VIS_MAX_IDLE_CONNS` on Temporal lower that.

`select usename, datname, count(*) from pg_stat_activity group by 1, 2 order
by 3 desc` shows who holds them now; how often the api's 10 run out is in its
[Metrics](#metrics).

To change the api's 10, add `pool_max_conns` to its database URL
(`POSTGRES_URL`, or `postgres.urlSecret` in the chart) and restart it:
`postgres://.../openplan?sslmode=require&pool_max_conns=5`. Any number from 1
works. A smaller one makes a busy api slower, and a permission check that has
no answer after 30 seconds, waiting for a connection included, ends as an
error (`500`).

## Upgrading

The steps are in the README ("Upgrading", for Compose) and the chart's
README ("Running it"). What one release promises the next is in
CONTRIBUTING.md ("Keeping upgrades working"). What happens during one:

- **The api migrates before it serves.** It applies the application's new
  migrations (`internal/postgres/migrations`, each in a transaction of its
  own), then OpenFGA's, then resolves OpenFGA's store and model. The
  migrations and the store and model each wait for a Postgres
  advisory lock for the schema (`internal/migrationlock`), so api replicas
  that start together take turns and the later ones find the work done
  (#906). The chart still runs one api and replaces it rather than rolling
  it, so the UI is down while the new one starts and migrates.
- **A migration that fails stops the start.** The api logs
  `openplan API failed` with `migrate postgres: apply migration <version>: ...`
  and exits, and Compose or Kubernetes restarts it into the same failure.
  The failing migration rolled back, and the ones before it stay applied;
  `select version, applied_at from schema_migrations order by version` lists
  them. Fix what the error names, such as rows a migration refuses to carry
  over, and the next start carries on from there. Migrations only go
  forward: there are none that undo, and nothing promises that the previous
  release reads a schema a later one migrated.
- **Workflows in flight carry on.** The new api's control worker picks up
  every running workflow where it stopped; CI's `workflow-replay` job checks
  each change against the last release's workflow histories. Work queued
  under the old release is started by the new one.
- **Replacing an executor fails the runs running on it.** A run's workspace
  and sandbox live in its executor (a tmpfs under Compose, the pod on
  Kubernetes), and Temporal doesn't move them to another one, so the plan or
  apply that was running fails. An apply stopped part way can leave its
  Terraform state locked. A run waiting for approval holds no executor: its
  plan is in the artifact store, and approving it starts the apply on any
  executor. To upgrade with nothing running, check that this finds nothing:

  ```sql
  select id, stack_template_id, run_number, operation, status
  from template_runs
  where status in ('queued', 'running', 'approved')
  order by created_at;
  ```

Upgrade one release at a time. Afterwards, check that the new one
[is running](#which-version-is-running).

### From v0.5.0 or earlier: root is gone

openplan has no root role any more: admin is the top one. **Nobody who was root
becomes an admin by upgrading,** so the first step comes before it.

1. **While the old version is still running, sign in as root, open Access and
   give yourself the admin role.** Do the same for everyone else who was root
   and should stay in charge. As Compose ships it, root is
   `admin@openplan.local`, whose password is public: give the role to your own
   sign-in instead. If you give it to the shipped account for now, take it away
   again before anyone else can reach Dex. That account also owns every stack it
   created: make your own sign-in an owner of each, and remove it there.
2. **On the same page, look at who else is an admin** and remove whoever
   shouldn't be. Everyone who is one stays one.
3. **Take the old setting out,** together with the new version:
   - Helm: delete `api.rootSubject` from your values. The chart doesn't render
     until it is gone. `helm upgrade --reuse-values` can't drop it: use
     `--reset-then-reuse-values --set api.rootSubject=null` once instead (Helm
     3.14 or later).
   - The release's Compose files: download the new three, and make your changes
     to the compose file and `dex.yaml` again, as at every upgrade. The new
     `dex.yaml` brings back the accounts with a published password; each has
     only the roles you left it in steps 1 and 2.
   - A git checkout: delete `OPENPLAN_ROOT_SUBJECT` from `.env`. Compose no
     longer passes it on, but an api run on the host with `.env` loaded stops
     until it is gone.
   - Your own manifests, or a compose file you edited: delete
     `OPENPLAN_ROOT_SUBJECT`. The api doesn't start until it is gone. A manifest
     that passes words of its own to `openplan-api` now gets a usage text
     instead of an api.
   - An install that follows `develop` by itself, such as Docker Desktop's with
     Argo CD: there is no moment between, so take step 1 before this change
     reaches `develop`.
4. **Stop every old api before the new one starts.** The chart and Compose do.
   An old one that starts beside a new one writes root's records again, and
   Access fails until the new one restarts.
5. **Start the new version and read the api's log.** One line names each person
   who was root, with the command that makes them an admin.
6. **Open Access and check who is an admin.** If you have no access, open "I run
   the server openplan is on" on the page you get and run the line. Someone who
   was root and has a role on a stack sees their stacks instead of that page:
   their id is `sub` in `/v1/me`, and the rest is under
   [Make someone an admin](#make-someone-an-admin).

Going back to the older release takes `OPENPLAN_ROOT_SUBJECT` again, and it
writes root's records again. People made admins meanwhile stay admins, and the
next upgrade removes root once more.

## Rotating secrets

What each key protects is under "Secrets" in
[security-architecture.md](security-architecture.md#secrets). What changing
each one does today:

| Secret | To change it |
| --- | --- |
| `CREDENTIAL_ENCRYPTION_KEY` | Not possible yet (#324). Nothing re-encrypts under a new key, and with one the api refuses to start: the workload identity signing key it made on its first start no longer opens (`decrypt workload identity key (has CREDENTIAL_ENCRYPTION_KEY changed since it was stored?)`). Every stored credential and waiting plan is unreadable with it too. Put the old key back. |
| `SESSION_ENCRYPTION_KEY` | Set the new key and restart the api, every replica at once: one still on the old key deletes the sessions the others create. Everyone signs in again: every session from before stops working, and a sign-in in progress fails. A browser still holding an old session's cookie is sent to sign in on its next request, and the api deletes that session as it does. |
| The workload identity signing key | Not possible: the api makes one, the first time it starts with a credential key, and nothing adds or retires another. It is as sensitive as the credential key ([workload-identity.md](workload-identity.md)). |
| `GITHUB_APP_PRIVATE_KEY` | Generate a new key in the GitHub App's settings, set it (`api.githubApp.privateKeySecret` in the chart), and restart the api; then delete the old key in GitHub. openplan stores nothing made with it: the installation tokens it mints stay in memory and expire within the hour. |
| `OIDC_CLIENT_SECRET` | Change it at Dex and the api together, and restart both; under the release compose both read it from `.env`. Sessions survive: the secret is used only to exchange a sign-in's code. |
| Postgres and Valkey passwords (release compose) | Change them in `.env`. A database password reaches Postgres only when its volume is created, so change the role's password in Postgres as well. Valkey's users are defined from the same variables as the URLs, so `docker compose up -d` changes both sides. It recreates Valkey, which holds running commands' output in memory only, and a new executor password recreates the executors, so do it with nothing running (see [Upgrading](#upgrading)). |

## Make someone an admin

Whoever can run a program beside the api can make anyone who has signed in an
admin. That is how a new install gets its first admin, and the way back in
when no admin can help. The program is already in the api's image, and the
person is an admin at once: nothing restarts, and nobody signs in again.

**1. Have them sign in, and get their id.** Someone with no role yet sees the
whole line to run, id included, on the page that opens. Anyone else opens
`/v1/me` on openplan's address in the browser they signed in with, such as
`https://openplan.example.com/v1/me`: their id is the value of `sub`. It is
never an email address.

**2. Run the line for your install,** with their id in place of `<id>`:

- The release's Compose file, from any folder:

  ```bash
  docker compose -p openplan exec api openplan-api make-admin <id>
  ```

- A git checkout's Compose file, from any folder:

  ```bash
  docker compose -p openplan-compose exec api openplan-api make-admin <id>
  ```

  `-p` is the Compose project's name. If yours differs, `docker compose ls`
  lists it.

- The api run on the host, from the checkout:

  ```bash
  set -a && source .env && set +a && go run ./cmd/api make-admin <id>
  ```

- Kubernetes:

  ```bash
  kubectl -n <namespace> exec deployment/<name>-api -- openplan-api make-admin <id>
  ```

  `<name>` is the Helm release's name, with `-openplan` after it when the
  release's name doesn't contain `openplan`: `openplan-api`, or
  `platform-openplan-api` for a release called `platform`.

It says who is an admin now. Check that the name and email are the ones you
meant:

```text
<id> "Pat" "pat@example.com" is an admin.
If openplan is open in their browser, they need to reload the page.
```

Admin replaces any other platform role they had; their roles on stacks stay.
Running the line again does no harm. It exits with 0 once the role is saved,
with 1 when nobody with that id has signed in or it couldn't finish, and with
2 when the words after `openplan-api` are wrong. It takes at most 30 seconds.
The [audit trail](security-architecture.md#audit) records the change as made
by `system:make-admin`: it can't say who ran the line.

### Where nobody may run commands in pods

A Job does the same. Create it by hand and never commit it: a tool that syncs
a repository to the cluster would run it again, and bring back an admin
someone has since removed.

```yaml
apiVersion: batch/v1
kind: Job
metadata:
  name: make-admin
  namespace: <namespace>
spec:
  backoffLimit: 0
  ttlSecondsAfterFinished: 3600
  template:
    metadata:
      # Not the api's labels: its Service would send people to this pod.
      labels:
        app: make-admin
    spec:
      restartPolicy: Never
      containers:
        - name: make-admin
          # The image the api runs now, tag included:
          # kubectl -n <namespace> get deployment/<name>-api -o jsonpath='{.spec.template.spec.containers[0].image}'
          image: ghcr.io/openplanhq/openplan-api:<tag>
          args: ["make-admin", "<id>"]
          env:
            # postgres.urlSecret in the chart's values.
            - name: POSTGRES_URL
              valueFrom:
                secretKeyRef:
                  name: openplan-credentials
                  key: database-url
```

`kubectl -n <namespace> logs job/make-admin` shows what it printed. To run it
again, for someone else or after a typo, delete it first:
`kubectl -n <namespace> delete job make-admin`. Two installs need more than
`POSTGRES_URL`:

- **One whose api sets `OPENFGA_STORE_NAME`** passes the same value here.
  Where two installs share a database, leaving it out makes the person an
  admin of the other one, and the Job still reports success.
- **One whose Postgres has a certificate from the CA in
  `api.trustedCASecret`,** and checks it, mounts that Secret here and sets
  `SSL_CERT_DIR`, as the api's own Deployment does.

### Someone else has an admin's account

Make one account you trust the only admin:

```bash
docker compose -p openplan exec api openplan-api make-admin --only <id>
```

On another install, put `--only` before the id in its own line. Everyone else
loses the admin role in the same step, and the line lists them. What only an
admin may do is refused from their next request on, without signing them out;
a live log they already have open can go on for up to 20 seconds. Then undo
what the account did, starting with what goes on working for whoever had it:

1. **Other roles haven't changed.** Open Access and remove the editors and
   viewers who shouldn't be there: an editor can point every template at other
   code. Then do the same on each stack's Access page.
2. **Templates.** Check each one's repository and ref: a template pointed at
   someone else's code runs that code the next time a stack moves to it. The
   audit trail doesn't record that change.
3. **Runs.** End the ones that are going and discard the plans waiting for
   approval, unless you know them.
4. **Environment entries and AWS connections.** Look for ones you don't know.
   The trail doesn't record these either.
5. **Cloud credentials stored in openplan.** Replace them at the cloud
   provider: a template can print or send the ones its run was given.
6. **The audit trail,** for the roles the account gave and the plans it
   approved. There is no page for it yet (#327), so ask Postgres:

   ```sql
   select recorded_at, action, target_user, stack_id, old_role, new_role, outcome, target_id
   from security_audit_log
   where actor_subject = '<id of the account>'
   order by id;
   ```

   The `revoke` rows by `system:make-admin` say who lost the admin role, should
   you need that list again.

Last, take the account back where it lives, in Dex or at the provider behind
it. Until then, whoever has it can still sign in, with no more than the roles
left to it.

### When something else is wrong

- **Dex is down, or the api won't start.** The api needs Dex to start, and
  `make-admin` needs only Postgres. Under Compose, run it in a container of
  its own, from the folder with the Compose file:

  ```bash
  docker compose -f docker-compose.release.yaml run --rm --no-deps api make-admin <id>
  ```

  In a git checkout, leave out `-f docker-compose.release.yaml`. On
  Kubernetes, use the Job above.
- **An admin lost their password.** They are still an admin: reset the
  password where the account lives. For a Dex password user that is the
  hash in Dex's config (`staticPasswords`, bcrypt, written base64-encoded in
  openplan's shipped configs); for anyone who signs in through a connector,
  the provider behind it. openplan stores no password.
- **An admin left.** Another admin removes them on Access. If they were the
  only one, make someone else an admin first: openplan refuses to remove the
  last.
- **The wrong person was made an admin.** Make the right one an admin, who
  then removes the other on Access.
- **A connector was renamed, or a Dex user's `userID` changed.** Everyone it
  signs in has a new id, with no roles. Make one of them an admin again, by
  the new id, and they give the others theirs back. The old ids stay on the
  Access pages until someone removes them.
- **A backup was restored.** The admins are the ones from the time of the
  backup.

## Backup and restore

Not covered yet. Documenting and rehearsing it is #315, deferred until
after 1.0. If the restored database has no admin who can sign in,
[make someone an admin](#make-someone-an-admin).
