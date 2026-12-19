variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "storage_size" {
  description = "The size of MinIO's volume, on the node it first runs on (k3s's local-path)."
  type        = string
  default     = "20Gi"

  # A bare number is a size in bytes: "20" asks for a 20-byte volume.
  validation {
    condition     = can(regex("^[1-9][0-9]*(Mi|Gi|Ti)$", var.storage_size))
    error_message = "storage_size must be a whole number of Mi, Gi or Ti, like 20Gi."
  }
}
