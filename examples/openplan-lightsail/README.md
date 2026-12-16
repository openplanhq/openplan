# openplan on one Lightsail server (about $14 a month)

The cheapest production deployment of openplan on AWS, for one person or a
small team: a single Lightsail server runs all of openplan under Docker
Compose, with Caddy in front for HTTPS and a certificate from Let's Encrypt.
People sign in with GitHub. It runs one Terraform run at a time.

```
     Route 53: example.com ─────────► static IP     GitHub (sign-in, via Dex)
                                         │
  ┌──────────────────────────────────────┴──────────────────────────────────┐
  │ Lightsail, Ubuntu 24.04, 2 GB + 2 GB swap, 60 GB disk ($12/mo)          │
  │ firewall: 80 and 443 from anywhere, 22 from ssh_cidrs                   │
  │                                                                         │
  │  caddy :80 :443 ─┬─ /dex/*                        ─► dex                │
  │                  ├─ /v1/*, /healthz, /oidc/*      ─► api                │
  │                  └─ everything else               ─► web                │
  │                                                                         │
  │  backend network: postgres (openplan, dex, temporal), temporal, valkey, │
  │                   dex, api, web, caddy                                  │
  │  runs network:    executor ─► temporal, valkey only;                    │
  │                   a gVisor sandbox per run, to the internet             │
  └─────────────────────────────────────────────────────────────────────────┘
        daily snapshot of the whole disk, last seven kept
```

Two root modules:

- [`dns/`](dns): the Route 53 zone for your domain, and nothing else. It's
  apart from the server because the registrar has to point at it before the
  server can get a certificate.
- [`openplan/`](openplan): the server, its static IP and firewall, the DNS
  record, and the deploy: Terraform copies
  [`templates/compose.yaml`](openplan/templates/compose.yaml) and the files
  beside it to `/opt/openplan` over SSH, writes the generated secrets into
  `/opt/openplan/.env`, runs `docker compose up -d`, and waits until openplan
  answers on `https://<host>/healthz`. It runs openplan v0.5.0.

## Cost

Per month, roughly; the same in every region Lightsail offers, though Mumbai
and Sydney include less traffic:

| | $ |
|---|---|
| Lightsail 2 GB plan: 2 vCPUs, 60 GB disk, 3 TB of traffic, the public IPv4 address | 12 |
| Route 53 zone | 0.50 |
| Automatic snapshots (incremental, $0.05 per GB) | ~1 |
| S3 for Terraform state | ~0 |
| **Total** | **~14** |

The static IP is free while it's attached to the server.

What the price gives up, compared with a load balancer, ECS or EKS, and
RDS (about $100 a month at the smallest sizes):

- **One run at a time.** The executor takes one run, and others queue. Each
  run's Terraform gets `executor_sandbox_memory` MiB (1280 by default; the
  AWS provider alone takes about 600).
- **Postgres is a container on the server's disk**, not RDS. Its backup is
  the daily snapshot of the whole disk, so up to a day of changes can be
  lost.
- **One server.** If it's down, openplan is down. A redeploy restarts only
  the containers whose settings changed.

## Before you start

- **A bucket for Terraform state**, in any region: an existing one, or a new
  one from the S3 console, with its defaults (public access blocked,
  encrypted) and Bucket Versioning turned on. Keep it versioned: its old
  versions are the backup of the encryption keys in the state.
- **An AWS access key** that can manage Lightsail and Route 53 and read and
  write the state bucket. An IAM user with `AdministratorAccess` in an
  account kept for this is the simple choice.
- **A domain.** `dns/` creates a Route 53 zone for it, and you point the
  registrar at that zone.
- **A GitHub OAuth App** that people sign in through. Create it under your
  account's (or organization's) Settings → Developer settings → OAuth Apps,
  with:
  - Homepage URL: `https://<domain>`
  - Authorization callback URL: `https://<domain>/dex/callback`

  `<domain>` is the `domain_name` you give `openplan` below, or
  `<subdomain>.<domain_name>` if you set `subdomain`.

  Note its client ID, and generate a client secret.
- **The first administrator's numeric GitHub user ID**, not the login:
  `curl -s https://api.github.com/users/<login>` shows it as `id`. openplan's
  root grant is seeded for that user signed in through GitHub.

## Deploy from openplan

