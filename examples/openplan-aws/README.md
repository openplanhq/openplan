# openplan on AWS (ECS on EC2)

A production deployment of openplan on AWS, sized to cost as little as ECS
allows: one EC2 instance runs every container, Postgres is the smallest RDS,
and egress goes through a NAT instance instead of a NAT gateway. People sign
in with GitHub. The gaps that remain are listed at the end.

```
          Route 53: openplan.example.com        GitHub (sign-in, via Dex)
                           │
                ALB (ACM certificate, :443)
       /dex/*  ────────────┼──────── /v1/*, /healthz, /oidc/*    /* (default)
          │                │                    │                     │
  ┌───────┴────────────────┴────────────────────┴─────────────────────┴──┐
  │ one EC2 instance (t4g.large), private subnet                         │
  │                                                                      │
  │  control task (awsvpc)                       executor task (awsvpc)  │
  │  db-init, valkey, temporal,  ◄── 7233, 6379 ── gVisor sandbox per    │
  │  dex, api, web on 127.0.0.1                    run; no other ingress │
  └──────────┬───────────────────────────────────────────────┬───────────┘
             │                                               │
      RDS Postgres 16 (db.t4g.micro)          NAT instance (t4g.nano) → internet
      openplan, dex, temporal databases
```

Three root modules:

- [`state/`](state): an S3 bucket for Terraform state (versioned, encrypted,
  TLS only), and `backend.hcl` pointing at it. Only needed if you don't
  already have a bucket for state.
- [`network/`](network): VPC across two AZs, public and private subnets, the
  NAT instance, and the Route 53 zone.
- [`op-ecs/`](op-ecs): the certificate, ALB, RDS, the artifacts bucket, the
  ECS cluster and its instance, and the two tasks. It runs openplan v0.5.0.

op-ecs finds what network/ made by its tags, not by reading its state, so
the two need not share anything but `name`, `region` and `domain_name`.

## Before you start

- **A bucket for Terraform state**, in any region. An existing one is fine;
  otherwise create one with `state/` (see "Deploy from a shell", step 1).
- **An AWS access key** that can create everything above: EC2, VPC, ELB, ACM,
  Route 53, RDS, ECS, Cloud Map, IAM, SSM, S3 and CloudWatch Logs. An IAM
  user with `AdministratorAccess` in a dedicated account is the simple
  choice.
- **A domain.** network/ creates a Route 53 zone for it, and you point the
  registrar at that zone.
- **A GitHub OAuth App** that people sign in through. Create it under your
  organization's Settings → Developer settings → OAuth Apps (or your
  account's), with:
  - Homepage URL: `https://openplan.<domain>`
  - Authorization callback URL: `https://openplan.<domain>/dex/callback`

  Note its client ID, and generate a client secret. If the organization
  restricts OAuth App access, an owner must approve the app for it, or
  members can't sign in.
- **The first administrator's numeric GitHub user ID**, not the login:
  `curl -s https://api.github.com/users/<login>` shows it as `id`. openplan's
  root grant is seeded for that user signed in through GitHub; they grant
  everyone else access.

## Deploy from openplan

