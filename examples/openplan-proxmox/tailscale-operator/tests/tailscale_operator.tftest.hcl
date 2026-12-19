mock_provider "kubernetes" {}
mock_provider "helm" {}

variables {
  cluster_workspace             = "openplan-cluster"
  state_bucket                  = "openplan-state"
  tailscale_oauth_client_id     = "ts-client-id"
  tailscale_oauth_client_secret = "tskey-client-secret"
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

run "chart_pinned" {
  assert {
    condition     = helm_release.tailscale_operator.repository == "https://pkgs.tailscale.com/helmcharts" && helm_release.tailscale_operator.chart == "tailscale-operator" && helm_release.tailscale_operator.version == "1.106.6"
    error_message = "the operator isn't chart 1.106.6 from pkgs.tailscale.com"
  }

  assert {
    condition     = helm_release.tailscale_operator.namespace == "tailscale"
    error_message = "the operator isn't in the namespace tailscale"
  }
}

run "oauth_through_set_sensitive" {
  assert {
    condition     = toset(nonsensitive([for s in helm_release.tailscale_operator.set_sensitive : s.name])) == toset(["oauth.clientId", "oauth.clientSecret"])
    error_message = "the OAuth client doesn't go through set_sensitive"
  }
}

run "oauth_not_in_values" {
  # A release's values show in plan and apply logs; set_sensitive doesn't.
  assert {
    condition     = !strcontains(join("\n", helm_release.tailscale_operator.values), "ts-client-id") && !strcontains(join("\n", helm_release.tailscale_operator.values), "tskey-client-secret")
    error_message = "the OAuth client is in the release's values"
  }
}

run "recognisable_in_the_tailnet" {
  assert {
    condition     = yamldecode(helm_release.tailscale_operator.values[0]).operatorConfig.hostname == "openplan-k8s-operator"
    error_message = "the operator's tailnet device isn't named openplan-k8s-operator"
  }
}

run "missing_tailscale_oauth_client_secret_fails" {
  command = plan

  variables {
    tailscale_oauth_client_secret = null
  }

  expect_failures = [var.tailscale_oauth_client_secret]
}

run "waits_for_a_cold_pull" {
  # Helm's default wait is 5 minutes. On the Proxmox cluster, a node pulling
  # several images at once took 4m55s for CloudNativePG's 40 MB operator, and
  # Helm marked the release failed seconds before the pod started.
  assert {
    condition     = helm_release.tailscale_operator.timeout == 900
    error_message = "helm_release.tailscale_operator waits ${helm_release.tailscale_operator.timeout}s, not 900"
  }
}
