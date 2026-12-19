# The real random provider, which leaves generated values unknown at plan, as
# a fresh install's first plan sees them. kubernetes_manifest refuses a
# manifest that isn't wholly known at plan, so every one must be.
mock_provider "kubernetes" {}

override_module {
  target = module.cluster
  outputs = {
    host                   = "https://10.10.10.10:6443"
    cluster_ca_certificate = "ca"
    client_certificate     = "cert"
    client_key             = "key"
  }
}

variables {
  cluster_workspace = "openplan-cluster"
  state_bucket      = "openplan-state"
}

run "manifests_known_at_first_plan" {
  command = plan

  assert {
    condition     = alltrue([for m in kubernetes_manifest.minio : m.manifest.kind != ""])
    error_message = "a manifest is unknown at the first plan"
  }
}

run "storage_size_needs_a_unit" {
  # A bare number reached CloudNativePG as a number on the owner's bring-up
  # ("cannot unmarshal number ... storage.size"), and asks MinIO for bytes.
  command = plan

  variables {
    storage_size = "20"
  }

  expect_failures = [var.storage_size]
}

run "storage_size_with_a_unit" {
  command = plan

  variables {
    storage_size = "500Mi"
  }
}
