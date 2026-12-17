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
}
