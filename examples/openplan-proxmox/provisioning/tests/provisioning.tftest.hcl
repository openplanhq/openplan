# What the postgres and minio templates wrote, as the data sources read it at
# plan. A run's own override_data stands in for a source that's missing or
# incomplete; overrides here, rather than at the file's top level, give way
# to a run's without a warning.
mock_provider "kubernetes" {
  override_data {
    target = data.kubernetes_secret_v1.postgres_provisioner
    values = {
      data = {
        username = "provisioner"
        password = "pg-password"
      }
    }
  }

  override_data {
    target = data.kubernetes_secret_v1.minio_root
    values = {
      data = {
        MINIO_ROOT_USER     = "openplan"
        MINIO_ROOT_PASSWORD = "minio-password"
      }
    }
  }
}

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

run "copies_postgres_provisioner" {
  # The setup Jobs run in openplan-provisioning, and a pod reads a Secret
  # only from its own namespace.
  assert {
    condition     = data.kubernetes_secret_v1.postgres_provisioner.metadata[0].namespace == "postgres" && data.kubernetes_secret_v1.postgres_provisioner.metadata[0].name == "provisioner"
    error_message = "the source isn't the postgres template's Secret postgres/provisioner"
  }

  assert {
    condition     = kubernetes_secret_v1.postgres_provisioner.metadata[0].namespace == "openplan-provisioning" && kubernetes_secret_v1.postgres_provisioner.metadata[0].name == "postgres-provisioner"
    error_message = "the copy isn't openplan-provisioning/postgres-provisioner"
  }

  assert {
    # host is the postgres template's host output, which the Jobs can't read.
    condition = nonsensitive(kubernetes_secret_v1.postgres_provisioner.data) == tomap({
      username = "provisioner"
      password = "pg-password"
      host     = "postgres-rw.postgres.svc.cluster.local"
    })
    error_message = "the copy doesn't hold exactly the source's username and password and the host postgres-rw.postgres.svc.cluster.local"
  }
}

run "copies_minio_root" {
  assert {
    condition     = data.kubernetes_secret_v1.minio_root.metadata[0].namespace == "minio" && data.kubernetes_secret_v1.minio_root.metadata[0].name == "minio-root"
    error_message = "the source isn't the minio template's Secret minio/minio-root"
  }

  assert {
    condition     = kubernetes_secret_v1.minio_root.metadata[0].namespace == "openplan-provisioning" && kubernetes_secret_v1.minio_root.metadata[0].name == "minio-root"
    error_message = "the copy isn't openplan-provisioning/minio-root"
  }

  assert {
    # endpoint is the minio template's endpoint output.
    condition = nonsensitive(kubernetes_secret_v1.minio_root.data) == tomap({
      user     = "openplan"
      password = "minio-password"
      endpoint = "http://minio.minio.svc.cluster.local:9000"
    })
    error_message = "the copy doesn't hold exactly the source's root user and password and the endpoint http://minio.minio.svc.cluster.local:9000"
  }
}

run "service_account_can_write_secrets" {
  # Each instance's setup Job writes the instance's Secret into the
  # instance's namespace, creating the namespace if it must.
  assert {
    condition     = kubernetes_service_account_v1.provisioner.metadata[0].namespace == "openplan-provisioning" && kubernetes_service_account_v1.provisioner.metadata[0].name == "openplan-provisioner"
    error_message = "the service account isn't openplan-provisioning/openplan-provisioner"
  }

  assert {
    # Every group/resource:verb the ClusterRole grants; the core group is "".
    condition = toset(flatten([
      for rule in kubernetes_cluster_role_v1.provisioner.rule : [
        for group in rule.api_groups : [
          for resource in rule.resources : [
            for verb in rule.verbs : "${group}/${resource}:${verb}"
          ]
        ]
      ]
      ])) == toset([
      "/secrets:get", "/secrets:create", "/secrets:update", "/secrets:patch", "/secrets:delete",
      "/namespaces:get", "/namespaces:create",
      "apps/deployments:get", "apps/deployments:patch",
    ])
    error_message = "the ClusterRole doesn't grant exactly get/create/update/patch/delete on secrets, get/create on namespaces and get/patch on deployments"
  }

  assert {
    # Restarting Dex after a password change is the only reason to touch a
    # Deployment, so no other one can be patched.
    # As JSON: HCL's == tells a list from a tuple holding the same strings.
    condition = jsonencode([
      for rule in kubernetes_cluster_role_v1.provisioner.rule : rule.resource_names if contains(rule.resources, "deployments")
    ]) == jsonencode([["dex"]])
    error_message = "the ClusterRole can patch Deployments other than dex"
  }

  assert {
    condition     = kubernetes_cluster_role_v1.provisioner.metadata[0].name == "openplan-provisioner" && kubernetes_cluster_role_binding_v1.provisioner.role_ref[0].kind == "ClusterRole" && kubernetes_cluster_role_binding_v1.provisioner.role_ref[0].name == "openplan-provisioner"
    error_message = "the binding doesn't bind the ClusterRole openplan-provisioner"
  }

  assert {
    condition = [
      for subject in kubernetes_cluster_role_binding_v1.provisioner.subject : "${subject.kind}/${subject.namespace}/${subject.name}"
    ] == ["ServiceAccount/openplan-provisioning/openplan-provisioner"]
    error_message = "the binding's only subject isn't the ServiceAccount openplan-provisioning/openplan-provisioner"
  }
}