The modules are openplan templates, so a local openplan (the Compose stack
in the repository's README) can stand up the production one.

**1. Register the templates.** Register two templates from
`https://github.com/openplanhq/openplan`, at the revision to deploy, with
these root paths:

- `examples/openplan-lightsail/dns`
- `examples/openplan-lightsail/openplan`

**2. Create a stack**, say `prod`, and set these credentials on the stack,
not on an installed template:

| Credential | Sensitive | Value |
|---|---|---|
| `AWS_ACCESS_KEY_ID` | yes | the access key above |
| `AWS_SECRET_ACCESS_KEY` | yes | its secret |
| `TF_CLI_ARGS_init` | no | `-backend-config=bucket=<state bucket> -backend-config=region=<its region>` |
| `TF_VAR_github_client_secret` | yes | the OAuth App's client secret |

A backend can't read variables, so the state bucket comes through
`TF_CLI_ARGS_init`. openplan gives every installed template its own
workspace, so one bucket holds every stack's state.

**3. Install `dns`** and set `domain_name` to your domain, such as
`example.com`. Plan and apply. The apply log ends with `name_servers`: four
Route 53 name servers.

**4. Point the domain at Route 53.** For a domain registered at GoDaddy:
Domain Portfolio → the domain → DNS → Nameservers → Change nameservers →
"I'll use my own nameservers", and enter the four `name_servers`.

> [!WARNING]
> Once the name servers change, Route 53 answers for the whole domain and
> GoDaddy's DNS records stop working. Copy every record you still need (a
> website, MX and TXT records for email) into the new Route 53 zone first. To
> leave the domain at GoDaddy instead, use a subdomain such as
> `aws.example.com` as `domain_name`, and add the four name servers as `NS`
> records for `aws` in GoDaddy's DNS. If DNSSEC is on at GoDaddy, turn it off
> before changing name servers.

Wait until the delegation is visible, which can take from minutes to a day:

```bash
dig +short NS example.com
```

It must list the Route 53 name servers before step 5: Caddy gets its
certificate by answering Let's Encrypt at the server's name, so the name has
to resolve.

**5. Install `openplan`** on the same stack, and set its variables:

| Variable | Value |
|---|---|
| `domain_name` | as for dns |
| `github_client_id` | the OAuth App's client ID |
| `github_orgs` | the organizations whose members may sign in, such as `["openplanhq"]`. `[]` lets any GitHub account sign in; it sees nothing until someone grants it access |
| `root_github_user_id` | the first administrator's numeric GitHub ID |
| `region` | the region nearest you, such as `ap-south-1` (Mumbai) or `eu-central-1`; `us-east-1` by default |

Optional ones: `subdomain` (empty by default, which serves openplan at
`domain_name` itself; `openplan` serves it at `openplan.<domain_name>`),
`ssh_cidrs`, `snapshot_time` (the UTC hour of the daily
snapshot, `20:00` by default), `openplan_version`, `bundle_id`,
`executor_sandbox_memory` and `terraform_timeout`.

Plan and apply. The apply takes ten minutes or so: the server boots and
installs Docker, pulls the images, Temporal sets up its schema, and Caddy
gets a certificate. The apply waits for all of it, and if openplan doesn't
come up within 15 minutes, it fails with `docker compose ps` and the last
logs of each service.

**6. Sign in** at the `url` output with GitHub, as the
`root_github_user_id` user.

## Deploy from a shell

The same modules, applied with Terraform or OpenTofu 1.10+ (for S3 state
locking without DynamoDB) and AWS credentials in the environment:

```bash
cd dns
terraform init -backend-config=bucket=<state bucket> -backend-config=region=<its region>
terraform apply -var domain_name=example.com
```

Point the domain at the `name_servers` (step 4 above), then:

```bash
cd ../openplan
terraform init -backend-config=bucket=<state bucket> -backend-config=region=<its region>
export TF_VAR_github_client_secret=<client secret>
terraform apply -var domain_name=example.com \
  -var github_client_id=<client ID> -var 'github_orgs=["<org>"]' \
  -var root_github_user_id=<numeric ID>
```

## Running it

**A shell on the server:** the Lightsail console's "Connect using SSH",
which works whatever `ssh_cidrs` says, or from a shell that has the state:

```bash
terraform output -raw ssh_private_key > openplan.key && chmod 600 openplan.key
```

```bash
ssh -i openplan.key ubuntu@<ip_address>
```

