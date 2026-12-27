# Every template on the cluster's stack reads its connection through this
# module, so what it hands back is what each one's providers sign in with.
variables {
  cluster_workspace = "openplan-cluster"
  state_bucket      = "openplan-state"
}

override_data {
  target = data.terraform_remote_state.cluster
  values = {
    outputs = {
      api_url                 = "https://10.10.10.10:6443"
      cluster_ca_data         = "Y2E="     # "ca"
      client_certificate_data = "Y2VydA==" # "cert"
      client_key_data         = "a2V5"     # "key"
    }
  }
}

run "decodes_cluster_state" {
  assert {
    condition     = output.host == "https://10.10.10.10:6443"
    error_message = "host is ${output.host}"
  }

  assert {
    condition     = output.cluster_ca_certificate == "ca" && output.client_certificate == "cert"
    error_message = "the CA or the client certificate isn't decoded from base64"
  }

  assert {
    condition     = nonsensitive(output.client_key) == "key"
    error_message = "the client key isn't decoded from base64"
  }
}

run "reads_the_workspace_given" {
  assert {
    condition     = data.terraform_remote_state.cluster.workspace == "openplan-cluster"
    error_message = "the cluster's state is read from workspace ${data.terraform_remote_state.cluster.workspace}"
  }

  assert {
    condition     = data.terraform_remote_state.cluster.config.bucket == "openplan-state"
    error_message = "the cluster's state is read from the wrong bucket"
  }
}

run "client_key_stays_sensitive" {
  # Every template's plan and apply logs print what isn't marked.
  assert {
    condition     = issensitive(output.client_key)
    error_message = "the client key reaches the caller unmarked"
  }
}

run "no_cluster_in_workspace_fails" {
  # A mistyped or not-yet-applied cluster workspace reads as an empty state.
  command = plan

  override_data {
    target = data.terraform_remote_state.cluster
    values = {
      outputs = {}
    }
  }

  expect_failures = [data.terraform_remote_state.cluster]
}
