# The real random provider: what's checked is where the generated password
# goes, and it never reaches a manifest that must be known at plan.
mock_provider "kubernetes" {}
mock_provider "helm" {}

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

run "operator_pinned" {
  # The release pinned at build time, 2026-12-17.
  assert {
    condition     = helm_release.operator.repository == "https://cloudnative-pg.github.io/charts" && helm_release.operator.chart == "cloudnative-pg" && helm_release.operator.version == "0.30.0"
    error_message = "the operator isn't chart cloudnative-pg 0.30.0 from cloudnative-pg.github.io"
  }

  assert {
    condition     = helm_release.operator.namespace == "cnpg-system"
    error_message = "the operator is in ${helm_release.operator.namespace}, not cnpg-system"
  }
}

run "cluster_through_helm" {
  # The Cluster's CRD comes with the operator, so it doesn't exist at a fresh
  # cluster's first plan: only a chart can carry the Cluster then.
  variables {
    storage_size = "50Gi"
  }

  assert {
    condition     = helm_release.cluster.repository == "https://cloudnative-pg.github.io/charts" && helm_release.cluster.chart == "cluster" && helm_release.cluster.version == "0.9.0"
    error_message = "the Cluster isn't chart cluster 0.9.0 from cloudnative-pg.github.io"
  }

  assert {
    condition     = helm_release.cluster.namespace == "postgres"
    error_message = "the Cluster is in ${helm_release.cluster.namespace}, not postgres"
  }

  assert {
    # The operator names the Cluster's Services after it: postgres-rw.
    condition     = yamldecode(helm_release.cluster.values[0]).fullnameOverride == "postgres"
    error_message = "the Cluster isn't named postgres, so its Service isn't postgres-rw"
  }

  assert {
    condition     = yamldecode(helm_release.cluster.values[0]).cluster.instances == 1
    error_message = "the Cluster doesn't run exactly one instance"
  }

  assert {
    condition     = yamldecode(helm_release.cluster.values[0]).cluster.storage.size == "50Gi"
    error_message = "the volume isn't storage_size"
  }

  assert {
    condition = [for role in yamldecode(helm_release.cluster.values[0]).cluster.roles : role if role.name == "provisioner"] == [{
      name           = "provisioner"
      ensure         = "present"
      login          = true
      createdb       = true
      createrole     = true
      superuser      = false
      passwordSecret = { name = "provisioner" }
    }]
    error_message = "the provisioner role isn't LOGIN CREATEDB CREATEROLE, not superuser, with its password from the Secret provisioner"
  }
}

run "provisioner_has_its_own_database" {
  # CloudNativePG revokes PUBLIC's CONNECT on postgres and template1, so the
  # role needs a database of its own to sign in to.
  assert {
    condition     = yamldecode(helm_release.cluster.values[0]).databases == [{ name = "provisioner", owner = "provisioner" }]
    error_message = "the chart doesn't declare the database provisioner, owned by the role"
  }
}

run "no_superuser_access" {
  # Instances make their roles and databases as provisioner; nothing signs in
  # as postgres.
  assert {
    condition     = yamldecode(helm_release.cluster.values[0]).cluster.enableSuperuserAccess == false
    error_message = "superuser access is on"
  }
}

run "password_from_random_password" {
  # random_password keeps its result in state, so a re-apply never changes
  # the role's password under the instances that use it.
  assert {
    condition     = nonsensitive(kubernetes_secret_v1.provisioner.data.password == random_password.provisioner.result)
    error_message = "the Secret's password isn't random_password.provisioner"
  }

  assert {
    # CloudNativePG refuses a managed role's Secret whose username isn't the
    # role's name.
    condition     = nonsensitive(kubernetes_secret_v1.provisioner.data.username) == "provisioner"
    error_message = "the Secret's username isn't provisioner"
  }
}

run "secret_is_basic_auth" {
  # The only Secret type CloudNativePG reads a managed role's password from.
  assert {
    condition     = kubernetes_secret_v1.provisioner.type == "kubernetes.io/basic-auth" && kubernetes_secret_v1.provisioner.metadata[0].namespace == "postgres"
    error_message = "the provisioner Secret isn't a basic-auth Secret in postgres"
  }
}

run "apply_waits_for_the_provisioner_to_sign_in" {
  # Helm counts the Cluster ready once the API server takes it, so only a
  # sign-in proves Postgres is up with the role's password before the apply
  # reports success.
  assert {
    condition     = kubernetes_job_v1.provisioner_signs_in.wait_for_completion == true
    error_message = "the apply doesn't wait for the sign-in Job"
  }

  assert {
    condition = {
      for e in kubernetes_job_v1.provisioner_signs_in.spec[0].template[0].spec[0].container[0].env : e.name => e.value if e.name != "PGPASSWORD"
      } == {
      PGHOST     = "postgres-rw.postgres.svc.cluster.local"
      PGUSER     = "provisioner"
      PGDATABASE = "provisioner"
    }
    error_message = "the Job doesn't sign in to postgres-rw as provisioner, to its own database"
  }

  assert {
    condition = [
      for e in kubernetes_job_v1.provisioner_signs_in.spec[0].template[0].spec[0].container[0].env :
      "${e.value_from[0].secret_key_ref[0].name}/${e.value_from[0].secret_key_ref[0].key}" if e.name == "PGPASSWORD"
    ] == ["provisioner/password"]
    error_message = "the Job's password isn't the Secret provisioner's"
  }
}

run "outputs_name_the_service_and_secret" {
  # What each instance's provisioning reads to reach its database.
  assert {
    condition     = output.host == "postgres-rw.postgres.svc.cluster.local"
    error_message = "host is ${output.host}"
  }

  assert {
    condition     = output.provisioner_secret == "postgres/provisioner"
    error_message = "provisioner_secret is ${output.provisioner_secret}"
  }
}

run "major_version_pinned" {
  # A chart bump that changed its default major would upgrade the only copy
  # of every instance's data in place, with no backup to go back to.
  assert {
    condition     = yamldecode(helm_release.cluster.values[0]).version.postgresql == "16"
    error_message = "Postgres's major version isn't pinned to 16"
  }

  assert {
    condition     = kubernetes_job_v1.provisioner_signs_in.spec[0].template[0].spec[0].container[0].image == "ghcr.io/cloudnative-pg/postgresql:16"
    error_message = "the sign-in check's psql isn't the cluster's major"
  }
}

run "waits_for_a_cold_pull" {
  # Helm's default wait is 5 minutes. On the Proxmox cluster, a node pulling
  # several images at once took 4m55s for CloudNativePG's 40 MB operator, and
  # Helm marked the release failed seconds before the pod started.
  assert {
    condition     = helm_release.operator.timeout == 900
    error_message = "helm_release.operator waits ${helm_release.operator.timeout}s, not 900"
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
