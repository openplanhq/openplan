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

  # A bare number reaches the volume as bytes, or as a number CloudNativePG
  # refuses, so the unit is required.
  validation {
    condition     = can(regex("^[1-9][0-9]*(Mi|Gi|Ti)$", var.storage_size))
    error_message = "storage_size needs a unit, like 20Gi (Mi, Gi or Ti)."
  }
}
