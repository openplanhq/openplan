variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "admin_password" {
  description = "Optional: the password for admin@openplan.local on every openplan instance, prod and each preview, which agents can be given. Without it, each instance has its own random one."
  type        = string
  default     = null
  sensitive   = true

  validation {
    condition     = var.admin_password == null || length(coalesce(var.admin_password, "x")) >= 16
    error_message = "admin_password must be at least 16 characters: it opens prod and every preview as the admin."
  }
}
