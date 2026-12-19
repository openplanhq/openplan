mock_provider "kubernetes" {}
mock_provider "helm" {}

variables {
  cluster_workspace    = "openplan-cluster"
  state_bucket         = "openplan-state"
  acme_email           = "ops@example.com"
  cloudflare_api_token = "cf-token-123"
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
    condition     = helm_release.cert_manager.repository == "https://charts.jetstack.io" && helm_release.cert_manager.chart == "cert-manager" && helm_release.cert_manager.version == "v1.21.3"
    error_message = "cert-manager isn't chart v1.21.3 from charts.jetstack.io"
  }

  assert {
    condition     = helm_release.cert_manager.namespace == "cert-manager"
    error_message = "cert-manager isn't in its own namespace"
  }

  assert {
    # The issuer's ClusterIssuer kind comes from these CRDs.
    condition     = yamldecode(helm_release.cert_manager.values[0]).crds.enabled == true
    error_message = "cert-manager's CRDs aren't installed with it"
  }
}

run "issuer_through_helm" {
  # Through a chart, so the first plan doesn't need the ClusterIssuer CRD.
  assert {
    condition     = endswith(helm_release.issuer.chart, "charts/issuer")
    error_message = "the issuer isn't the module's own chart: ${helm_release.issuer.chart}"
  }

  assert {
    condition     = yamldecode(helm_release.issuer.values[0]).name == "letsencrypt" && yamldecode(helm_release.issuer.values[0]).email == "ops@example.com"
    error_message = "the issuer isn't letsencrypt for acme_email"
  }

  assert {
    condition     = yamldecode(helm_release.issuer.values[0]).secretName == "cloudflare-api-token"
    error_message = "the issuer doesn't read the Cloudflare token's Secret"
  }
}

run "token_in_a_secret" {
  assert {
    condition     = kubernetes_secret_v1.cloudflare.metadata[0].namespace == "cert-manager" && kubernetes_secret_v1.cloudflare.metadata[0].name == "cloudflare-api-token"
    error_message = "the Cloudflare token isn't the Secret cert-manager/cloudflare-api-token"
  }
}

run "token_not_in_values" {
  # A release's values show in plan and apply logs; a Secret's data doesn't.
  assert {
    condition     = !strcontains(join("\n", concat(helm_release.cert_manager.values, helm_release.issuer.values)), "cf-token-123")
    error_message = "the Cloudflare token is in a release's values"
  }
}

run "missing_cloudflare_api_token_fails" {
  command = plan

  variables {
    cloudflare_api_token = null
  }

  expect_failures = [var.cloudflare_api_token]
}

run "waits_for_a_cold_pull" {
  # Helm's default wait is 5 minutes. On the Proxmox cluster, a node pulling
  # several images at once took 4m55s for CloudNativePG's 40 MB operator, and
  # Helm marked the release failed seconds before the pod started.
  assert {
    condition     = helm_release.cert_manager.timeout == 900
    error_message = "helm_release.cert_manager waits ${helm_release.cert_manager.timeout}s, not 900"
  }
}
