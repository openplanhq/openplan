![openplan: a self-hosted, open-source alternative to Terraform Cloud](brand/banner/openplan-readme-banner.svg)

[![CI](https://github.com/openplanhq/openplan/actions/workflows/ci.yml/badge.svg)](https://github.com/openplanhq/openplan/actions/workflows/ci.yml)
[![Authorization differential test](https://github.com/openplanhq/openplan/actions/workflows/differential.yml/badge.svg)](https://github.com/openplanhq/openplan/actions/workflows/differential.yml)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache%202.0-blue.svg)](LICENSE)
[![Go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![React](https://img.shields.io/badge/react-19-61DAFB?logo=react&logoColor=black)](web/package.json)

![The stacks list](docs/ss/stacks-list.png)


## Features

- **Template Registry** - Point openplan at a Git repository and a revision. That
  becomes a reusable template anyone on the platform can install.
- **Stacks** - A stack groups the templates that make up one environment
  or one service, each with its own configuration.
- **Variable Management** - Vars are parsed on template registration and saved on template installation. 
- **Plan, apply and destroy from the browser** - Runs are durably orchestrated on
  Temporal, so a plan or apply survives a restart rather than being lost halfway.
- **RBAC** - Grant people access to the stacks they need, rather than to everything.
- **Environment** - Configure environment at stack level or template level.
- **Sign in with SSO** - openplan signs in through [Dex](https://dexidp.io), its
  identity provider in every deployment. A corporate IdP, GitHub, or LDAP plugs
  in as a Dex connector, and the local stack ships Dex preconfigured, so there
  is nothing to wire up to try it.

## Screenshots

**What needs attention** Plans waiting for approval and destroys that failed,
across every stack you can see.

![Plans waiting for approval](docs/ss/attention.png)

**Templates and runs** - The templates a stack is built from, the plan and apply
controls, and the run history, all on one screen.

![A stack's templates and runs](docs/ss/stack-template-and-runs.png)

**Runs and logs** - Every run keeps its status, its timings, and the full `init`,
`plan` and `workspace` output.

![A completed apply run with its logs](docs/ss/run-logs.png)

**Variables.** The input variables openplan inferred from the module, editable
per stack.

![A template's input variables](docs/ss/variables.png)

**Credentials.** Cloud credentials and other environment variables are
injected only while Terraform runs. Secrets are write-only; a value marked
not sensitive, such as a region, can be read back. On AWS, runs can use
[workload identity](docs/workload-identity.md) instead of a static key: a
short-lived token per command, and for plan, a role limited to reading.

![A stack's environment credentials](docs/ss/environment-credentials.png)

**Access.** Grant people a role on the stacks they need, not on everything.

![The stack access tab, showing grants and role assignment](docs/ss/stack-access.png)

**Settings.** The revision a template runs, where you change it, and Destroy,
which plans the removal of everything the template manages.

![A template's settings](docs/ss/run-history-and-destroy.png)

## Running it locally

Requires Docker. No Go or Node toolchain.

### Without a checkout

Download three files and run one command:

```bash
url=https://github.com/openplanhq/openplan/releases/latest/download
curl -LO $url/docker-compose.release.yaml
curl -LO $url/dex.yaml
curl -LO $url/init-databases.sh
docker compose -f docker-compose.release.yaml up -d
```

Keep the three files in the same directory. It takes a minute or two.

Every password and key in the stack defaults to a published throwaway. To
keep the install, put fresh ones in a `.env` beside the three files before
the first run; the compose file's header has a command that writes it.

Every release carries its own copy of these three files, pinned to that release.
`latest` gets the newest one; for another, use
`releases/download/<version>` in place of `releases/latest/download`.

**Then open http://localhost:5173** and sign in as
`admin@openplan.local` / `admin-local-only`.

**Make yourself an admin.** openplan never comes with one. On the page you get,
open "I run the server openplan is on", paste the Docker Compose line into a
terminal, and reload the page. (v0.5.0, the latest release for now, has no such
page: `admin@openplan.local` can do everything there from the start.)

This account's password is public. Before anyone else can reach the install,
replace it with your own sign-in,
[in this order](docs/deployment.md#connecting-dex-to-your-identity-provider).

### From a checkout

To run the latest development version, or to work on openplan itself:

```bash
git clone https://github.com/openplanhq/openplan.git
cd openplan
cp .env.example .env
OPENPLAN_PULL_POLICY=build docker compose up -d --wait
```

It builds openplan from the checkout, which takes a few minutes the first time
and needs Docker's buildx 0.17 or later (`docker buildx version`).

**Then open http://localhost:5173** and sign in as
`admin@openplan.local` / `admin-local-only`. Make that account an admin, and
reload the page:

```bash
docker compose -p openplan-compose exec api openplan-api make-admin CiQ3YzRiMmYwZS0zZDFhLTRlOGItOWY2Yy0yYTVkOGUxYjBjNDcSBWxvY2Fs
```

(The line on the page you get is for an install without a checkout.)

> [!IMPORTANT]
> Use `localhost`, not `127.0.0.1` when you open the UI or sign in. Only
> `localhost` is registered as a valid sign-in origin, so `127.0.0.1` fails with
> an invalid `redirect_uri`.

### Pinning a version

With `OPENPLAN_PULL_POLICY=build`, a checkout runs its own code, so an edit is
never shadowed by a published image. Without it, `docker compose up` runs the
images that are here already, or pulls the latest release, or the version
`.env` names:

```bash
OPENPLAN_IMAGE_TAG=0.6.0
```

The compose file and the images have to be of one version: check out the
version you pin (`git checkout v0.6.0`). An older api can want a setting the
newer file no longer has, as v0.5.0 and earlier do.

### Try it with the demo templates

[`openplanhq/demo-templates`](https://github.com/openplanhq/demo-templates)
holds small Terraform modules that need **no cloud credentials**. They use
only the built-in `terraform_data` resource and the `random`, `tls` and `local`
providers. Register one, install it into a stack, and a real plan and apply will
run end to end without an AWS account.

### Stopping it

```bash
docker compose down
```

### Starting over

To wipe everything and begin from a clean slate:

```bash
docker compose down -v
OPENPLAN_PULL_POLICY=build docker compose up -d --wait
```

Nobody is an admin after that: run the line above again once you have signed in.

### Optional extras

```bash
OPENPLAN_PULL_POLICY=build docker compose --profile s3 up -d      # MinIO, for S3-backed artifacts
OPENPLAN_PULL_POLICY=build docker compose --profile debug up -d   # Temporal UI on http://localhost:8080
```

### Upgrading

> [!IMPORTANT]
> **From v0.5.0 or earlier?** openplan has no root role any more, and nobody who
> was root becomes an admin by upgrading. While the old version is still
> running, sign in as root (`admin@openplan.local`, unless you changed it), open
> Access and give your own sign-in the admin role. Then delete
> `OPENPLAN_ROOT_SUBJECT` from `.env`, if it is there. The
> [runbook](docs/operations.md#from-v050-or-earlier-root-is-gone) has every step.

Upgrade in place, on the same volumes. Stacks, runs, credentials, roles and
sessions carry over: the api migrates the database when it starts, and a run
waiting for approval carries on under the new release. A plan or apply running
on an executor that is replaced fails, so upgrade with nothing running; the
[runbook](docs/operations.md#upgrading) says what an upgrade does.

Without a checkout, download the new release's three files over the old ones,
with the new version in the URLs, and start again. Your `.env` beside them is
left as it is; if you changed a password or key in the compose file itself,
move it to `.env` first, or the new file puts the published one back:

```bash
docker compose -f docker-compose.release.yaml up -d
```

From a checkout, pull and build again:

```bash
git pull
OPENPLAN_PULL_POLICY=build docker compose up -d --wait
```

Upgrade one release at a time: each release is written to read the state the
one before it left.

> [!NOTE]
> **On v0.3.0 or earlier?** Run `docker compose down -v` before starting the
> new release. Releases up to v0.3.0 could change state without migrating it,
> so a preserved volume can hold state the new code cannot read.

## Documentation

- [Local development](docs/development.md)
- [Running openplan for a team](docs/deployment.md)
- [Install on Kubernetes with Helm](deploy/helm/openplan/README.md)
- [Architecture and product model](docs/architecture.md)
- [Apply run sequence](docs/apply-run-sequence.md)
- [Operations runbook](docs/operations.md)
- [Authentication and authorization](docs/authentication.md)
- [Security architecture](docs/security-architecture.md)
- [Security model and what isn't protected yet](SECURITY.md)
- [API reference](docs/openapi.yaml)
- [Postman collection](postman/export/openplan-api.postman_collection.json), generated from the API reference: import it with its [environment](postman/export/openplan-local.postman_environment.json)

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). `make lint` and `go test ./...` from the
repository root, `npm run build` from `web/`, and `npm run build`
from `site/`. CI runs all of them.

## License

[Apache 2.0](LICENSE).
