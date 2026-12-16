mock_provider "kubernetes" {}
mock_provider "helm" {}

variables {
  kube_host                    = "https://10.10.10.10:6443"
  kube_cluster_ca_data         = "Y2E="
  kube_client_certificate_data = "Y2VydA=="
  kube_client_key_data         = "a2V5"
}

run "traefik_pinned" {
  # The version the evaluation harness runs, the same on every cluster.
  assert {
    condition     = helm_release.traefik.repository == "https://traefik.github.io/charts" && helm_release.traefik.chart == "traefik" && helm_release.traefik.version == "41.7.0"
    error_message = "Traefik isn't chart 41.7.0 from traefik.github.io"
  }
}

run "traefik_in_its_namespace" {
  # Every environment's CoreDNS rewrite points at traefik.traefik.svc.
  assert {
    condition     = helm_release.traefik.namespace == "traefik" && helm_release.traefik.name == "traefik"
    error_message = "Traefik isn't the release traefik in the namespace traefik"
  }

  assert {
    condition     = output.traefik_service == "traefik.traefik.svc.cluster.local"
    error_message = "traefik_service is ${output.traefik_service}"
  }
}

run "traefik_redirects_to_https" {
  # Over HTTP the browser drops the Secure sign-in cookies.
  assert {
    condition     = yamldecode(helm_release.traefik.values[0]).ports.web.http.redirections.entryPoint == { to = "websecure", scheme = "https" }
    error_message = "Traefik doesn't redirect HTTP to HTTPS"
  }
}

run "dns_k3s_makes_an_empty_configmap" {
  # Each environment writes its own key; this module writes none.
  assert {
    condition     = kubernetes_config_map_v1.coredns_custom[0].metadata[0].name == "coredns-custom" && kubernetes_config_map_v1.coredns_custom[0].metadata[0].namespace == "kube-system"
    error_message = "dns_mode k3s must make kube-system/coredns-custom"
  }

  assert {
    condition     = length(kubernetes_config_map_v1.coredns_custom[0].data) == 0
    error_message = "coredns-custom must start empty: its keys are the environments'"
  }
}

run "dns_none" {
  variables {
    dns_mode = "none"
  }

  assert {
    condition     = length(kubernetes_config_map_v1.coredns_custom) == 0
    error_message = "dns_mode none must leave CoreDNS alone"
  }
}

# adopt_existing isn't tested here: tofu test can't plan an import against a
# mock provider (OpenTofu 1.12 panics in the test provider's import).

run "bad_dns_mode_fails" {
  command = plan

  variables {
    dns_mode = "coredns"
  }

  expect_failures = [var.dns_mode]
}

run "connection_from_cluster_state" {
  override_data {
    target = data.terraform_remote_state.cluster
    values = {
      outputs = {
        api_url                 = "https://10.10.10.10:6443"
        cluster_ca_data         = "Y2E="
        client_certificate_data = "Y2VydA=="
        client_key_data         = "a2V5"
      }
    }
  }

  variables {
    cluster_workspace            = "mtp_acme_dev_cluster_ab12cd34"
    state_bucket                 = "openplan-state"
    kube_host                    = null
    kube_cluster_ca_data         = null
    kube_client_certificate_data = null
    kube_client_key_data         = null
  }

  assert {
    condition     = local.kube.host == "https://10.10.10.10:6443" && local.kube.client_key == "key"
    error_message = "the connection isn't taken from the cluster's state"
  }
}

run "cluster_workspace_needs_bucket" {
  command = plan

  variables {
    cluster_workspace = "mtp_acme_dev_cluster_ab12cd34"
  }

  expect_failures = [var.state_bucket]
}

run "no_connection_fails" {
  command = plan

  variables {
    kube_host                    = null
    kube_cluster_ca_data         = null
    kube_client_certificate_data = null
    kube_client_key_data         = null
  }

  expect_failures = [var.kube_host, var.kube_cluster_ca_data, var.kube_client_certificate_data, var.kube_client_key_data]
}
