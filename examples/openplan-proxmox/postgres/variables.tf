variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "storage_size" {
  description = "The size of Postgres's volume, on the node it first runs on (k3s's local-path)."
  type        = string
  default     = "20Gi"

  # The cluster chart writes the size unquoted, so a bare number reaches
  # CloudNativePG as a number, and its webhook refuses it.
  validation {
    condition     = can(regex("^[1-9][0-9]*(Mi|Gi|Ti)$", var.storage_size))
    error_message = "storage_size must be a whole number of Mi, Gi or Ti, like 20Gi."
  }
}
