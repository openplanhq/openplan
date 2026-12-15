terraform {
  # 1.10 for S3 native state locking (use_lockfile), so no DynamoDB table.
  required_version = ">= 1.10"

  # A backend can't read variables, so the bucket and its region come from
  # -backend-config. Run from openplan, that is the stack's credential
  # TF_CLI_ARGS_init="-backend-config=bucket=<bucket> -backend-config=region=<its region>";
  # openplan gives every installed template its own workspace, so one bucket
  # and this one key hold every stack. From a shell, it is ../backend.hcl,
  # which state/ writes: terraform init -backend-config=../backend.hcl
  backend "s3" {
    key          = "op-ecs/terraform.tfstate"
    encrypt      = true
    use_lockfile = true
  }

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.6"
    }
  }
}

provider "aws" {
  region = var.region

  default_tags {
    tags = {
      Project = var.name
    }
  }
}
