variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

# Credentials, never stack config: set them as stack credentials named
# TF_VAR_<variable>. The null default keeps them out of the stack's form, and
# the check turns a missing one into a plan error that names it. The client
# comes from the tailnet's admin console, tagged tag:k8s-operator.
variable "tailscale_oauth_client_id" {
  description = "The ID of a Tailscale OAuth client tagged tag:k8s-operator. Credential TF_VAR_tailscale_oauth_client_id."
  type        = string
  default     = null
  sensitive   = true

  validation {
    condition     = var.tailscale_oauth_client_id != null
    error_message = "Set the stack credential TF_VAR_tailscale_oauth_client_id to the ID of a Tailscale OAuth client tagged tag:k8s-operator."
  }
}

variable "tailscale_oauth_client_secret" {
  description = "That OAuth client's secret. Credential TF_VAR_tailscale_oauth_client_secret."
  type        = string
  default     = null
  sensitive   = true

  validation {
    condition     = var.tailscale_oauth_client_secret != null
    error_message = "Set the stack credential TF_VAR_tailscale_oauth_client_secret to the secret of a Tailscale OAuth client tagged tag:k8s-operator."
  }
}
