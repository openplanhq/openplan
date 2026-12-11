terraform {
  # State in an S3 bucket in the same AWS account, so the credentials that
  # make the bucket also reach its state. A backend can't read variables, so
  # the state bucket and its Region come from the stack's credentials:
  # TF_CLI_ARGS_init="-backend-config=bucket=<name> -backend-config=region=<region>".
  backend "s3" {
    key          = "connect-aws-bucket/terraform.tfstate"
    use_lockfile = true
  }
}
