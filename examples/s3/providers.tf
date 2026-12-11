provider "aws" {
  region = var.region

  # Refuse to run with credentials for any other account, rather than make a
  # public bucket in the wrong one.
  allowed_account_ids = [var.account_id]

  default_tags {
    tags = {
      purpose = "openplan-connect-aws-templates"
    }
  }
}
