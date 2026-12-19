variable "cluster_workspace" {
  description = "The workspace of the cluster template, shown in its run logs (\"Switched to workspace\")."
  type        = string
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
}

variable "acme_email" {
  description = "Where Let's Encrypt sends notices about the certificates it issues."
  type        = string

  validation {
    condition     = can(regex("^[^@\\s]+@[^@\\s]+$", var.acme_email))
    error_message = "acme_email must be an email address."
  }
}

# A credential, never stack config: set it as the stack credential
# TF_VAR_cloudflare_api_token. The null default keeps it out of the stack's
# form, and the check turns a missing one into a plan error that names it.
variable "cloudflare_api_token" {
  description = "A Cloudflare API token that can read the zone the certificates are for and edit its DNS. Credential TF_VAR_cloudflare_api_token."
  type        = string
  default     = null
  sensitive   = true

  validation {
    condition     = var.cloudflare_api_token != null
    error_message = "Set the stack credential TF_VAR_cloudflare_api_token to a Cloudflare API token with Zone Read and DNS Edit on the certificates' zone (cert-manager looks the zone up by name)."
  }
}
