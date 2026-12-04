# Workload identity: AWS without static keys

openplan can give a template's runs short-lived AWS credentials instead of a
static access key. Before every Terraform command, openplan signs a token that
names the installed template and the phase (`plan` or `apply`) the command
runs in. AWS checks the signature against keys openplan publishes and swaps
the token for temporary credentials of a role whose trust policy names that
installed template and phase.

No AWS secret is stored in openplan. Plan can run under a role that can't
change infrastructure, so a template's plan, which runs before anyone approves,
can't either.

openplan never calls AWS itself: the token is written to a file in the run's
sandbox, and the AWS SDK inside the provider (and the S3 state backend) does
the exchange, as it does for EKS pods and GitHub Actions.

## Before you start

**The issuer must be reachable from the internet.** AWS fetches openplan's
discovery document and signing keys itself, over HTTPS on port 443:

- `<issuer>/.well-known/openid-configuration`
- `<issuer>/.well-known/jwks.json`

The issuer is `OPENPLAN_WORKLOAD_IDENTITY_ISSUER`, and defaults to
`<OPENPLAN_PUBLIC_URL>/oidc`, where the api serves both documents with no
session. It must be `https://`, with no port.

**If AWS can't reach your openplan**, publish the two documents from a public
bucket instead, as self-managed Kubernetes clusters do for IAM roles for
service accounts:

1. Pick the bucket's URL as the issuer, for example
   `https://openplan-oidc.s3.eu-west-1.amazonaws.com`, and set
   `OPENPLAN_WORKLOAD_IDENTITY_ISSUER` to it (Helm: `api.workloadIdentityIssuer`).
   Restart the api: the documents it serves now name the bucket.
2. Copy them from the api into the bucket, publicly readable, with
   `Content-Type: application/json`:

   ```sh
   curl -s https://openplan.internal.example/oidc/.well-known/openid-configuration > openid-configuration
   curl -s https://openplan.internal.example/oidc/.well-known/jwks.json > jwks.json
   aws s3 cp openid-configuration s3://openplan-oidc/.well-known/openid-configuration --content-type application/json
   aws s3 cp jwks.json s3://openplan-oidc/.well-known/jwks.json --content-type application/json
   ```

3. Make the two objects publicly readable (a bucket policy granting
   `s3:GetObject` on `.well-known/*` to `*`). Nothing else in the bucket
   needs to be public.

**Choose the issuer once.** Every trust policy names it. Changing it, or the
`OPENPLAN_PUBLIC_URL` it defaults from, breaks every one of them until the AWS
OIDC provider is recreated. Set it explicitly if your public URL might change.

**Upgrade every executor before you turn it on.** The token reaches the run
through the executor; an executor older than this feature ignores it, and the
AWS SDK would then look for credentials elsewhere.

**The signing key is as sensitive as `CREDENTIAL_ENCRYPTION_KEY`.** openplan
generates it on its first start with a credential key, and stores it in
Postgres encrypted with that key. Whoever has it can mint a token for any
installed template. Workload identity needs `CREDENTIAL_ENCRYPTION_KEY`; an
install without one serves no `/oidc` documents. If the credential key changes
after the signing key was stored, the api refuses to start and says so.

## Set up AWS

### 1. Register openplan as an OIDC provider

Once per AWS account:

```sh
aws iam create-open-id-connect-provider \
  --url https://openplan.example.com/oidc \
  --client-id-list sts.amazonaws.com
```

The URL is the issuer, exactly. `sts.amazonaws.com` is the audience openplan
puts in its tokens; to use another, set
`OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE` on the installed template and list
the same value here. No thumbprint is needed.

### 2. Copy the subjects

Open the installed template's **Environment** tab. Its **Workload identity**
section shows the issuer, the audience, and the two subjects its tokens
carry, one per phase, each with a copy button:

```
stack:<stack-id>:install:<install-id>:phase:plan
stack:<stack-id>:install:<install-id>:phase:apply
```

They are built from ids, never names, so a new stack or installed template
with an old one's name never inherits its access. The same values are in the
API, as `workload_identity` on each installed template of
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
installed template in a stack, match the install with a wildcard:

