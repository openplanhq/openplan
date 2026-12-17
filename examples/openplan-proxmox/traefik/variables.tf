variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "domain" {
  description = "The name every openplan on the cluster lives under: prod at the name itself, a preview at pr<N>.<name>."
  type        = string
  default     = "live.openplan.run"
}
