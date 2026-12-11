# s3

The S3 bucket that holds Connect AWS's CloudFormation template, one locked copy
per version of the template, for Connect AWS's prefilled link (#846). AWS's
prefilled links load a template only from Amazon S3, so this bucket is what
makes the link work. openplan never fetches from it: the person's AWS console
does, from whichever account they connect.

Install it as an openplan template with `examples/s3` as the
root path, or apply it from a laptop.

## What keeps it safe

Everyone who connects AWS creates IAM roles from a file in this bucket, so a
swapped file would be a supply-chain attack. Anyone may read it; nothing may
change it.

| Risk | What stops it |
|---|---|
| Someone replaces a published template | Every write must send `If-None-Match: *`, so it can only create a key. Each version is locked in COMPLIANCE mode for `retention_days`, which not even the root user can shorten. |
| Someone deletes a template, then uploads another under its key | The bucket policy refuses every delete. Object Lock alone wouldn't: a delete without a version ID still adds a delete marker. |
| Someone other than the release pipeline writes | Only `publisher_role_arns` may write. An administrator's `s3:*` doesn't override that. |
| The bucket hosts other content, or is browsed | Only `templates/` is public, nobody may list the bucket, and ACLs are off. |
| Someone reads over plain HTTP, or through a dotted name the certificate doesn't match | HTTPS only; `bucket_name` refuses dots. |
| Heavy downloading runs up the bill | A template is a few KB. Access logs show who reads it, and a budget emails `alert_emails` when monthly spend passes `monthly_budget_usd`. |
| An apply with the wrong credentials makes a public bucket in the wrong account | The provider refuses any account but `account_id`. |

Scanners such as Trivy flag five settings on purpose:
- **The public access block allows the public policy.** Public reads are the point, and no CDN can sit in front, because the prefilled link takes only an S3 URL.
- **Both buckets use S3's own keys, not KMS.** An anonymous reader can't use a KMS key, and S3 delivers access logs only to a bucket with S3's keys.
- **The log bucket isn't versioned.** S3 writes each log once, and whoever
  could delete one could delete its old versions too.

## Before you install

- **A dedicated AWS account.** The budget watches the whole account's spend,
  and account-wide Block Public Access must leave `BlockPublicPolicy` and
  `RestrictPublicBuckets` off for this bucket to be public. Keep both on in
  every other account.
- **The publisher role must exist.** S3 refuses a bucket policy that names a
  role it can't find. It's normally the release pipeline's role, trusted by
  GitHub's OIDC provider for the release tags only.
- **The state bucket must exist,** in the same account.

## Credentials

Set these on the stack.

| Credential | Value |
|---|---|
| `TF_CLI_ARGS_init` | `-backend-config=bucket=<state bucket> -backend-config=region=<its region>` |
| AWS credentials | openplan's workload identity ([docs/workload-identity.md](../../docs/workload-identity.md)), or an access key. The same credentials reach the state. |

## Variables

| Variable | Default | |
|---|---|---|
| `account_id` | | the dedicated account, 12 digits |
| `region` | `us-east-1` | any Region works |
| `bucket_name` | | every openplan release links to it, so it never changes |
| `publisher_role_arns` | | the roles that may publish |
| `retention_days` | `3650` | how long each published version is locked |
| `log_retention_days` | `365` | |
| `monthly_budget_usd` | `10` | |
| `alert_emails` | | |

The `templates_url` output is where published templates are read from.

## Publishing a template

The template is `internal/connectaws/connect-aws.yaml`, versioned on its own:
a new version is published only when the file changes, not with every openplan
release. Publish it as a publisher role, once:

```bash
aws s3api put-object \
  --bucket <bucket_name> \
  --key templates/connect-aws/v<n>.yaml \
  --body internal/connectaws/connect-aws.yaml \
  --content-type application/yaml \
  --if-none-match '*'
```

If the key is already taken, S3 answers `412 Precondition Failed`. A wrong
file is fixed with the next version, never by replacing the old one. Put the
response's `VersionId` and the file's SHA-256 into `internal/connectaws`
(`TemplateVersion`, `TemplateObjectURL`, `TemplateVersionID`,
`TemplateSHA256`): openplan's link pins that version, and a test fails while
the embedded file differs from the published one.

Before publishing, create a stack from the file in a test account with
`aws cloudformation create-stack --template-body file://…`. A published
version can never be withdrawn.

## Destroying it

Once a template is published, the bucket can't be destroyed until that
template's lock expires: nobody can delete a locked version, and S3 deletes no
bucket that still holds one. That's the point. For a trial, install with
`retention_days = 1`. Once the lock has expired, remove the bucket policy by
hand, then delete the objects: the policy refuses deletes even after a lock
expires.