openplan is in `/opt/openplan`, and Docker Compose runs it:

```bash
cd /opt/openplan && sudo docker compose ps
```

```bash
sudo docker compose logs -f --tail 100 api executor
```

Change it through Terraform, not by editing those files: the next apply
that changes anything copies them again.

**Upgrading openplan:** set `openplan_version` to the new release and apply.
Only the api, executor and web containers restart; the api migrates the
database as it starts. Read the release notes first: `compose.yaml` passes
the settings v0.5.0 reads, and a release can rename one (v0.5.0 renamed
`DATABASE_URL` to `POSTGRES_URL`, among others), and then the api or the
executor refuses to start. Restarting the executor fails a run in flight, so
upgrade when nothing is running.

**A bigger server:** Lightsail can't resize a server in place, so a new
`bundle_id` shows in the plan as a replacement, and the new server starts
empty: every database and every run's history are lost. Don't apply that
unless you mean to start over. Keeping your data through a resize is a job
for the Lightsail console: create a server of the bigger plan from a
snapshot, and move the static IP to it. Terraform doesn't manage that
server, so later deploys need it imported in place of the old one, under the
same name.

**Restoring a snapshot** works the same way: the Lightsail console creates a
new server from it, and the static IP moves over in a click.

**Tearing it down:** destroy `openplan`, then `dns`. Lightsail deletes a
server's automatic snapshots with it, so take a manual snapshot first if you
want to keep one.

## Security notes

The Terraform openplan runs is untrusted, so the executor is treated as
hostile:

- **No AWS credentials on the server.** A Lightsail server has no IAM role,
  so a run finds none in the instance metadata.
- **The executor's network reach.** The executor is on a network of its own
  with Temporal and Valkey alone, so it can't reach Postgres, Dex, the api
  or Caddy. Each run's Terraform is in a gVisor sandbox inside it. They all
  share the one server, though: a sandbox escape that got past the
  container too would have everything on it.
- **Sign-in is GitHub only.** Dex has no local passwords, and with
  `github_orgs` set, only members of those organizations get through.
  openplan's subject is GitHub's numeric user ID, which a renamed or
  re-registered login can't take over.
- **SSH takes the key Terraform generated** and no password. Port 22 is open
  to `ssh_cidrs`, anywhere by default. If your address is fixed, narrow it to
  that, as `["<your address>/32"]`: Terraform deploys from wherever it runs,
  so that address has to be in the list.
- **Secrets** (the database passwords, the encryption keys, the SSH key) are
  generated by Terraform and kept in its state, so whoever can read the state
  bucket can read them. Run from openplan, that includes the stack's AWS
  credentials. On the server they're in `/opt/openplan/.env`, readable by
  root only.
- **The credential encryption key** is in that state too. Losing it makes
  every credential stored in openplan unreadable, and replacing
  `random_id.credential_key` does exactly that. Keep the state bucket
  versioned.

## Known gaps

- **Not yet applied to a live account.** The modules pass `tofu validate`
  and the tests in `openplan/tests`, against mocked providers. The Compose
  stack itself ran in production mode on a local Docker host, with Caddy's
  internal CA in place of Let's Encrypt: Temporal, Dex, the api and the UI
  came up, `/healthz` answered through Caddy, sign-in sent the browser to
  GitHub with the right callback, and the executor's network reached only
  Temporal and Valkey. The executor itself needs cgroup v2, which that host
  lacked and Ubuntu 24.04 has. Still unverified: the Lightsail plan and image
  names (`small_3_1` in Mumbai, `small_3_2` in Sydney, `small_3_0` elsewhere,
  and `ubuntu_24_04`; `aws lightsail get-bundles` and `get-blueprints` list
  the current ones, and `bundle_id` overrides the plan) and the Let's Encrypt
  certificate. `small_3_0` is confirmed wrong in Mumbai.
- **Temporal is unauthenticated** on 7233, and the executor can reach it,
  exactly as under docker compose. Temporal mTLS isn't wired up yet.
- **Temporal's `auto-setup` image** migrates its schema on boot. A larger
  install runs `temporalio/server` and migrates with
  `temporalio/admin-tools`.
- **Backups stay in the server's region**, and are deleted with the server.
- **Artifacts are on the server's disk** (openplan's filesystem store), not
  in S3: S3 would need a static access key on the server.
