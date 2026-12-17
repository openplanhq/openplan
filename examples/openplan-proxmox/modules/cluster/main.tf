# The cluster template's outputs, read from its state in the same bucket:
# openplan can't hand one template's outputs to another, and the client key, a
# sensitive output, never shows in a log to be copied.
data "terraform_remote_state" "cluster" {
  backend   = "s3"
  workspace = var.cluster_workspace

  # The cluster template's backend; the endpoint and keys come from the same
  # AWS_* credentials the calling template's own state uses.
  config = {
    bucket                      = var.state_bucket
    key                         = "openplan-proxmox/cluster.tfstate"
    region                      = "auto"
    use_path_style              = true
    skip_credentials_validation = true
    skip_region_validation      = true
    skip_requesting_account_id  = true
    skip_metadata_api_check     = true
    skip_s3_checksum            = true
  }

  # The S3 backend reads a workspace that doesn't exist as an empty state, so
  # a mistyped or not-yet-applied cluster workspace would otherwise fail on
  # each output below without naming what to fix.
  lifecycle {
    postcondition {
      condition     = alltrue([for name in ["api_url", "cluster_ca_data", "client_certificate_data", "client_key_data"] : can(self.outputs[name])])
      error_message = "No cluster connection in workspace \"${var.cluster_workspace}\" of bucket \"${var.state_bucket}\": set cluster_workspace to the cluster template's workspace (its run log names it after \"Switched to workspace\"), and apply that template first."
    }
  }
}

locals {
  cluster = data.terraform_remote_state.cluster.outputs
}
