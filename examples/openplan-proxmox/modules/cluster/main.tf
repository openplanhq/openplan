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
}

locals {
  cluster = data.terraform_remote_state.cluster.outputs
}
