variable "region" {
  description = "Region network/ was applied in."
  type        = string
  default     = "us-east-1"
}

variable "name" {
  description = "The name network/ was applied with: its resources are found by it."
  type        = string
  default     = "openplan"
}

variable "domain_name" {
  description = "The zone network/ created."
  type        = string
}

variable "subdomain" {
  description = "openplan is served at <subdomain>.<domain_name>. Empty serves it at the zone's apex."
  type        = string
  default     = "openplan"
}

variable "openplan_version" {
  description = "Release tag of the openplan images (ghcr.io/openplanhq/openplan-{api,executor,web}). The task definitions use v0.5.0's settings; check them against the release notes before moving to another release."
  type        = string
  default     = "v0.5.0"
}

variable "instance_type" {
  description = "The one ECS container instance every task runs on. ARM (Graviton): the images are multi-arch. It needs 3 ENIs (its own plus one per task), which every t4g size has."
  type        = string
  default     = "t4g.large"
}

variable "db_instance_class" {
  description = "RDS instance class. The smallest Graviton class is plenty for one install."
  type        = string
  default     = "db.t4g.micro"
}

variable "db_backup_retention_days" {
  description = "Days of automated RDS backups (point-in-time recovery) to keep."
  type        = number
  default     = 7
}

variable "allow_destroy" {
  description = "Let `destroy` delete the data: RDS without deletion protection or a final snapshot, and the artifacts bucket with its run logs and plans. Leave false for production; set true, apply, then destroy, to tear it down."
  type        = bool
  default     = false
}

variable "github_client_id" {
  description = "Client ID of the GitHub OAuth App people sign in through. Its callback URL is the github_callback_url output: https://<host>/dex/callback."
  type        = string
}

variable "github_client_secret" {
  description = "Client secret of that OAuth App. Set it as the sensitive stack credential TF_VAR_github_client_secret rather than as a template variable."
  type        = string
  sensitive   = true
}

variable "github_orgs" {
  description = "GitHub organizations whose members may sign in. Empty lets any GitHub account sign in; it sees nothing in openplan until someone grants it access."
  type        = list(string)
}

variable "root_github_user_id" {
  description = "Numeric GitHub user ID (not the login) of the first administrator: `curl -s https://api.github.com/users/<login>` shows it as id. openplan's root grant is seeded for this user."
  type        = string

  validation {
    condition     = can(regex("^[1-9][0-9]*$", var.root_github_user_id))
    error_message = "root_github_user_id is GitHub's numeric user ID, such as 583231, not a login."
  }
}

variable "github_app_id" {
  description = "Optional. ID of a GitHub App that clones private template repositories. Set it with github_app_private_key_base64, or leave both empty for public repositories only."
  type        = string
  default     = ""
}

variable "github_app_private_key_base64" {
  description = "That App's private key, the PEM file base64-encoded onto one line (base64 -w0 key.pem), since a stack credential holds one line. Set it as the sensitive stack credential TF_VAR_github_app_private_key_base64."
  type        = string
  default     = ""
  sensitive   = true

  validation {
    condition     = (var.github_app_id == "") == (var.github_app_private_key_base64 == "")
    error_message = "Set github_app_id and github_app_private_key_base64 together, or neither."
  }

  validation {
    condition     = var.github_app_private_key_base64 == "" || can(base64decode(var.github_app_private_key_base64))
    error_message = "github_app_private_key_base64 must be the PEM key base64-encoded onto one line (base64 -w0 key.pem)."
  }
}

variable "executor_max_sessions" {
  description = "Runs one executor holds at once. Each gets a sandbox of executor_sandbox_memory MiB, all inside the executor's own memory limit."
  type        = number
  default     = 2
}

variable "executor_sandbox_memory" {
  description = "MiB of memory per run sandbox."
  type        = number
  default     = 1536
}

variable "terraform_timeout" {
  description = "The longest one Terraform command in a run may take, as a duration."
  type        = string
  default     = "45m"
}

variable "log_retention_days" {
  type    = number
  default = 14
}
