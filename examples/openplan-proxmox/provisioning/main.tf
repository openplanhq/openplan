# What each openplan instance's setup and cleanup Jobs need, in the one
# namespace they run in: the postgres and minio templates' admin credentials,
# and a service account that can write each instance's Secret. A pod reads a
# Secret only from its own namespace, so the credentials are copied here.
#
# The sources are read at plan, so a copy is as fresh as this template's last
# apply: a re-created postgres or minio has new credentials until this
# template is applied again.
locals {
  namespace = "openplan-provisioning"
  # The service account, its ClusterRole and the binding between them.
  provisioner = "openplan-provisioner"

  postgres = data.kubernetes_secret_v1.postgres_provisioner.data
  minio    = data.kubernetes_secret_v1.minio_root.data
}

resource "kubernetes_namespace_v1" "provisioning" {
  metadata {
    name = local.namespace
  }
}

# The provider reads a Secret that doesn't exist as null data rather than
# failing, so the copies' preconditions are what say which template to apply
# first.
data "kubernetes_secret_v1" "postgres_provisioner" {
  metadata {
    name      = "provisioner"
    namespace = "postgres"
  }
}

data "kubernetes_secret_v1" "minio_root" {
  metadata {
    name      = "minio-root"
    namespace = "minio"
  }
}

# The provider marks a Secret's data sensitive, the source's and the copy's,
# so no credential reaches a plan or a run log.
resource "kubernetes_secret_v1" "postgres_provisioner" {
  metadata {
    name      = "postgres-provisioner"
    namespace = kubernetes_namespace_v1.provisioning.metadata[0].name
  }

  data = {
    username = local.postgres.username
    password = local.postgres.password
    # The postgres template's host output: openplan can't hand one
    # template's outputs to another.
    host = "postgres-rw.postgres.svc.cluster.local"
  }

  lifecycle {
    precondition {
      condition     = alltrue([for key in ["username", "password"] : try(local.postgres[key], "") != ""])
      error_message = "The Secret postgres/provisioner has no username or password: apply the postgres template first."
    }
  }
}

resource "kubernetes_secret_v1" "minio_root" {
  metadata {
    name      = "minio-root"
    namespace = kubernetes_namespace_v1.provisioning.metadata[0].name
  }

  data = {
    user     = local.minio.MINIO_ROOT_USER
    password = local.minio.MINIO_ROOT_PASSWORD
    # The minio template's endpoint output.
    endpoint = "http://minio.minio.svc.cluster.local:9000"
  }

  lifecycle {
    precondition {
      condition     = alltrue([for key in ["MINIO_ROOT_USER", "MINIO_ROOT_PASSWORD"] : try(local.minio[key], "") != ""])
      error_message = "The Secret minio/minio-root has no MINIO_ROOT_USER or MINIO_ROOT_PASSWORD: apply the minio template first."
    }
  }
}

# One admin password for every instance (owner, 2026-12-20), so agents can
# sign in to prod or any preview without reading the cluster. Each setup Job
# uses it when this Secret exists; without it, each instance keeps a random
# one. On a preview it also opens member@openplan.local, which has no role.
resource "kubernetes_secret_v1" "admin_login" {
  count = var.admin_password == null ? 0 : 1

  metadata {
    name      = "admin-login"
    namespace = kubernetes_namespace_v1.provisioning.metadata[0].name
  }

  data = {
    password = var.admin_password
  }
}

# The GitHub OAuth app's client secret, shared the same way: each setup Job
# copies it to its instance's Dex when this Secret exists (#956).
resource "kubernetes_secret_v1" "github_login" {
  count = var.github_client_secret == null ? 0 : 1

  metadata {
    name      = "github-login"
    namespace = kubernetes_namespace_v1.provisioning.metadata[0].name
  }

  data = {
    client-secret = var.github_client_secret
  }
}

resource "kubernetes_service_account_v1" "provisioner" {
  metadata {
    name      = local.provisioner
    namespace = kubernetes_namespace_v1.provisioning.metadata[0].name
  }
}

# Cluster-wide, because each setup Job writes its instance's Secret into the
# instance's own namespace, which it creates for prod when Argo CD hasn't yet.
# kubectl apply reads, then creates or patches; the preview cleanup deletes.
# Broad, and accepted for a homelab: only Argo CD's hooks run in this
# namespace.
resource "kubernetes_cluster_role_v1" "provisioner" {
  metadata {
    name = local.provisioner
  }

  rule {
    api_groups = [""]
    resources  = ["secrets"]
    verbs      = ["get", "create", "update", "patch", "delete"]
  }

  rule {
    api_groups = [""]
    resources  = ["namespaces"]
    verbs      = ["get", "create"]
  }

  # A changed admin password reaches Dex only when it restarts, so the setup
  # Job restarts it; no other Deployment can be touched.
  rule {
    api_groups     = ["apps"]
    resources      = ["deployments"]
    resource_names = ["dex"]
    verbs          = ["get", "patch"]
  }
}

resource "kubernetes_cluster_role_binding_v1" "provisioner" {
  metadata {
    name = local.provisioner
  }

  role_ref {
    api_group = "rbac.authorization.k8s.io"
    kind      = "ClusterRole"
    name      = kubernetes_cluster_role_v1.provisioner.metadata[0].name
  }

  subject {
    kind      = "ServiceAccount"
    name      = kubernetes_service_account_v1.provisioner.metadata[0].name
    namespace = kubernetes_service_account_v1.provisioner.metadata[0].namespace
  }
}
