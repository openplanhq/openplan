variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "domain" {
  description = "The name every openplan on the cluster lives under; Argo CD's UI is argocd.<domain>."
  type        = string
  default     = "live.openplan.run"
}

variable "apps_revision" {
  description = "The git revision the root Application reads deploy/proxmox/argocd/apps from: develop, or a branch to try before it merges."
  type        = string
  default     = "develop"
}


variable "github_token" {
  description = "A fine-grained GitHub token with read access to openplanhq/openplan's pull requests, for the previews. Optional."
  type        = string
  default     = null
  sensitive   = true
}
