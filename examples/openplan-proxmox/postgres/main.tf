# One Postgres for every openplan instance on the cluster, run by
# CloudNativePG. Each instance's provisioning makes its own role and database
# as the provisioner role, so no instance holds a superuser.
#
# The namespaces are resources of their own rather than Helm's
# create_namespace, which a destroy would leave behind.
locals {
  # The operator names the Cluster's Services after it: postgres-rw is the
  # primary's.
  cluster_name = "postgres"
  role         = "provisioner"
}

resource "kubernetes_namespace_v1" "cnpg_system" {
  metadata {
    name = "cnpg-system"
  }
}

# Installs the CRDs with the operator, and Helm waits for the operator to be
# ready, so its webhook answers by the time the Cluster arrives.
resource "helm_release" "operator" {
  name       = "cnpg"
  repository = "https://cloudnative-pg.github.io/charts"
  chart      = "cloudnative-pg"
  version    = "0.30.0"
  namespace  = kubernetes_namespace_v1.cnpg_system.metadata[0].name
}

resource "kubernetes_namespace_v1" "postgres" {
  metadata {
    name = "postgres"
  }
}

# Letters and digits only, so the password can go into a connection URL
# unescaped.
resource "random_password" "provisioner" {
  length  = 48
  special = false
}

# CloudNativePG reads a managed role's password only from a basic-auth Secret
# whose username is the role's name.
resource "kubernetes_secret_v1" "provisioner" {
  metadata {
    name      = local.role
    namespace = kubernetes_namespace_v1.postgres.metadata[0].name
  }

  type = "kubernetes.io/basic-auth"

  data = {
    username = local.role
    password = random_password.provisioner.result
  }
}

# The Cluster through CloudNativePG's own chart, never kubernetes_manifest:
# its CRD comes with the operator, so a fresh cluster's first plan has no
# schema to plan it against.
resource "helm_release" "cluster" {
  name       = local.cluster_name
  repository = "https://cloudnative-pg.github.io/charts"
  chart      = "cluster"
  version    = "0.9.0"
  namespace  = kubernetes_namespace_v1.postgres.metadata[0].name

  values = [yamlencode({
    fullnameOverride = local.cluster_name
    cluster = {
      # One instance on one node's volume, with no backups: the owner's call
      # for this cluster.
      instances = 1
      storage   = { size = var.storage_size }

      # The chart's default turns it on; nothing here signs in as postgres.
      enableSuperuserAccess = false

      roles = [{
        name       = local.role
        ensure     = "present"
        login      = true
        createdb   = true
        createrole = true
        superuser  = false
        # By reference, so the Secret exists before the operator makes the
        # role and reads its password.
        passwordSecret = { name = kubernetes_secret_v1.provisioner.metadata[0].name }
      }]
    }
  })]

  depends_on = [helm_release.operator]
}
