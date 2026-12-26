variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "github_client_secret" {
  description = "Optional: the client secret of the GitHub OAuth app every openplan instance, prod and each preview, signs in with (#956). Without it, instances keep only the password sign-in."
  type        = string
  default     = null
  sensitive   = true
}

variable "admin_password" {
  description = "Optional: the password for admin@openplan.local on every openplan instance, prod and each preview, which agents can be given. On a preview it also opens member@openplan.local, which has no role. Without it, each instance has its own random one."
  type        = string
  default     = null
  sensitive   = true

  validation {
    # bcrypt reads only the first 72 bytes, and htpasswd refuses long ones.
    condition     = var.admin_password == null || (length(coalesce(var.admin_password, "x")) >= 16 && length(coalesce(var.admin_password, "x")) <= 72)
    error_message = "admin_password must be 16 to 72 characters: it opens prod and every preview as admin@openplan.local."
  }
}