The modules are openplan templates, so a local openplan (the Compose stack
in the repository's README) can stand up the production one.

**1. Register the templates.** Register two templates from
`https://github.com/openplanhq/openplan`, at the revision to deploy, with
these root paths:

- `examples/openplan-aws/network`
- `examples/openplan-aws/op-ecs`

**2. Create a stack**, say `aws-prod`, and set these credentials on the
stack, not on an installed template:

| Credential | Sensitive | Value |
|---|---|---|
| `AWS_ACCESS_KEY_ID` | yes | the access key above |
| `AWS_SECRET_ACCESS_KEY` | yes | its secret |
| `TF_CLI_ARGS_init` | no | `-backend-config=bucket=<state bucket> -backend-config=region=<its region>` |
| `TF_VAR_github_client_secret` | yes | the OAuth App's client secret |

A backend can't read variables, so the state bucket comes through
`TF_CLI_ARGS_init`. openplan gives every installed template its own
workspace, so one bucket holds every stack's state.

**3. Install `network`** and set its variables:

| Variable | Value |
|---|---|
| `region` | where openplan runs, such as `us-east-1` (the default) |
| `domain_name` | your domain, such as `example.com` |

Plan and apply. The apply log ends with `name_servers`: four Route 53 name
servers.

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

It must list the Route 53 name servers before step 5: op-ecs's certificate
validates through this zone, and its apply waits for that.

**5. Install `op-ecs`** on the same stack, and set its variables:

| Variable | Value |
|---|---|
| `region` | as for network |
| `domain_name` | as for network |
| `github_client_id` | the OAuth App's client ID |
| `github_orgs` | the organizations whose members may sign in, such as `["openplanhq"]`. `[]` lets any GitHub account sign in; it sees nothing until someone grants it access |
| `root_github_user_id` | the first administrator's numeric GitHub ID |

Optional ones: `subdomain` (default `openplan`; `""` serves openplan at the
domain itself), `openplan_version` (default `v0.5.0`), `instance_type`,
`db_instance_class`, `executor_max_sessions`, and `github_app_id` with the
sensitive credential `TF_VAR_github_app_private_key_base64` (the App's PEM
key, `base64 -w0 key.pem`) for private template repositories.

Plan and apply. RDS takes about ten minutes to create, and Temporal applies
its schema on first boot, so the control task takes a few more minutes to
go healthy after the apply ends.

**6. Sign in** at the `url` output with GitHub, as the
`root_github_user_id` user.

## Deploy from a shell

The same modules, applied with Terraform or OpenTofu 1.10+ (1.10 for S3
state locking without DynamoDB) and AWS credentials in the environment.
`TF_VAR_github_client_secret` carries the OAuth App's secret here too.

1. Create the state bucket, unless you have one. This module's backend is the
   bucket it creates, so the first apply runs on local state, under a
   temporary override:

   ```bash
   cd state
   printf 'terraform {\n  backend "local" {}\n}\n' > backend_override.tf
   terraform init
   terraform apply
   ```

   That writes `../backend.hcl`. Now delete the override and move this
   module's state into the bucket:

   ```bash
   rm backend_override.tf
   terraform init -migrate-state -backend-config=../backend.hcl
   rm terraform.tfstate terraform.tfstate.backup
   ```

   Answer `yes` when it asks to copy the existing state. With a bucket of
   your own, write `backend.hcl` by hand:

   ```hcl
   bucket = "<state bucket>"
   region = "<its region>"
   ```

2. Create the network and the zone, then point the domain at it (step 4
   above):

   ```bash
   cd ../network
   terraform init -backend-config=../backend.hcl
   terraform apply -var domain_name=example.com
   ```

3. Deploy openplan:

   ```bash
   cd ../op-ecs
   terraform init -backend-config=../backend.hcl
   terraform apply -var domain_name=example.com \
     -var github_client_id=<client ID> -var 'github_orgs=["<org>"]' \
     -var root_github_user_id=<numeric ID>
   ```

## Upgrading openplan

Set `openplan_version` to the new release and apply. Read the release notes
first: a release can rename a setting the task definitions pass (v0.5.0
renamed `DATABASE_URL` to `POSTGRES_URL`, among others), and the api or the
executor then refuses to start. Upgrade one release at a time.

The control task is replaced, not rolled, so the UI is down while the new
one starts and the api migrates the database. Replacing the executor fails
the runs in flight on it, so upgrade when nothing is running.

## Tearing it down

The database and the artifacts bucket are protected: RDS has deletion
protection and leaves a final snapshot, and the bucket isn't emptied. To
delete everything, data included, set `allow_destroy = true` on op-ecs and
apply, then destroy op-ecs, then network.

## Why everything is on EC2

The executor starts a gVisor sandbox for every run. That needs `SYS_ADMIN`,
`NET_ADMIN` and five other capabilities, `no-new-privileges`, seccomp off,
`net.ipv4.ip_forward=1` and an exec mount for the run's workspace. Fargate
allows adding only `SYS_PTRACE` and supports neither security options nor
that sysctl, so the executor can't run there. Once one instance has to exist
for it, putting the control plane on it too is cheaper than paying Fargate
for it as well, and much cheaper than EKS, whose control plane alone is
about $73 a month.

Two tasks rather than one ECS service per component: an awsvpc task takes an
ENI, and t4g instances have three, one of them the instance's own. The control
task's containers share a network namespace, so they find each other on
127.0.0.1 the way they find each other by name under docker compose. The
executor gets its own ENI and security group, which is how it's kept away from
RDS, Dex and the api.

## Cost

us-east-1, on-demand, per month, roughly:

| | $ |
|---|---|
| EC2 t4g.large + 40 GB gp3 | ~52 |
| ALB (hours, ~1 LCU, two public IPv4s) | ~25 |
| RDS db.t4g.micro + 20 GB gp3, 7 days of backups | ~14 |
| NAT instance t4g.nano + public IPv4 | ~7 |
| Route 53 zones, CloudWatch logs, SSM, S3 | ~3 |
| **Total** | **~100** |

A one-year Compute Savings Plan takes about a third off the EC2 line, and
the RDS reserved price about the same off RDS.

## Security notes

The Terraform openplan runs is untrusted, so the executor is treated as
hostile:

- **No AWS credentials reach a run.** IMDS requires tokens with a hop limit of
  1, and `ECS_AWSVPC_BLOCK_IMDS=true` blocks it for every awsvpc task, so the
  instance role is out of reach. Neither task has a task role.
- **The executor's network reach.** It accepts no inbound connections. Inside
  the VPC it can reach only Temporal (7233) and Valkey (6379) in the control
  task. RDS admits only the control task.
- **Sign-in is GitHub only.** Dex has no local passwords, and with
  `github_orgs` set, only members of those organizations get through.
  openplan's subject is GitHub's numeric user ID, which a renamed or
  re-registered login can't take over.
- **Secrets** are generated by Terraform, kept in SSM Parameter Store, and
  injected by the ECS agent. They are also in op-ecs's Terraform state, so
  whoever can read the state bucket can read them: grant it as narrowly as
  the secrets themselves. Run from openplan, that includes the stack's AWS
  credentials.
- **The credential encryption key** is in that state too. Losing it makes
  every credential stored in openplan unreadable, and replacing
  `random_id.credential_key` does exactly that. Keep the state bucket
  versioned: its old versions are the key's backup.

## Known gaps

- **Not yet applied to a live account.** The modules pass `tofu validate`
  and the tests in `op-ecs/tests`, against a mocked provider. In particular,
  it's unverified whether ECS accepts `seccomp:unconfined` in
  `dockerSecurityOptions` (the API reference lists only no-new-privileges,
  apparmor, label and credentialspec). If it's refused, the fallback is
  `"seccomp-profile": "unconfined"` in the instance's
  `/etc/docker/daemon.json`, which drops Docker's seccomp profile for every
  container on the instance.
- **Temporal is unauthenticated** on 7233, and the executor (and so, in
  principle, a sandbox escape) can reach it, exactly as under docker compose.
  Temporal mTLS isn't wired up yet.
- **Temporal's `auto-setup` image** migrates its schema on boot. A larger
  install runs `temporalio/server` and migrates with
  `temporalio/admin-tools`.
- **Static S3 keys.** openplan's S3 adapter doesn't read task-role
  credentials yet, so an IAM user with an access key scoped to the bucket
  stands in.
- **One of everything.** One instance, one RDS in one AZ, one NAT. Losing the
  instance means downtime until the Auto Scaling group replaces it, and fails
  the runs in flight on it. Every deploy also stops the old task before
  starting the new one, since there's no room for both.
