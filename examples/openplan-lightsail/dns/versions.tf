terraform {
  # 1.10 for S3 native state locking (use_lockfile), so no DynamoDB table.
  required_version = ">= 1.10"

  # A backend can't read variables, so the bucket and its region come from
  # -backend-config. Run from openplan, that is the stack's credential
  # TF_CLI_ARGS_init="-backend-config=bucket=<bucket> -backend-config=region=<its region>";
  # openplan gives every installed template its own workspace, so one bucket
  # and this one key hold every stack.
  backend "s3" {
    key          = "openplan-lightsail/dns.tfstate"
    encrypt      = true
    use_lockfile = true
  }

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
  }
}

# Route 53 is global; the region only says where the API calls go.
provider "aws" {
  region = "us-east-1"

  default_tags {
    tags = {
      Project = "openplan"
    }
  }
}
