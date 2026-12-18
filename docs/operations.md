# Operations runbook

What an operator does when something goes wrong. Each section says how to
recognise the case, what is and isn't at risk, and the steps that recover
from it. Sections are added as the cases get an answer in the product
(openplanhq/openplan#320 tracks the rest).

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
  that starts with `readiness:`.

The web server doesn't proxy `/readyz`, so it can't be reached through
openplan's public address; ask the api itself.

- **Kubernetes.** The chart's readiness probe is `/readyz` and its
  liveness probe `/healthz`, so `kubectl -n openplan get pods` shows the
  api `0/1` ready while Postgres is unreachable, and
  `kubectl -n openplan describe pod` shows the failing probe. For the body,
  `kubectl -n openplan port-forward deployment/openplan-api 8081` (the
  deployment is `<release>-api`), then `curl -s localhost:8081/readyz`.
- **Compose.** The release compose file's api health check is `/readyz`, so
  `docker compose ps` shows the api `unhealthy` while Postgres is
  unreachable. For the body,
  `docker compose exec api wget -qO- http://127.0.0.1:8081/readyz`. The
  image's `wget` prints no body for a `503`, only
  `server returned error: HTTP/1.1 503`, which means Postgres is down.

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

## A run ran out of workspace space

The run failed, and its error says "the run's workspace ran out of space
(limit 2048 MiB)". Its log shows what the template was writing when it hit
the limit, usually "no space left on device", sometimes a bare "I/O error".

Each run's workspace, where its template, modules and providers are
installed, is a tmpfs of its own, `EXECUTOR_WORKSPACE_MIB` in size (2048 by
default). A run that fills it fails; the runs beside it on the same executor
are unaffected. Installed, the AWS provider takes 777 MiB, azurerm 219 MiB and
google 135 MiB, so a template with several large providers, or one that
writes large files of its own, can outgrow the default.

- **A plan** that failed this way changed nothing. Raise the limit and plan
  again.
- **An apply** can have stopped halfway, as when it runs out of memory: some
  resources may have changed, and the state may still be locked. Raise the
  limit, then plan again and read what the plan says is real before applying
  anything, as after a run you ended (above).

To raise it, set `EXECUTOR_WORKSPACE_MIB` on the executor (the chart's
`executor.workspaceMiB`) and restart it. A workspace is memory, so give the
executor the memory to match: it refuses to start unless
`EXECUTOR_MAX_SESSIONS` workspaces of that size fit in its memory.

## The executor refuses to start: its workspaces don't fit in memory

The executor exits at startup with "EXECUTOR_MAX_SESSIONS (N) workspaces of
EXECUTOR_WORKSPACE_MIB (M MiB) don't fit in the X MiB of memory this executor
has". Every run's workspace is a tmpfs, held in memory, and the executor
refuses a configuration in which the runs it takes at once could fill theirs
and run it out of memory before any of them reached its limit. The memory it
counts is its container's memory limit, or, with no limit, as Compose runs
it, the machine's (or Docker Desktop's VM's).

Lower `EXECUTOR_MAX_SESSIONS` or `EXECUTOR_WORKSPACE_MIB`, or give the
executor more memory. For more runs at once without a bigger executor, run
more executors: each takes one run at a time by default.