```json
"StringLike": {
  "openplan.example.com/oidc:sub": "stack:stack_8f2c…:install:*:phase:plan"
}
```

(move `sub` from `StringEquals` to `StringLike`; keep `aud` in `StringEquals`).

**Permissions.** The apply role needs whatever the template creates. The plan
role needs read access (`ReadOnlyAccess`, or narrower), plus write access to
the template's state backend, because plan takes the state lock and selects,
or on a stack's first run creates, its workspace. With the S3 backend:

- `s3:ListBucket` on the state bucket;
- `s3:GetObject` on the state key, and on `env:/<workspace>/<key>`, where
  openplan keeps each installed template's workspace;
- `s3:PutObject` and `s3:DeleteObject` on the lock file (`<key>.tflock` with
  `use_lockfile`), and `s3:PutObject` on the workspace's state key;
- with a DynamoDB lock table instead: `dynamodb:GetItem`, `dynamodb:PutItem`
  and `dynamodb:DeleteItem` on it.

The template's own `backend` and `provider` blocks are unchanged: they read
their credentials from the environment, as they did with static keys. A
provider or backend that sets its own credentials or `assume_role` overrides
workload identity.

## Turn it on in openplan

In the installed template's **Environment → Variables** (or the stack's, to
cover every installed template in it):

| Variable | Value |
|---|---|
| `OPENPLAN_AWS_PROVIDER_AUTH` | `true` |
| `OPENPLAN_AWS_PLAN_ROLE_ARN` | the plan role's ARN |
| `OPENPLAN_AWS_APPLY_ROLE_ARN` | the apply role's ARN |
| `OPENPLAN_AWS_RUN_ROLE_ARN` | optional: one role for any phase without its own |
| `OPENPLAN_AWS_WORKLOAD_IDENTITY_AUDIENCE` | optional: an audience other than `sts.amazonaws.com` |

They follow HCP Terraform's `TFC_AWS_*` variables. A phase role wins over the
run role wherever each is set, so a plan role on the stack beats a run role on
one installed template.

**Remove any static AWS key** (`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`,
`AWS_SESSION_TOKEN`) and `AWS_PROFILE` from the installed template and its
stack. The AWS SDK reads them before the token file, so plan would quietly run
with the key's rights instead of its role; openplan refuses the run instead,
naming the variable.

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
phase and assumes the apply role. The token is redacted from run logs like any
secret; the role ARN and the session name are not.

## What it doesn't protect against

- **The node's own role.** A run's sandbox can reach `169.254.169.254`, the
  instance metadata service, when openplan runs on EC2 or EKS, and so can use
  the node's role whatever its trust policies say. Block the metadata service
  for the executor (IMDSv2 with a hop limit of 1, or a network policy) or give
  the node no role worth taking.
- **A hostile template using its own token.** A template can read the token it
  was handed and use it, from anywhere, until it expires. That is bounded by
  the phase's role and the token's lifetime, as it is in HCP Terraform; the
  plan role is what keeps a template's plan from changing anything.

## Troubleshooting

| What you see | What to check |
|---|---|
| `No OpenIDConnect provider found in your account for <issuer>` | The provider's URL must equal the issuer exactly: scheme, host, path, no trailing slash. |
| `Couldn't retrieve verification key from your identity provider` | AWS can't fetch `<issuer>/.well-known/…`: the issuer isn't public, or the bucket objects aren't readable. |
| `Not authorized to perform sts:AssumeRoleWithWebIdentity` | The trust policy's `aud` or `sub` doesn't match the token: compare it with the Environment page, and check the phase. |
| `OPENPLAN_AWS_PROVIDER_AUTH is true but no role is set for the plan phase` | Set `OPENPLAN_AWS_PLAN_ROLE_ARN` or `OPENPLAN_AWS_RUN_ROLE_ARN`. |
| `… but AWS_ACCESS_KEY_ID is also set` | Remove the static key from the installed template's Environment and its stack's. |
| The api won't start: `decrypt workload identity key (has CREDENTIAL_ENCRYPTION_KEY changed since it was stored?)` | Restore the credential key the signing key was stored with. |