run "missing_postgres_source_fails" {
  # The provider reads a Secret that doesn't exist as null data, not an
  # error: without the precondition, the plan would fail on a missing key
  # without saying which template to apply.
  command = plan

  override_data {
    target = data.kubernetes_secret_v1.postgres_provisioner
    values = {
      data = null
    }
  }

  expect_failures = [kubernetes_secret_v1.postgres_provisioner]
}

run "postgres_source_without_its_password_fails" {
  command = plan

  override_data {
    target = data.kubernetes_secret_v1.postgres_provisioner
    values = {
      data = {
        username = "provisioner"
      }
    }
  }

  expect_failures = [kubernetes_secret_v1.postgres_provisioner]
}

run "missing_minio_source_fails" {
  command = plan

  override_data {
    target = data.kubernetes_secret_v1.minio_root
    values = {
      data = null
    }
  }

  expect_failures = [kubernetes_secret_v1.minio_root]
}

run "minio_source_with_an_empty_password_fails" {
  # A key that's there but empty can't sign in either.
  command = plan

  override_data {
    target = data.kubernetes_secret_v1.minio_root
    values = {
      data = {
        MINIO_ROOT_USER     = "openplan"
        MINIO_ROOT_PASSWORD = ""
      }
    }
  }

  expect_failures = [kubernetes_secret_v1.minio_root]
}

run "outputs_name_the_secrets_and_service_account" {
  # What an operator reads to find what each instance's Jobs use.
  assert {
    condition     = output.postgres_secret == "openplan-provisioning/postgres-provisioner"
    error_message = "postgres_secret is ${output.postgres_secret}"
  }

  assert {
    condition     = output.minio_secret == "openplan-provisioning/minio-root"
    error_message = "minio_secret is ${output.minio_secret}"
  }

  assert {
    condition     = output.service_account == "openplan-provisioning/openplan-provisioner"
    error_message = "service_account is ${output.service_account}"
  }
}

run "admin_password_stored" {
  # Every instance's setup Job reads it from here, so prod and each preview
  # share one admin password that agents can be given.
  variables {
    admin_password = "correct-horse-battery-staple"
  }

  assert {
    condition     = length(kubernetes_secret_v1.admin_login) == 1 && kubernetes_secret_v1.admin_login[0].metadata[0].name == "admin-login" && kubernetes_secret_v1.admin_login[0].metadata[0].namespace == "openplan-provisioning"
    error_message = "the admin password isn't the Secret openplan-provisioning/admin-login"
  }

  assert {
    condition     = nonsensitive(kubernetes_secret_v1.admin_login[0].data.password) == "correct-horse-battery-staple"
    error_message = "the Secret's password key isn't admin_password"
  }
}

run "no_admin_password_no_secret" {
  # Without it, each instance keeps its own random password.
  assert {
    condition     = length(kubernetes_secret_v1.admin_login) == 0
    error_message = "an admin-login Secret exists with no admin_password"
  }
}

run "github_client_secret_stored" {
  # Every instance's setup Job copies it to its Dex, so prod and each preview
  # sign in with one GitHub OAuth app (#956).
  variables {
    github_client_secret = "0123456789abcdef0123456789abcdef01234567"
  }

  assert {
    condition     = length(kubernetes_secret_v1.github_login) == 1 && kubernetes_secret_v1.github_login[0].metadata[0].name == "github-login" && kubernetes_secret_v1.github_login[0].metadata[0].namespace == "openplan-provisioning"
    error_message = "the GitHub client secret isn't the Secret openplan-provisioning/github-login"
  }

  assert {
    condition     = nonsensitive(kubernetes_secret_v1.github_login[0].data["client-secret"]) == "0123456789abcdef0123456789abcdef01234567"
    error_message = "the Secret's client-secret key isn't github_client_secret"
  }
}

run "no_github_client_secret_no_secret" {
  # Without it, instances keep only the password sign-in.
  assert {
    condition     = length(kubernetes_secret_v1.github_login) == 0
    error_message = "a github-login Secret exists with no github_client_secret"
  }
}

run "short_admin_password_refused" {
  # It opens prod and every preview as admin@openplan.local.
  command = plan

  variables {
    admin_password = "too-short"
  }

  expect_failures = [var.admin_password]
}

run "long_admin_password_refused" {
  # bcrypt reads only 72 bytes, and htpasswd refuses long ones outright.
  command = plan

  variables {
    admin_password = "0123456789012345678901234567890123456789012345678901234567890123456789012"
  }

  expect_failures = [var.admin_password]
}
