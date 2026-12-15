terraform {
  # 1.10 for S3 native state locking (use_lockfile), so no DynamoDB table.
  required_version = ">= 1.10"

  # As in ../dns: the bucket and its region come from -backend-config, which
  # openplan passes from the stack's TF_CLI_ARGS_init.
  backend "s3" {
    key          = "openplan-lightsail/openplan.tfstate"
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
    tls = {
      source  = "hashicorp/tls"
      version = "~> 4.0"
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
