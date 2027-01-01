# Security architecture

What openplan trusts, what it defends, and how, as the code does it today.
[SECURITY.md](../SECURITY.md) is the short version, and the list of what
isn't protected yet. The details live beside the code they describe: sign-in
and sessions in [authentication](authentication.md), the run sandbox under
"Runner Security" in [architecture](architecture.md#runner-security), and the
tokens runs use for AWS in [workload identity](workload-identity.md).

## Invariants

1. Every path needs a session except the health probes, the sign-in routes
   and the workload identity issuer's documents, which the
   [API reference](openapi.yaml) marks with an empty `security`. These are
   exact paths, so a new route is protected without anyone listing it.
2. The api knows a caller only by their session's subject, the `sub` the
   identity provider issued. Names and email addresses are for display.
3. Nothing in a request names the actor: a route that reads a body refuses
   an unknown field (`400`), and the actor recorded for a request is always
   the session's subject. What no request caused is recorded as
   `system:make-admin` or `system:first-admins`, names no person's id can have:
   an id with a colon can't hold a role.
4. A path naming a tenant other than `default` is a `404` before its handler
   runs.
5. Every write is authorized before it changes anything, and every read
   before it returns anything. Everything in a stack takes the stack's
   decision.
6. An authorization failure is an error, never a decision: `500`, never a
   `403`, and never allowed.
7. Template code runs only on the executor, in a gVisor sandbox of its own,
   with the run's own cloud credentials and nothing else of openplan's.
8. No secret crosses Temporal in the clear, and Environment entries and keys
   are stored encrypted. "Secrets" says what isn't.

## Trust boundaries

```text
Browser (untrusted) -----------------------> Dex: sign-in pages
   |  one httpOnly session cookie
   v
web (nginx): the UI; proxies /v1, /healthz and /oidc/
   |
   v
api (control plane) -----------------------> Dex: keys, code exchange
   |  OpenFGA in process; every encryption key
   +--> Postgres: state, sessions, tuples, audit, encrypted secrets
   +--> GitHub: template sync
   +--> Valkey, artifact store: run output
   +--> Temporal <------------------------- executor (data plane)
                                              no database URL, no
                                              encryption key
                                              +--> Valkey (append only)
                                              +--> artifact store
                                              +--> gVisor sandbox per activity:
                                                   tofu and git, template code
                                                   --> cloud APIs, state
                                                       backends, GitHub
```

| Component | Trusted with | Never has |
|---|---|---|
| Browser | A cookie that names a session row | A token or any authority: what the UI hides is never an access control |
| Dex | Signing people in | A role: authority is in OpenFGA |
| api | Sessions, every authorization decision, the audit trail, template sync, every encryption key. Whoever can run a program in its container, or has its `POSTGRES_URL`, can make themselves an admin | A template's code running in it |
| OpenFGA | Stack and platform relations | A listener: it runs inside the api, on the api's Postgres |
| Temporal | Running the workflows the api accepted | A secret: it holds subjects, public keys and ciphertext |
| executor | Running each activity in its sandbox; each run's private key, in memory; the artifact store's key; a Valkey user that can only append | A database URL, an encryption key, the OIDC client secret |
| Artifact store | Finished logs (masked, not encrypted), saved plans (encrypted) | An access decision: the api authorizes before it reads |

How each link is protected:

- **Browser to openplan.** In production (`OPENPLAN_ENVIRONMENT=production`,
  which the Helm chart sets) `OPENPLAN_PUBLIC_URL` must be HTTPS and cookies
  are `Secure`. The web server sends a Content-Security-Policy that allows
  this origin alone, `X-Content-Type-Options: nosniff` and
  `Referrer-Policy: same-origin`; the chart's copy adds HSTS. It doesn't
  proxy `/readyz`.
- **api to Dex.** In production the issuer must be HTTPS.
- **api to Postgres.** openplan requires no TLS. pgx's default
  (`sslmode=prefer`) tries TLS without checking the certificate and falls
  back to plaintext; only `sslmode=verify-ca` or `verify-full` checks it.
- **api and executor to Valkey.** TLS only with a `rediss://` URL. The
  executor signs in as its own user, which the release compose file, and the
  chart's README, let only append.
- **api and executor to Temporal.** No TLS and no authentication: openplan's
  Temporal client sets an address and a namespace and nothing else.
- **AWS to openplan.** AWS fetches the workload identity issuer's discovery
  document and public keys from `/oidc/.well-known/` with no session. The
  private key that signs run tokens never leaves the api; whoever holds it
  can mint a token for any installed template.

Authorization is decided when a command is accepted. A run keeps going if the
person who started it loses access; approving, discarding and ending it are
new commands, authorized afresh. A platform role change is decided twice: once
it has its turn, the api asks again whether its author is an admin, so someone
whose role was just taken can't finish one and put themselves back (`403`).

## Authentication

[Authentication](authentication.md) has the whole flow. In short:

- The api speaks OIDC to the issuer `OIDC_ISSUER_URL` names. Every
  deployment openplan ships uses Dex, and other providers (a corporate IdP,
  GitHub, LDAP) plug in as Dex connectors. openplan holds no password.
- The api runs the authorization-code flow with PKCE S256 on the server, as a
  confidential client. It verifies the ID token once, at the callback
  (signature, issuer, audience, expiry, subject and nonce), and copies its
  claims onto a session row. Nothing from the token feeds an access decision.
- The browser gets one cookie, `HttpOnly`, `SameSite=Lax` and `Secure` in
  production, holding a random reference to the row; the row stores only its
  SHA-256 hash. An `Authorization` header authenticates nothing. A session
  ends at the earlier of an absolute bound (8 hours) and an idle bound
  (1 hour), both configurable, or when logout, a back-channel logout or
  another sign-in in the same browser revokes it.
- Nothing at Dex reaches openplan after sign-in: Dex v2.45.1 sends no
  back-channel logout. A person disabled there keeps their session until its
  bound, and their grants until someone revokes them.
- Every route that changes something is `POST`, `PUT`, `PATCH` or `DELETE`,
  and `SameSite=Lax` keeps the cookie off a cross-site request of those. The
  one exception is sign-in's own callback, which its sealed `state` protects.
  There is no CSRF token.

## Tenant

openplan is single-tenant. Every install serves the built-in tenant
`default`, and nothing configures it. Every tenant route checks its
`{tenant_id}` before its handler runs: any other value, or a path id Postgres
text can't hold (a NUL or invalid UTF-8), is a `404` that says nothing about
what exists. OpenFGA's tuples carry no tenant, so a stack is looked up in the
request's tenant before it is authorized, and each tenant has a template
catalog of its own, with the tenant's id. The UI reads the tenant from
`GET /v1/me` and has no setting of its own.

## Roles and permissions

Every grant is an OpenFGA tuple, and the model in
`internal/authorization/authorization-model.fga` derives every permission.
Nothing caches a decision: OpenFGA's caches are off, so each request is checked
against the tuples as they stand, and a revoked role stops working on the next
request. A check with no answer after 30 seconds is an error, never a refusal.
A live-log stream already open checks again every 20 seconds that its viewer's
session is still live and that they may still view the stack, and ends when
either fails, so a revocation or a logout reaches it within 20 seconds.

### Platform roles

Platform roles are relations on the one `platform` object:

| Role | Holds |
|---|---|
| `viewer` | Reading templates; viewing every stack |
| `editor` | A viewer's, and registering and managing templates, and creating stacks |
| `admin` | An editor's, and granting platform roles, and everything on every stack |

A platform role reaches a stack through the stack's `parent` edge, written
with its owner's grant when the stack is created.

openplan never comes with an admin: whoever runs the server makes the first one
([authentication](authentication.md#the-first-admin)). The last admin can't be
removed or demoted through the api.

Up to v0.5.0 a `root` role stood above admin. At every start the api deletes
what is left of it, and logs who lost it. That log line is the only record:
there is no audit event.

### Stack roles

The stack roles are a ladder, `viewer` < `operator` < `approver` < `owner`,
each holding every permission of the one below:

| | `can_view` | `can_operate` | `can_approve` | `can_manage_access`, `can_manage_credentials` |
|---|---|---|---|---|
| `viewer` | yes | no | no | no |
| `operator` | yes | yes | no | no |
| `approver` | yes | yes | yes | no |
| `owner` | yes | yes | yes | yes |
| Platform `viewer`, `editor` | yes | no | no | no |
| Platform `admin` | yes | yes | yes | yes |

Only direct roles can be granted. A derived permission can't be written, and
neither can `parent`. A person holds one role on a stack: granting
another replaces it, though two concurrent changes can leave them two (#422).

### Reading templates

Anyone who holds a role, on the platform or on any stack, may read every
template, its revisions and their variables (#968): installing a template and
editing its variables take them. Only a platform `editor` and up may change
one. Being signed in is not enough, since anyone your identity provider lets
in can sign in.

Templates are in a `catalog`, one object per tenant, inside the platform and
beside the stacks. Both questions are asked of it:

| | `can_view` | `can_manage` |
|---|---|---|
| Holds a role on any of the tenant's stacks | yes | no |
| Platform `viewer` | yes | no |
| Platform `editor`, `admin` | yes | yes |
| Signed in, no role | no | no |

A platform role reaches the catalog through its `parent` edge, as it reaches a
stack. A stack role doesn't reach it: it counts on its stack only. Instead the
catalog names each stack's `member` group, everyone who holds one of the four
roles on that stack, as a `viewer`. That is one tuple per stack, written when
the stack is created and removed when it is deleted. Nothing is stored per
person, so losing the last role, by a revocation or with its stack, ends it on
the next request. The grant API can't write to the catalog.

At every start the api adds what is missing: the catalog's `parent` edge, and
the tuple of any stack without one, such as those from before there was a
catalog. While an upgrade rolls out, a stack made by a replica still on the
old version waits for the next start of the api: until then, someone whose only
role is on that stack can't read templates. A stack deleted by such a
replica leaves its tuple behind. It lets nobody in, since the stack's roles are
gone.

`member` holds direct roles only. Naming `can_view` instead would follow every
stack's `parent` edge, a full check for each stack.

### What each route needs

The permission each route needs is its `security` in the
[API reference](openapi.yaml), and is written nowhere else.

A caller who can't view a stack is told it isn't there, `404`, for a write as
for a read, so a refusal never confirms that a hidden stack exists. Only a
caller who can view it, and may not do what they asked, gets `403`. A run, an
installed template or an Environment entry resolves to its stack in the
request's tenant first, and the stack is what is authorized: an id alone
grants nothing.

Lists leave out what the caller can't view, and don't say what they left out.
The stack list checks stacks in batches of 50 until its page is full; if a
batch fails, the whole list fails rather than come back short.

## Approval

An apply runs a plan someone with `can_approve` approved, or one started with
auto-approve, which takes `can_approve` itself. The api refuses an approval
with `409` unless the run is waiting for approval, is its template's pending
plan, and that plan still matches the template's desired configuration and
revision. The approval, its audit event and the apply's start commit in one
transaction, and the apply runs the saved plan the approver reviewed.

Anyone with `can_approve` may approve their own plan, platform admins
included: openplan doesn't compare the approver with whoever started the run.

## Access changes

OpenFGA runs inside the api and keeps its tuples in the api's Postgres, so a
tuple write joins the transaction of the change that caused it.
`internal/authorization/write.go` makes that possible by transcribing
OpenFGA's own write path without its transaction; the differential test
(`make differential-test`) is what notices when the two drift.

- Creating a stack writes the stack row, its creator's `owner` grant, its
  `parent` edge and the audit event in one transaction. A stack that exists
  is one its creator can reach.
- A role change reads the current grants, applies the last-owner or
  last-admin guard, writes the new grants and the audit event, all in one
  transaction.
  Repeating it changes no tuple but records another event, and so does
  revoking a role nobody holds.
- Deleting a stack removes every tuple on it, the `parent` edge with the
  grants, erases its Environment entries and AWS connections, and writes the
  audit event, all in the transaction that marks it deleted. From then on
  nobody can view it, so it and everything under it answer `404`. A role
  change holds the stack's row first, so none lands on a stack as it is
  deleted ([deleting a stack](architecture.md#deleting-a-stack)).
- A write lands or rolls back with the rest. Nothing is confirmed afterwards
  or retried in the background.
- A stack's last owner can't be demoted or removed: `409 last-owner`. The
  guard's read takes no lock, so two concurrent demotions of two different
  owners can both pass it and leave the stack with none (#244, #422).
- The platform's last admin can't be demoted or removed, not even by
  themselves: `409 last-admin`. Platform role changes take turns: each first
  updates the one row of `platform_role_turn`, so a second one waits for the
  first to commit and then reads what it left. Two admins removing each other
  at the same moment leave one, and one person never gets two of `viewer`,
  `editor` and `admin`.
- Listing grants fails when the store holds a tuple the model couldn't have
  stored, rather than return a shorter list that looks ordinary.
- Someone who has never signed in can't be granted a role (`422`, issue
  `not_signed_in`): openplan knows a person only once Dex has signed them in.
  `OPENPLAN_FIRST_ADMIN_IDS` is the exception: it names people by id before
  they have.

## Failures

Every error from `/v1` and `/healthz` is an RFC 9457 problem document, and
the [API reference](openapi.yaml) lists every type. Sign-in is the exception:
its failures are an HTML page, and back-channel logout answers Dex in plain
text. These are the answers a security rule decides:

| Condition | Status | Rule |
|---|---|---|
| No session, or one that has ended | `401` | One answer for every reason, with nothing about the cookie or the session |
| The session can't be read | `503` | Still refused; the browser retries |
| Another tenant, a resource that doesn't exist, or one the caller can't view | `404` | The same answer for all three |
| A stack the caller can view, and an action they may not take; a platform action they may not take | `403` | Nothing about the policy |
| An authorization failure: a database error, a timeout, a tuple that can't be trusted | `500` | Never a refusal, never allowed |
| The stack's last owner | `409 last-owner` | Only to a caller who may manage the stack's access |
| The last admin | `409 last-admin` | Only to a caller who may manage platform access |

Without a session, an unknown path is a `401` too, so a caller who isn't
signed in can't learn which paths exist. Nor does any answer tell them which
version of openplan is running. No error body quotes a token, a
claim, a Go error or a dependency's answer. A `500` says nothing about its
cause; the api logs the cause under the request id the response carries.

## Audit

Audit events are rows in `security_audit_log`, in Postgres. Each records when,
the actor's subject, the action, the person it targeted, the tenant, the
stack, the old and new role, the outcome, and the id of the request that
caused it: the same id as the response's `X-Request-Id` and its error body's
`request_id`, so an event can be found from either. The api mints that id
for every request; an `X-Request-Id` the request arrives with is only logged
beside it, as `inbound_request_id`, and never recorded. A failure also
records the operation attempted, a stable reason and the id it targeted.

| Event | When | Written |
|---|---|---|
| `grant`, `revoke` | A stack is created and its creator becomes owner; a stack or platform role is granted, changed or revoked | In the change's transaction: the change doesn't commit without it |
| `grant`, `revoke`, by `system:make-admin` | `openplan-api make-admin` gives someone the admin role, and with `--only` takes it from each of the others | In the change's transaction. It has no request id, and can't say who ran the command |
| `grant`, by `system:first-admins` | At a start where nobody is an admin, `OPENPLAN_FIRST_ADMIN_IDS` makes someone one | In the change's transaction, with no request id |
| `approval_granted` | A plan is approved, or a run starts with auto-approve. It records the approver, the stack, the run (as the id it targeted), the tenant, the outcome and the request id | In the approval's transaction |
| `run_discarded` | A plan waiting for approval, or approved and not yet applying, is discarded. It records whoever discarded it, and the rest as an approval does. A discard that comes too late records nothing | In the discard's transaction |
| `stack_deleted` | A stack is deleted. It ends every role on the stack, so none of them gets a `revoke` of its own. A delete refused because of what is in the stack records nothing | In the delete's transaction |
| `failed_access_attempt` | A permission check refuses a write (reason `forbidden` or `not_found`) | After the refusal, outside any transaction |
| `grant` or `revoke`, failed | The last-owner guard refuses a change (`last_owner`), or the last-admin guard does (`last_admin`) | The same |
| `approval_rejected` | An approval of a run that isn't waiting (`run_not_approvable`), or whose plan is stale (`plan_stale`) | The same |

- A refusal is recorded on a context of its own, so a caller can't erase it
  by hanging up. It is best effort: a failed write is logged, and the caller
  gets their answer anyway.
- Only rule checks (`422`) run after the permission check. A body that
  can't be read (malformed JSON, an unknown field, a NUL, over 1 MiB) is
  refused with `400` or `413` before it, and leaves no event.
- Reads aren't audited, nor sign-ins, nor an outage, which says nothing about
  the caller. Nor are other writes: registering, re-pointing, syncing or
  deleting a template; installing one, or changing its configuration or
  revision; starting a run, except with auto-approve; ending a run;
  connecting or disconnecting AWS; adding or deleting an Environment entry,
  which records nobody anywhere.
- openplan only appends to the table, but the database doesn't enforce it.
  Nothing in openplan reads it yet (#327); query it with SQL.
- No event holds a token, a password or a secret.

## Secrets

At rest, openplan encrypts with AES-256-GCM:

| What | Where | Key |
|---|---|---|
| Environment entries, sensitive or not | Postgres | `CREDENTIAL_ENCRYPTION_KEY` |
| Each run's plan key | Postgres, until the run ends | `CREDENTIAL_ENCRYPTION_KEY` |
| The workload identity signing key | Postgres | `CREDENTIAL_ENCRYPTION_KEY` |
| A saved plan | Artifact store | The run's plan key, bound to the run |
| The ID token behind a session, kept for logout at a Dex with sessions; Dex v2.45.1 has none, so it is never sent | Postgres | `SESSION_ENCRYPTION_KEY` |
| The sign-in transaction cookie: state, nonce, PKCE verifier | Browser | `SESSION_ENCRYPTION_KEY` |

A session cookie is stored only as its SHA-256 hash. openplan never stores
Terraform state, which stays in each template's own backend, and never a
password, which Dex holds. What it stores unencrypted:

- an installed template's configuration, which refuses a sensitive
  variable's value (that comes from a `TF_VAR_<name>` Environment secret
  instead);
- a plan's change list, in Postgres, which every viewer of the stack can
  read. It masks what tofu marks sensitive and, wherever they appear in it,
  the values a run's log masks (#920);
- finished run logs, and running output in Valkey.

`CREDENTIAL_ENCRYPTION_KEY` is optional at boot: without it there are no
Environment entries and no workload identity, and a run can't save its plan.
Once set, it can't change (#324): with another key the api won't start,
because the workload identity signing key won't open. Changing
`SESSION_ENCRYPTION_KEY` ends every session: an old cookie gets `401` and
goes to sign-in, and its row is deleted. A ciphertext isn't bound to the column
it was written to (#810).

In production the api won't start with a key or password this repository's
examples publish (a key in any encoding), and names every setting at fault
without quoting one; the executor does the same for its Valkey URL and S3
secret key.

**To a run.** The api resolves a run's Environment (the stack's entries, with
the installed template's on top), a GitHub token for the one repository with
read access to its contents, and, with workload identity, a token per command.
It seals them to an X25519 key the executor generates for the run
(`internal/runseal`), whose private half stays in the executor's memory, so
Temporal's history holds a public key and ciphertext. A saved plan holds
variable values and sensitive attributes in plaintext, so the executor
encrypts it before uploading it. Its key reaches the executor sealed like the
rest, and is dropped when the run ends, so the plan can't be opened again,
whoever holds the file. The plan changes the UI lists are read inside the
plan's sandbox, with every value tofu marks sensitive, and every value the
log masks (below), replaced; the plan's JSON never leaves it.

**In a run's log.** Every Environment value not marked plain, and the workload
identity token, is replaced with `******` as the log is written, in its live
stream, in the run's error summary, and, inside the plan's sandbox, in its
plan's change list (#920). That catches the run's exact values only: a
template that prints a credential encoded or in pieces gets past it, and so
does a rotated credential's earlier value, which a plan shows where a resource
still holds it. An entry can't take a name that would change openplan's own
commands or switch on Terraform's debug log, which writes values masking can't
catch: see "Credentials" in [architecture](architecture.md#credentials) for the
list.

## Template code

A template is arbitrary code: providers, provisioners, `local-exec` and the
`external` data source run anything. Only platform editors and up can
register one, but that limits who can attack, not what an attack can do.
"Runner Security" in [architecture](architecture.md#runner-security) has each
mechanism of the sandbox, where it lives, and what it doesn't cover.

Template sync is the one place the api handles a template's files. It clones
the repository as the api's own user, outside any sandbox. A process of its
own then reads the template: its Terraform files, `template.yaml` and
`.tfvars` files, and the Terraform files of the modules it uses from the same
repository. It parses them and runs none of them. The process is the api's own
binary, started for that one sync (`openplan-api read-template`), with only the
environment git gets: `PATH`, `HOME`, `TMPDIR`, and the proxy and CA settings.
It may take 256 MiB of memory beyond what it starts with, 64 MiB of stack and
10 seconds. A template that takes more is invalid, and the api goes on. One
template is read at a time.

Every read goes through an `os.Root`, so a link out of the clone fails, and
reads stop at 1 MiB for `template.yaml` and 10 MiB for the Terraform files of
the template's own folder. When those and its modules' pass 10 MiB together,
the whole repository counts as the template. The clone itself has no size cap.
Of what git prints, the api keeps the lines it asked for and 64 KiB of anything
else.

What the api keeps of a template it treats as text. The one thing it parses
again is a variable's type, when someone saves values: one at a time, of at most
64 KiB, nested at most 100 deep, and without working out the defaults in it. One
save has at most 512 KiB of them parsed.

Whoever can push to a registered template's ref decides what its next sync
records. A stack runs that revision only once someone installs it or changes
to it.

## Threat model

What isn't mitigated yet is in [SECURITY.md](../SECURITY.md).

| Threat | Mitigation |
|---|---|
| Session theft | A cookie that names a revocable row, never a token; `Secure` and HTTPS in production; idle and absolute bounds |
| Sign-in forgery: a forged callback, a redirect elsewhere | Sealed `state` and `nonce`, PKCE S256, `return_to` reduced to a same-origin path outside `/v1` |
| Cross-site requests | `SameSite=Lax`, and no change on a `GET` but sign-in's callback |
| Actor spoofing: an `actor` or `approved_by` field | Unknown fields are refused; the actor of a request is always the session's subject |
| Tenant swapping | `404` before the handler; a stack is found in the request's tenant before it is authorized |
| Privilege escalation | Only direct roles are grantable; no role comes from a token |
| Stale access after a revocation | No decision cache. A run already accepted carries on; an open live-log stream checks its viewer's session and access again every 20 seconds |
| Confused deputy: a child's id used on another stack | Every child resolves to its stack in the request's tenant, and the stack is authorized |
| Enumeration | The same `404` for hidden and missing; filtered lists; `401` for every path without a session |
| Authorization outage read as allow or deny | A failure is a `500`, never a decision |
| An access change with no record | Grants, revocations and approvals commit with their event; refusals are recorded apart |
| Secret leakage | See "Secrets" |
| Hostile template code | A gVisor sandbox per activity; see "Template code" |
| Forged run results | Partly. An apply's counts come from tofu's machine-readable stream and a plan's from its JSON, so text a template prints can't fake them. Template code runs in the same sandbox as tofu, as the same user, so code that rewrites those files can |
| Malformed input | A body is capped at 1 MiB (`413`); a NUL in one is `400` (`422` inside a template's `config`); a path id Postgres can't hold is `404`, a query parameter `400` |

## Logs and probes

The api logs the cause of every `500` with its request id, and every audit
write that failed. `/healthz` says only that the process is up. `/readyz`
says whether Postgres, Temporal and Valkey answer, each as `up` or `down` and
nothing more; the api logs why. See [operations](operations.md).

## Where it's tested

The guard tests cover what would otherwise fail silently, in production:

- The model's permission matrix,
  `internal/authorization/authorization-model-tests.fga.yaml`, which
  `go test` runs.
- The routes and the permission each needs, `docs/openapi.yaml` against the
  server: `internal/api/openapi_test.go`.
- The transaction-aware tuple write: `make differential-test`, against a real
  Postgres.
- Platform role changes taking turns: two at the same moment, each on a
  connection of its own, against a real Postgres
  (`internal/postgres/platform_roles_test.go`), and a change whose author has
  just lost the admin role.
- The sandbox: `make sandbox-test`, against runsc in the executor image.
- The web server's headers: `deploy/web/nginx_test.go` checks that the chart's
  copy sends the image's, and HSTS.

## Decisions

| Decision | Why |
|---|---|
| Every shipped deployment signs in through Dex | One provider to integrate; every other sign-in is a Dex connector |
| Authority lives in OpenFGA, never in the token | A token's claims can't be revoked or changed after sign-in; a tuple can |
| One tenant, `default`, built in | The owner's decision; the id still scopes every row, path and workflow, so a hosted openplan needs no migration |
| A tuple write joins the transaction that caused it | An access change and its audit event commit together, with no reconciliation to run |
| Authorization is decided when a command is accepted | Workflows stay deterministic; revocation stops the next command |
| Self-approval is allowed | The owner's hotfix, 66eb9d2 |
| 1.0 has no network isolation for runs | The owner's call, 2026-10-14, reaffirmed 2026-10-23; the egress filter (#504) comes after 1.0 |
