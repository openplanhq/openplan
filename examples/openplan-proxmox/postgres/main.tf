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
  # Pinned, not the chart's default: a chart bump that moved the default would
  # upgrade the only copy of every instance's data in place, with no backup.
  # Changing it is a deliberate major upgrade.
  postgres_major = "16"
  host           = "${local.cluster_name}-rw.${kubernetes_namespace_v1.postgres.metadata[0].name}.svc.cluster.local"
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

  # A cold node pulls the chart's images first. Helm's default 5-minute wait
  # ran out for this operator on this cluster, seconds before its pod
  # started, while its node was pulling Argo CD's images.
  timeout = 900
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
    version          = { postgresql = local.postgres_major }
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

    # The database the provisioner signs in to. CloudNativePG revokes
    # PUBLIC's CONNECT on postgres, so the role can't sign in there.
    databases = [{
      name  = local.role
      owner = local.role
    }]
  })]

  depends_on = [helm_release.operator]
}

# Helm counts the Cluster ready as soon as the API server takes it, so the
# release returns before Postgres is up. This holds the apply until the
# provisioner role signs in with the Secret's password: a broken image, a
# volume that never binds or a role the operator can't make fails this apply,
# not a later template's.
resource "kubernetes_job_v1" "provisioner_signs_in" {
  metadata {
    name      = "provisioner-signs-in"
    namespace = kubernetes_namespace_v1.postgres.metadata[0].name
  }

  spec {
    # The pod's own loop retries, so a second pod adds nothing; the deadline
    # ends it before the provider's timeout, so the failure names the Job. A
    # cold node pulls the Postgres image first, which took about 7 minutes from
    # a VM on the same Proxmox host (2026-12-17).
    backoff_limit           = 0
    active_deadline_seconds = 840

    template {
      metadata {}

      spec {
        restart_policy = "Never"

        container {
          name = "psql"
          # The Cluster's own image (the chart's default), so the pull is
          # often already done and psql matches the server.
          image   = "ghcr.io/cloudnative-pg/postgresql:${local.postgres_major}"
          command = ["sh", "-c", "until psql -c 'select 1'; do sleep 5; done"]

          env {
            name  = "PGHOST"
            value = local.host
          }

          env {
            name  = "PGUSER"
            value = local.role
          }

          # The role's own database, declared in the cluster's values.
          env {
            name  = "PGDATABASE"
            value = local.role
          }

          env {
            name = "PGPASSWORD"
            value_from {
              secret_key_ref {
                name = kubernetes_secret_v1.provisioner.metadata[0].name
                key  = "password"
              }
            }
          }
        }
      }
    }
  }

  wait_for_completion = true

  timeouts {
    create = "15m"
    update = "15m"
  }

  depends_on = [helm_release.cluster]
}
