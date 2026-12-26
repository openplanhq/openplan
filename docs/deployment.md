# Running openplan for a team

What holds for any install that serves more people than the one at the
keyboard: what openplan runs on, what must stay private, connecting Dex to
your identity provider, and the release compose file beyond one laptop.

- **On Kubernetes**, the chart's [README](../deploy/helm/openplan/README.md) is
  the install guide. The chart runs openplan in production mode.
- **Every setting** the api and the executor read is in
  [`.env.example`](../.env.example), with its default and which process reads
  it. The chart's values are in its README.
- **When something goes wrong**, see the [operations runbook](operations.md).

## What it runs on

- **OpenTofu 1.12.5.** Every plan, apply and destroy runs the `tofu` binary
  built into the executor image (`OPENTOFU_VERSION` in `Dockerfile.executor`).
  No setting picks another version, or Terraform's own binary.
- **Self-hosted Temporal.** The api and the executor connect to it with an
  address and a namespace and nothing else: no TLS and no credentials
  (`internal/temporal/client.go`). Temporal Cloud requires both, so it can't
  be used yet (#301, after 1.0). The Compose files run
  `temporalio/auto-setup:1.28.1` on the shared Postgres.
- **Dex**, as the identity provider of every install (below).
- **Postgres** for openplan's data, which the api migrates when it starts;
  **Valkey** for running commands' live output, in memory only; and an
  **artifact store** for logs and saved plans: S3, or a directory the api and
  every executor share.
- **Sizing** per run waits on the executor load test (#776); until then, use
  the chart README's "Sizing the executor".

## What must never be reachable from outside

Two things face people: the web server, which serves the UI and proxies
`/v1`, `/healthz` and `/oidc/` to the api, and Dex's issuer, which the browser
signs in through. A cloud also fetches the workload identity documents under
`/oidc/.well-known/` there, unless you publish them elsewhere
([workload-identity.md](workload-identity.md)). Nothing else should be
reachable from outside openplan's own network:

| What | Why |
| --- | --- |
| Postgres | It holds everything: stacks, runs, grants (OpenFGA's tables), sessions and the encrypted credentials. |
| Temporal | openplan's clients present no credentials, so the frontend can't require any: whoever reaches it can drive any run ([SECURITY.md](../SECURITY.md)). |
| Valkey | It carries every running command's output. The api's user reads every stream. |
| The api's own port, 8081 | The browser reaches the api only through the web server, behind whatever TLS and headers sit in front of it. `/readyz` isn't proxied: its body says which dependency is down, and only probes need it. |
| The executor | It serves nothing beyond its own sandboxes' bridge: it connects out to Temporal, Valkey and the artifact store. It also runs every template's code, and a run's network isn't filtered yet (#504), so a template reaches whatever the executor's network reaches: see "What isn't protected yet" in [SECURITY.md](../SECURITY.md). |

How each install keeps them private:

- **Helm.** The api's Service is `ClusterIP`, and the Ingress sends every path
  to the web server. Postgres, Temporal and Valkey are yours to keep off any
  public address.
- **The release compose file** publishes two ports, on every interface of the
  host: 5173 (the web server) and 5556 (Dex). Postgres, Temporal, Valkey, the
  api and the executors are on the Compose network only.
- **The repository's `docker-compose.yaml`** is for development. It publishes
  Postgres (55432), Temporal (7233), the api (8081) and Dex (5556) on every
  interface, and more with its profiles. Don't run it on a machine other
  people can reach.

## Connecting Dex to your identity provider

openplan signs in only through Dex. Any other provider, an OIDC or SAML one,
GitHub or LDAP, is a Dex connector ([authentication.md](authentication.md)).
openplan reads no connector setting, so connecting one changes Dex's config
and nothing else.

| Install | Dex's config |
| --- | --- |
| Release compose | `dex.yaml` beside `docker-compose.release.yaml` (`deploy/release/dex.yaml` in the repository) |
| `docker-compose.yaml` | `deploy/dex/config.yaml` |
| Helm | Yours: the chart doesn't install Dex. The Docker Desktop setup's is in `deploy/docker-desktop/dependencies.yaml`. |

**Add the connector** under `connectors:`, as
[Dex's connector docs](https://dexidp.io/docs/connectors/) describe for its
type. The provider's side calls Dex back at `<issuer>/callback`.

**Leave openplan's part as it is.** The `issuer` must equal
`OIDC_ISSUER_URL` byte for byte: the api compares the two, and fetches Dex's
discovery document from that URL when it starts, so it must resolve from the
api as it does from a browser. The `staticClients` entry registers openplan:
`id` is `OIDC_CLIENT_ID`, `secretEnv` names the variable holding
`OIDC_CLIENT_SECRET`, and the one redirect URI is
`<OPENPLAN_PUBLIC_URL>/v1/auth/callback`.

**Choose each connector's `id` once.** The `sub` Dex issues is
`base64url(protobuf{user_id, connector_id})`, and openplan gives roles to the
`sub`. Renaming a connector gives everyone who signs in
through it a new `sub`, with none of their grants.

**Replace the shipped accounts with your own sign-in, in this order.** Each
shipped config has two `staticPasswords` users with published passwords,
`admin@openplan.local` / `admin-local-only` and `member@openplan.local` /
`member-local-only`. Anyone who reaches Dex can sign in as them.

1. **Make your own sign-in an admin.** Sign in through the connector and run
   the line on the page you get
   ([Make someone an admin](operations.md#make-someone-an-admin)). In v0.5.0 and
   earlier, which have no such line, the shipped account gives you the role on
   Access.
2. **Take every role from the shipped account:** admin, if you made it one, on
   openplan's Access page, and its role on each stack's Access page. It owns the
   stacks it created, so make your own sign-in an owner of those first. Removing
   the account alone isn't enough: its roles stay, and the next release's
   `dex.yaml` brings the account back, with its published password.
3. **Remove both accounts** from Dex's config, or give them hashes of passwords
   of your own, and restart Dex. With no password users left,
   `enablePasswordDB: false` turns Dex's password form off.

## Docker Compose for a team

The release compose file is the README's install without a checkout: three
files and one command, on one Docker host. As shipped it is an evaluation
stack for a browser on the same machine.

**Its passwords and keys come from a `.env`** beside the three files (#899).
Without one, every one of them is a value published in this repository.
Write it before the first `up`, with a fresh value for each:

```sh
[ -e .env ] || for name in CREDENTIAL_ENCRYPTION_KEY SESSION_ENCRYPTION_KEY \
    OIDC_CLIENT_SECRET OPENPLAN_DB_PASSWORD DEX_DB_PASSWORD \
    TEMPORAL_DB_PASSWORD VALKEY_API_PASSWORD VALKEY_EXECUTOR_PASSWORD; do
  echo "$name=$(openssl rand -hex 32)"
done > .env
```

Keep that file with the install. It holds the only copy of the encryption
keys, and it is the one file a new release's download leaves alone. A
different `CREDENTIAL_ENCRYPTION_KEY` stops the api from starting and leaves
every stored credential unreadable (see
[Rotating secrets](operations.md#rotating-secrets)). The database passwords
take effect when the Postgres volume is created; on an existing volume,
change the role's password in Postgres too.

**Everything else is written into the compose file and `dex.yaml`.** A
release download replaces both, so a change to either has to be made again
after each upgrade.

| Setting | As shipped | For a team |
| --- | --- | --- |
| `OPENPLAN_ENVIRONMENT` | `development` | `production`, which refuses plain HTTP URLs and every published key and password, marks cookies `Secure`, and logs JSON |
| `OPENPLAN_PUBLIC_URL` | `http://localhost:5173` | The HTTPS address people open. Dex's redirect URI in `dex.yaml` follows it. |
| `OIDC_ISSUER_URL` | `http://dex.localhost:5556/dex` | Dex's HTTPS issuer, the same string as `issuer` in `dex.yaml` |
| `OPENPLAN_FIRST_ADMIN_IDS` | Empty: nobody is an admin | Empty. Make your own sign-in an admin (above) |
| `GITHUB_APP_ID`, `GITHUB_APP_PRIVATE_KEY` | Not set, so only public repositories | A GitHub App, for private ones (`.env.example`) |
| `staticPasswords` in `dex.yaml` | Two users with published passwords | Removed, with a connector instead (above) |

As shipped, only a browser on the host itself can sign in: everywhere else
`dex.localhost` resolves to the browser's own machine.

**TLS goes in front of both published ports**, 5173 and 5556, since
production mode refuses HTTP URLs. The web server sends no
`Strict-Transport-Security` of its own, because it serves plain HTTP; send it
from whatever terminates TLS. The api fetches Dex's discovery document over
HTTPS when it starts, so it must trust Dex's certificate. Its image trusts
the public certificate authorities, and Go also reads certificates from the
directory `SSL_CERT_DIR` names, which is how the chart's
`api.trustedCASecret` adds an internal one.

**It stays on one host.** The api and both executors share the `artifacts`
volume as their artifact store.
