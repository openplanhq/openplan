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

run "password_from_random_password" {
  # random_password keeps its result in state, so a re-apply never changes
  # the root password under the instances that use it.
  assert {
    condition     = nonsensitive(kubernetes_secret_v1.root.data.MINIO_ROOT_PASSWORD == random_password.root.result)
    error_message = "the Secret's MINIO_ROOT_PASSWORD isn't random_password.root"
  }

  assert {
    condition     = nonsensitive(kubernetes_secret_v1.root.data.MINIO_ROOT_USER) == "openplan"
    error_message = "the Secret's MINIO_ROOT_USER isn't openplan"
  }

  assert {
    # By reference to the Secret, so no generated value is in the manifest.
    condition = kubernetes_manifest.minio["Deployment/minio"].manifest.spec.template.spec.containers[0].env == [
      { name = "MINIO_ROOT_USER", valueFrom = { secretKeyRef = { name = "minio-root", key = "MINIO_ROOT_USER" } } },
      { name = "MINIO_ROOT_PASSWORD", valueFrom = { secretKeyRef = { name = "minio-root", key = "MINIO_ROOT_PASSWORD" } } },
    ]
    error_message = "the Deployment doesn't read the root credentials from the Secret minio-root"
  }
}

run "no_bucket_job" {
  # Each instance makes its own bucket in step 2; this template makes none.
  assert {
    condition     = alltrue([for m in kubernetes_manifest.minio : m.manifest.kind != "Job"])
    error_message = "a manifest is a Job"
  }

  assert {
    condition     = toset(keys(kubernetes_manifest.minio)) == toset(["Deployment/minio", "PersistentVolumeClaim/minio-data", "Service/minio"])
    error_message = "the manifests aren't exactly MinIO's volume, Deployment and Service: ${join(", ", sort(keys(kubernetes_manifest.minio)))}"
  }
}

run "volume_is_storage_size" {
  variables {
    storage_size = "50Gi"
  }

  assert {
    condition     = kubernetes_manifest.minio["PersistentVolumeClaim/minio-data"].manifest.spec.resources.requests.storage == "50Gi"
    error_message = "the volume isn't storage_size"
  }
}

run "endpoint_is_the_service" {
  # What each instance's provisioning reads to reach MinIO.
  assert {
    condition     = output.endpoint == "http://minio.minio.svc.cluster.local:9000"
    error_message = "endpoint is ${output.endpoint}"
  }

  assert {
    condition = (
      kubernetes_manifest.minio["Service/minio"].manifest.metadata.namespace == "minio" &&
      kubernetes_manifest.minio["Service/minio"].manifest.spec.ports[0].port == 9000
    )
    error_message = "the Service isn't minio:9000 in the namespace minio, where endpoint points"
  }

  assert {
    condition     = output.root_secret == "minio/minio-root" && kubernetes_secret_v1.root.metadata[0].namespace == "minio"
    error_message = "root_secret is ${output.root_secret}, or the Secret isn't in minio"
  }
}
