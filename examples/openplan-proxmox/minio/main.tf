# One MinIO for every openplan instance on the cluster, as a single pod with
# no replication. Each instance makes its own bucket and user with the root
# credentials, so this template makes none.
#
# Everything rendered into a manifest must be known at plan: kubernetes_manifest
# refuses a manifest that isn't wholly known then, on the very first plan
# included. So the root password reaches MinIO only through the Secret, by
# name.
locals {
  namespace   = "minio"
  root_secret = "minio-root"

  # One kubernetes_manifest per document, so a change to one object is one
  # resource's diff.
  manifests = {
    for m in [
      for document in split("\n---\n", templatefile("${path.module}/manifests/minio.yaml.tftpl", {
        namespace    = local.namespace
        root_secret  = local.root_secret
        storage_size = var.storage_size
      })) : yamldecode(document)
    ] : "${m.kind}/${m.metadata.name}" => m
  }
}

# Its own resource rather than created with the manifests, so a destroy
# removes it.
resource "kubernetes_namespace_v1" "minio" {
  metadata {
    name = local.namespace
  }
}

# Letters and digits only, so the password can go into a connection URL
# unescaped.
resource "random_password" "root" {
  length  = 48
  special = false
}

resource "kubernetes_secret_v1" "root" {
  metadata {
    name      = local.root_secret
    namespace = kubernetes_namespace_v1.minio.metadata[0].name
  }

  data = {
    MINIO_ROOT_USER     = "openplan"
    MINIO_ROOT_PASSWORD = random_password.root.result
  }
}

resource "kubernetes_manifest" "minio" {
  for_each = local.manifests
  manifest = each.value

  # An apply that returns before MinIO is up would hand the next template a
  # MinIO it can't reach yet.
  dynamic "wait" {
    for_each = each.value.kind == "Deployment" ? [1] : []
    content {
      rollout = true
    }
  }

  timeouts {
    create = "10m"
    update = "10m"
  }

  depends_on = [
    kubernetes_namespace_v1.minio,
    kubernetes_secret_v1.root,
  ]
}
