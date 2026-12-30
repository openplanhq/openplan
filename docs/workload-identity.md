# Workload identity: AWS without static keys

openplan can give a template's runs short-lived AWS credentials instead of a
static access key. Before every Terraform command, openplan signs a token that
names the installed template and the phase (`plan` or `apply`) the command
runs in. AWS checks the signature against keys openplan publishes and swaps
the token for temporary credentials of a role whose trust policy names that
installed template and phase.

No AWS secret is stored in openplan. Plan can run under a role limited to
reading, so a template's plan, which runs before anyone approves, can't change
infrastructure through it; see
[What it doesn't protect against](#what-it-doesnt-protect-against).

openplan never calls AWS itself: the token is written to a file in the run's
sandbox, and the AWS SDK inside the provider (and the S3 state backend) does
the exchange, as it does for EKS pods with IAM roles for service accounts.

The quickest way to set it up is
[Connect AWS from openplan](#connect-aws-from-openplan): a few clicks, with
CloudFormation creating the roles in your account.
[Set up AWS by hand](#set-up-aws-by-hand) does the same with the AWS CLI.

## Before you start

**The issuer must be reachable from the internet.** AWS fetches openplan's
discovery document and signing keys itself, over HTTPS on port 443:

- `<issuer>/.well-known/openid-configuration`
- `<issuer>/.well-known/jwks.json`

The issuer is `OPENPLAN_WORKLOAD_IDENTITY_ISSUER`, and defaults to
`<OPENPLAN_PUBLIC_URL>/oidc`, where the api serves both documents with no
session. It must be `https://`, with no port. Check it from outside your
network before anything else:

```sh
curl -fsS https://openplan.example.com/oidc/.well-known/openid-configuration
```

The document's `issuer` must be yours, exactly.

**If AWS can't reach your openplan**, publish the two documents from a public
bucket instead, as self-managed Kubernetes clusters do for IAM roles for
service accounts:

1. Pick the bucket's URL as the issuer, for example
   `https://openplan-oidc.s3.eu-west-1.amazonaws.com`, and set
   `OPENPLAN_WORKLOAD_IDENTITY_ISSUER` to it (Helm: `api.workloadIdentityIssuer`).
   Restart the api, and check that the documents it serves now name the
   bucket as `issuer` and `jwks_uri` before you copy them. Copied while they
   still name the api, they send AWS back to it: registering the provider then
   fails with `OpenIdIdpCommunicationError: Could not connect to <issuer>`,
   because IAM follows `jwks_uri` to fetch the certificate.
2. Copy them from the api into the bucket, with `Content-Type: application/json`:

   ```sh
   curl -fsS https://openplan.internal.example/oidc/.well-known/openid-configuration > openid-configuration
   curl -fsS https://openplan.internal.example/oidc/.well-known/jwks.json > jwks.json
   aws s3 cp openid-configuration s3://openplan-oidc/.well-known/openid-configuration --content-type application/json
   aws s3 cp jwks.json s3://openplan-oidc/.well-known/jwks.json --content-type application/json
   ```

3. Let the two objects be read publicly. New buckets block public policies, so
   lift that on this bucket only (an account-level Block Public Access setting
   overrides it; check that too):

   ```sh
   aws s3api put-public-access-block --bucket openplan-oidc --public-access-block-configuration \
     BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=false,RestrictPublicBuckets=false
   aws s3api put-bucket-policy --bucket openplan-oidc --policy '{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"s3:GetObject","Resource":"arn:aws:s3:::openplan-oidc/.well-known/*"}]}'
   ```

   Keep nothing else in the bucket, and copy `jwks.json` again whenever
   openplan's signing keys change. **Whoever can write to the bucket decides
   which tokens AWS accepts**: anyone who can replace either file can point AWS
   at a key of their own. Keep write access to yourself, and never give a template
   run a credential that reaches it, such as a state-bucket key scoped to
   every bucket.

Any public HTTPS host works the same way. On Cloudflare R2, for example: a
bucket of its own, its public `r2.dev` URL (rate-limited and meant for development, so
fine for a test; connect a custom domain for anything lasting, since the
issuer is permanent), and the two files
uploaded under `.well-known/` with `Content-Type: application/json`.

**Choose the issuer once.** Every trust policy names it, in its principal and
in every condition key. Changing it, or the `OPENPLAN_PUBLIC_URL` it defaults
from, breaks every role until you create a provider for the new issuer and
rewrite every trust policy. Set it explicitly if your public URL might change.

**Upgrade every executor before you turn it on.** The token reaches the run
through the executor; an executor older than this feature ignores it, and the
AWS SDK would then look for credentials elsewhere, such as the node's role.

**The signing key is as sensitive as `CREDENTIAL_ENCRYPTION_KEY`.** openplan
generates it on its first start with a credential key, and stores it in
Postgres encrypted with that key. Whoever has it can mint a token for any
installed template. Workload identity needs `CREDENTIAL_ENCRYPTION_KEY`: an
openplan without one serves no `/oidc` documents and shows no Workload
identity section. If the credential key changes after the signing key was
stored, the api refuses to start and says so.

## Connect AWS from openplan

openplan opens a CloudFormation stack in your AWS account with every value
filled in; you create it there, with your own rights. Nothing to paste, no
JSON, and openplan still never calls AWS.

1. Open the stack, then **Cloud credentials** (beside Environment and
   Access), and **Connect AWS**. To connect one template on its own, say one
   that needs more rights, use that template's **Cloud credentials** tab
   instead: a template's connection beats its stack's.
2. Enter the AWS account ID and pick what plans and applies may do: a preset,
   or your own managed policy ARNs. Tick **openplan is already registered in
   this account** when openplan's identity provider is already there, from a
   setup by hand; when another connection in the account made it, openplan
   knows and leaves it out by itself.
3. **Open AWS to create the roles.** AWS's quick-create page opens in
   whichever account you're signed in to: check the account menu shows the
   one you entered, tick the box under Capabilities, and **Create stack**. No
   IAM rights there? **Copy link** and send it to someone who has them.
4. When the stack reaches `CREATE_COMPLETE`, come back and click **The roles
   are created**.

From then on every template in the stack plans under the plan role and
applies under the apply role, templates added later included.

**What AWS creates.** openplan's CloudFormation template, published once per
version and never changed (the link pins the version), makes:

- a plan role and an apply role, `openplan-<stack>-<hash>-plan` and
  `-apply`, each trusting only openplan's issuer, for its own phase and for
  this stack's runs (or the one template's);
- openplan's identity provider, unless it's already in the account. Deleting
  a connection's CloudFormation stack keeps it, since other connections in
  the account may use it.

The CloudFormation stack refuses to create anything in an account other than
the one you entered.

**What you set by hand wins.** A static key (`AWS_ACCESS_KEY_ID`) in either
Environment always wins: the run has the key's rights, not the roles'. An
`OPENPLAN_AWS_*` variable set by hand wins over the connection at its own
level and below: the template's Environment over both connections, the
stack's over the stack's connection only. The Cloud credentials page says
when a key or a role set by hand wins.

**Disconnecting** stops runs signing in with the roles, and deleting the
openplan stack disconnects it. The roles stay in AWS until you delete the
connection's CloudFormation stack (`openplan-…`) there.

## Set up AWS by hand

Without Connect AWS, or for what it doesn't cover, these steps do the same in
the IAM console.

### 1. Register openplan as an OIDC provider

Once per AWS account:

```sh
aws iam create-open-id-connect-provider \
  --url https://openplan.example.com/oidc \
  --client-id-list sts.amazonaws.com
```

The URL is the issuer, exactly. `sts.amazonaws.com` is the audience openplan
puts in its tokens; to use another, set
`OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE` in the installed template's or the
stack's Environment and list the same value here. No thumbprint is needed.

### 2. Copy the subjects

Open the installed template's **Environment** tab. Its **Workload identity**
section shows the issuer, the audience, and the two subjects its tokens
carry, one per phase, each with a copy button:

```
stack:<stack-id>:install:<install-id>:phase:plan
stack:<stack-id>:install:<install-id>:phase:apply
```

They are built from ids, never names, so a new stack or installed template
with an old one's name never inherits its access. The issuer and subjects are
also in the API, as `workload_identity` on each installed template of
`GET /v1/tenants/{tenant_id}/stacks/{stack_id}`.

### 3. Create a plan role and an apply role

Each role's trust policy names the issuer, the audience, and the subject of
one phase. **Always check `sub`.** A trust policy that checks only `aud` lets
every run of every installed template assume the role.

Plan role, trusting one installed template's plan:

```json
{
  "Version": "2012-10-17",
  "Statement": [{
    "Effect": "Allow",
    "Principal": { "Federated": "arn:aws:iam::123456789012:oidc-provider/openplan.example.com/oidc" },
    "Action": "sts:AssumeRoleWithWebIdentity",
    "Condition": {
      "StringEquals": {
        "openplan.example.com/oidc:aud": "sts.amazonaws.com",
        "openplan.example.com/oidc:sub": "stack:stack_8f2c…:install:stack_template_41aa…:phase:plan"
      }
    }
  }]
}
```

The apply role's trust policy is the same with `phase:apply`. To trust every
installed template in a stack, including any added later by anyone who can add
one, match the install with a wildcard:

```json
"StringLike": {
  "openplan.example.com/oidc:sub": "stack:stack_8f2c…:install:*:phase:plan"
}
```

(move `sub` from `StringEquals` to `StringLike`; keep `aud` in `StringEquals`).

Keep both roles' maximum session duration at the one-hour default.

**Permissions.** Both roles use the template's state backend. Plan takes the
state lock and selects its workspace, which `tofu workspace select -or-create`
writes, empty, on an installed template's first run. The apply role needs the
same backend access, plus whatever the template creates, changes and destroys
(a destroy run applies under the apply role too).

Each installed template has a workspace of its own, so its state is at
`env:/<workspace>/<key>` and its lock file at `env:/<workspace>/<key>.tflock`:
`<key>` is the backend's `key`, `env:` its `workspace_key_prefix`, and
`<workspace>` the installed template's `workspace_name` in the API. With the S3
backend and `use_lockfile`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::<bucket>" },
    { "Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject"],
      "Resource": "arn:aws:s3:::<bucket>/env:/<workspace>/<key>" },
    { "Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::<bucket>/env:/<workspace>/<key>.tflock" }
  ]
}
```

Name the workspace, not `env:/*/`: a wildcard lets one installed template's
plan rewrite the state of every other one that shares the key. With a DynamoDB
lock table instead of `use_lockfile`, swap the `.tflock` statement for
`dynamodb:GetItem`, `dynamodb:PutItem` and `dynamodb:DeleteItem` on the table.
With SSE-KMS on the bucket, add `kms:Decrypt` and `kms:GenerateDataKey` on its
key.

For the plan role's reads, `ReadOnlyAccess` is the quick start, but it reads
data too: every S3 object in the account (other stacks' state, and the secrets
in it), DynamoDB items, SSM parameters. Prefer the `Describe*`, `Get*` and
`List*` actions of the services the template manages.

The template's own `backend` and `provider` blocks are unchanged: they read
their credentials from the environment, as they did with static keys. A block
that sets its own `access_key`, `profile` or `assume_role_with_web_identity`
ignores workload identity. One that sets `assume_role` assumes that role from
the phase's role: the phase's role needs `sts:AssumeRole` on it, and the
command then has the assumed role's rights. Never let the plan role assume a
role that can write.

## Turn it on in openplan

A connection made with Connect AWS sets these for you. By hand, set them in
the installed template's **Environment → Variables** (or the stack's, to cover
every installed template in it):

| Variable | Value |
|---|---|
| `OPENPLAN_AWS_PROVIDER_AUTH` | `true` |
| `OPENPLAN_AWS_PLAN_ROLE_ARN` | the plan role's ARN |
| `OPENPLAN_AWS_APPLY_ROLE_ARN` | the apply role's ARN |
| `OPENPLAN_AWS_RUN_ROLE_ARN` | optional: one role for any phase without its own |
| `OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE` | optional: an audience other than `sts.amazonaws.com` |

They follow HCP Terraform's `TFC_AWS_*` variables. In one Environment, a phase
role wins over the run role. An installed template's own role wins over its
stack's, so a run role on the installed template covers both phases there,
whatever phase roles the stack sets.

**A static AWS key wins over the role.** The AWS SDK reads
`AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` before the token file, so when
the installed template's Environment or its stack's holds a key, the run has
the key's rights, not the role's, and plan is no longer read-only. Remove the
key to sign in with the role.

That includes a key set only for the state backend, such as an R2 or MinIO
token: the provider signs in with it and AWS rejects it. Pass a backend's key
with `-backend-config` in `TF_CLI_ARGS_init` instead, so `AWS_*` stays the
provider's.

## Check it with a template that only asks AWS who it is

Before relying on the roles' permissions, prove the chain with a template that
creates nothing and needs no state:

```hcl
terraform {
  required_providers {
    aws = { source = "hashicorp/aws", version = "~> 6.0" }
  }
}

provider "aws" { region = "eu-west-1" }

data "aws_caller_identity" "me" {}

output "aws_identity" { value = data.aws_caller_identity.me.arn }
```

`sts:GetCallerIdentity` needs no permission, so the roles need only their
trust policies. Install it, turn workload identity on (above), and run a plan:
it prints `arn:aws:sts::<account>:assumed-role/<plan role>/<run id>`. Then run
an apply with **auto-approve**, which plans and applies under the apply role
and prints the same with it. An approved apply reuses the plan's saved result
and, with nothing to change in AWS, never calls it: it shows the plan role
again and proves nothing about the apply role.

## What a run gets

For every Terraform command (`init`, workspace selection, `plan`, `apply`),
openplan mints a fresh token and sets:

- `AWS_ROLE_ARN`: the phase's role;
- `AWS_WEB_IDENTITY_TOKEN_FILE`: the token, in a file in the sandbox's own
  temporary directory, removed when the command ends;
- `AWS_ROLE_SESSION_NAME`: the run's id, so CloudTrail shows which run did
  what.

A token lives for the command's Terraform timeout (`OPENPLAN_TERRAFORM_TIMEOUT`,
45 minutes by default) plus a minute, so a long apply refreshes its AWS
credentials without failing halfway. An apply approved a day after its plan
gets its own token, naming `apply`. An auto-approved apply runs in the apply
phase and assumes the apply role. The token is redacted from run logs and
errors like any secret; the role ARN and the session name are not.

## What it doesn't protect against

- **The node's own role.** A run's sandbox can reach `169.254.169.254`, the
  instance metadata service, when openplan runs on EC2 or EKS, and so can use
  the node's role whatever its trust policies say. Require IMDSv2 on the node
  (`HttpTokens=required`) with a PUT response hop limit of 1, or deny
  `169.254.169.254/32` to the executor with a network policy, or give the node
  no role worth taking. A hop limit alone doesn't block IMDSv1.
- **A hostile template using its own token.** A template can read the token it
  was handed and exchange it itself, from anywhere, until the token expires,
  for credentials lasting up to the role's maximum session duration. It gets
  only the phase's role, as in HCP Terraform; the plan role's permissions are
  what keep a template's plan from changing anything.
- **An auto-approved apply** has no plan to review: the template's code runs
  under the apply role at once.

## Troubleshooting

The AWS provider leads a failed sign-in with `Error: No valid credential
sources found`; AWS's own reason is the `Error:` after it, which the run's
error panel shows under the first. Connect AWS's own failures are in the
CloudFormation stack's Events tab.

| What you see | What to check |
|---|---|
| Connect AWS: the stack ends `ROLLBACK_COMPLETE` with `Parameter validation failed: assertion error: Create this stack in the AWS account openplan's form names…` | You were signed in to another account. Nothing was created: delete the failed stack in CloudFormation, sign in to the account you entered, and open AWS again. |
| Connect AWS: `Resource of type 'AWS::IAM::OIDCProvider' with identifier '…' already exists.` | openplan is already registered in that account. Nothing was created: delete the failed stack in CloudFormation, then on the Cloud credentials page open **It failed in AWS** and use its button that ticks **openplan is already registered in this account** and opens AWS again. |
| Connect AWS: `Stack [openplan-…] already exists` | A failed stack keeps its name until it's deleted: delete it in CloudFormation, then open AWS again. |
| `OpenIdIdpCommunicationError: Could not connect to <issuer>`, registering the provider | AWS can't fetch the issuer's documents, or they name another host in `issuer` or `jwks_uri`: open `<issuer>/.well-known/openid-configuration` from outside your network. |
| `No OpenIDConnect provider found in your account for <issuer>` | The provider's URL must equal the issuer exactly: scheme, host, path, no trailing slash. |
| `Couldn't retrieve verification key from your identity provider` | AWS can't fetch `<issuer>/.well-known/…`, or took more than 5 seconds: the issuer isn't public, or the bucket objects aren't readable. |
| `Incorrect token audience` | The audience isn't in the provider's `--client-id-list`. |
| `Not authorized to perform sts:AssumeRoleWithWebIdentity` | The role ARN is wrong, or the trust policy's `aud` or `sub` doesn't match the token: compare it with the Environment tab, and check the phase. |
| `InvalidClientTokenId`, or the check above prints an IAM user instead of `assumed-role/…` | A static key in the installed template's Environment or its stack's wins over the role, a state backend's key included: remove it, or pass the backend's with `-backend-config`. |
| `OPENPLAN_AWS_PROVIDER_AUTH is true but no role is set for the plan phase` (or `apply`) | Set the phase's role, or `OPENPLAN_AWS_RUN_ROLE_ARN`. |
| `OPENPLAN_AWS_PROVIDER_AUTH is neither true nor false: set it to one of them` | The variable holds something else. |
| `… this seal is from before them: start the run again` | The run was in flight while openplan was upgraded; start it again. |
| The api won't start: `decrypt workload identity key (has CREDENTIAL_ENCRYPTION_KEY changed since it was stored?)` | Restore the credential key the signing key was stored with. |
