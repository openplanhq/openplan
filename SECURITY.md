# Security

## Reporting a vulnerability

> [!IMPORTANT]
> **Not set yet.** The maintainer has still to choose the policy (#321):
>
> - **Where to report:** to be decided.
> - **Which versions get security fixes:** to be decided.
> - **How soon to expect an answer:** to be decided.

## The security model

What a production install relies on. The
[security architecture](docs/security-architecture.md) has the details, and
[architecture](docs/architecture.md) the system they protect.

- **Terraform code is untrusted.** A template is arbitrary code: providers,
  provisioners, `local-exec` and the `external` data source run anything.
  Every executor activity that touches a template runs in a gVisor sandbox of
  its own, with its own network namespace, memory, CPU and process limits, an
  environment built from scratch, and only the run's own cloud credentials;
  see "Runner Security" in
  [architecture](docs/architecture.md#runner-security). Only platform editors
  and up can register templates, which limits who can attack, not what an
  attack can do.
- **The executor holds no database URL and no encryption key.** It holds
  the artifact store's key and a Valkey user that can only append. Secrets
  reach a run sealed to a key the executor made for that run, so Temporal's
  history holds them only as ciphertext.
- **Temporal is inside the trust boundary.** openplan connects to it without
  TLS or authentication, and anything that reaches it can drive any run.
- **Dex signs people in, and OpenFGA decides what they may do.** The api
  speaks OIDC to the issuer it's configured with; every deployment openplan
  ships uses Dex, and other providers plug in as Dex connectors. openplan
  holds no password, and no role comes from a token. openplan never comes with
  an admin: whoever runs the server makes the first one.
- **Whoever runs the server is above every role.** Anyone who can run a
  program in the api's container, or who has its `POSTGRES_URL`, can
  [make themselves an admin](docs/operations.md#make-someone-an-admin). The
  audit trail records the new admin, not who ran the command. No route of the
  api does it.
- **One tenant.** Every install serves the built-in tenant `default`.
- **What openplan stores encrypted:** Environment entries (cloud credentials
  and other secrets), saved plans and their keys, the workload identity
  signing key, and the ID token behind each session. **What it never
  stores:** Terraform state, which stays in each template's own backend, and
  passwords, which Dex holds. `CREDENTIAL_ENCRYPTION_KEY` can't be changed
  once set: with another key the api won't start (#324).
- **Production mode** (`OPENPLAN_ENVIRONMENT=production`, which the Helm chart
  sets) requires HTTPS for openplan's public URL, Dex and the workload
  identity issuer, marks cookies `Secure`, and refuses to start with any key
  or password this repository's examples publish.

## What isn't protected yet

- **Egress.** A run's sandbox reaches whatever the executor reaches: Temporal,
  the api, Postgres, Valkey and the cloud metadata address. Block the metadata
  address outside openplan; "Runner Security" says how. The filter comes after
  1.0 (#504).
- **Temporal.** It has no access control yet (#246), and a template's code
  can reach it. From there, code can start, stop or take over any run, and
  have another stack's credentials sealed to a key it holds.
- **Forged run results.** Template code runs in the same sandbox as tofu, as
  the same user, so it can rewrite the counts and the change list a run
  reports.
- **A run's own credentials.** tofu needs them, so a template's author can use
  or copy the credentials of whoever runs it. On AWS,
  [workload identity](docs/workload-identity.md) narrows them to a short-lived
  token per command, and lets plan run under a role limited to reading.
- **Masking.** A run's log and its plan's change list mask the run's
  credential values only as they are now. A template that prints one encoded
  or in pieces gets past it, and so does a rotated credential's earlier value,
  which a plan shows where a resource still holds it. Everyone who can view
  the stack can read both (#444).
- **Disk.** The runs on one executor share its disk, so one that fills it
  fails the others, unless `EXECUTOR_WORKSPACE_MIB` gives each run's
  workspace a size of its own. It is off by default, because it holds the
  workspaces in memory.
- **Escaping gVisor.** Code that escapes lands as root in the executor
  container, which runs with `SYS_ADMIN` and no seccomp or AppArmor profile,
  and reaches every stack's run output through the executor's S3 key and
  Valkey user.
- **Template sync** clones a template's repository as the api's own user,
  outside any sandbox, with no size cap on the clone. A process of its own,
  limited in memory and time, parses the files and runs none of them. Whoever
  can push to a template's ref decides what its next sync records.
- **Concurrent changes to a stack's roles** can leave the stack with no
  owner, or a person with two roles on it (#244, #422). Platform role changes
  take turns.
- **Revocation.** An open live-log stream goes on for up to 20 seconds after
  access is revoked or the session ends. Nothing at Dex reaches openplan
  after sign-in: a person disabled there keeps their session until its
  bound, and their grants until someone revokes them.
- **Rate limiting.** No openplan endpoint has any (#39).
- **Self-approval.** Anyone who may approve a plan may approve their own.
- **Keys.** The credential encryption key can't be rotated (#324), and an
  encrypted value isn't bound to the column it was written to (#810).
- **The audit trail** has no reader but SQL (#327) and isn't append-only in
  the database itself. Besides access changes, approvals, discarded plans and
  deleted stacks it records only refusals.
- **TLS to Postgres and Valkey** isn't required. Postgres's default tries TLS
  without checking the certificate and falls back to plaintext; Valkey uses
  TLS only with a `rediss://` URL.
