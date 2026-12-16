variable "region" {
  description = "Region the server runs in. Lightsail costs the same in every region it offers; pick the one nearest you, such as ap-south-1 (Mumbai)."
  type        = string
  default     = "us-east-1"
}

variable "name" {
  description = "Name of the Lightsail instance (its key pair is <name>-ssh and its static IP <name>-ip), and the Project tag."
  type        = string
  default     = "openplan"
}

variable "domain_name" {
  description = "The zone ../dns created."
  type        = string
}

variable "subdomain" {
  # Empty by default: openplan's Variables form reads an empty box as "not
  # set", so a non-empty default could never be emptied from it.
  description = "openplan is served at <subdomain>.<domain_name>, or at domain_name itself while this is empty, as it is by default."
  type        = string
  default     = ""
}

variable "openplan_version" {
  description = "Release tag of the openplan images (ghcr.io/openplanhq/openplan-{api,executor,web}). templates/compose.yaml passes v0.5.0's settings; check them against the release notes before moving to another release."
  type        = string
  default     = "v0.5.0"
}

variable "bundle_id" {
  description = "The Lightsail plan, as `aws lightsail get-bundles --region <region>` names it. Unset, it's the 2 GB plan (2 vCPUs, 60 GB of disk, $12 a month, enough for one run at a time) under the region's own ID. Changing it replaces the server: see the README before you do."
  type        = string
  default     = null
}

variable "github_client_id" {
  description = "Client ID of the GitHub OAuth App people sign in through. Its callback URL is the github_callback_url output: https://<host>/dex/callback."
  type        = string
}

variable "github_client_secret" {
  description = "Client secret of that OAuth App. Set it as the sensitive stack credential TF_VAR_github_client_secret rather than as a template variable."
  type        = string
  sensitive   = true

  # It's written unquoted into the server's .env.
  validation {
    condition     = can(regex("^[[:alnum:]_.-]+$", var.github_client_secret))
    error_message = "github_client_secret is the OAuth App's client secret, letters and digits only."
  }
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

variable "ssh_cidrs" {
  description = "Addresses allowed to reach the server's SSH port. Terraform deploys openplan over SSH, so these must include the address openplan's runs (or your shell) reach the internet from."
  type        = list(string)
  default     = ["0.0.0.0/0"]
}

variable "snapshot_time" {
  description = "UTC hour (HH:00) of the daily automatic snapshot. Lightsail keeps the last seven."
  type        = string
  default     = "20:00"

  validation {
    condition     = can(regex("^([01][0-9]|2[0-3]):00$", var.snapshot_time))
    error_message = "snapshot_time is a whole UTC hour, such as 20:00."
  }
}

variable "executor_sandbox_memory" {
  description = "MiB of memory for the sandbox a run's Terraform runs in. The AWS provider alone takes about 600 MiB."
  type        = number
  default     = 1280
}

variable "terraform_timeout" {
  description = "The longest one Terraform command in a run may take, as a duration."
  type        = string
  default     = "45m"
}
