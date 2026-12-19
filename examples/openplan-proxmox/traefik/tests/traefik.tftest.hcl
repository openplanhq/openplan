mock_provider "kubernetes" {}
mock_provider "helm" {}

variables {
  cluster_workspace = "openplan-cluster"
  state_bucket      = "openplan-state"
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
  # The version the Docker Desktop install runs.
  assert {
    condition     = helm_release.traefik.repository == "https://traefik.github.io/charts" && helm_release.traefik.chart == "traefik" && helm_release.traefik.version == "41.7.0"
    error_message = "Traefik isn't chart 41.7.0 from traefik.github.io"
  }

  assert {
    # The dns template rewrites names to traefik.traefik.svc.
    condition     = helm_release.traefik.name == "traefik" && helm_release.traefik.namespace == "traefik"
    error_message = "Traefik isn't the release traefik in the namespace traefik"
  }

  assert {
    condition     = output.service == "traefik.traefik.svc.cluster.local"
    error_message = "service is ${output.service}"
  }
}

run "certificate_through_helm" {
  # Through a chart, so the first plan doesn't need the Certificate CRD.
  assert {
    condition     = endswith(helm_release.certificate.chart, "charts/certificate") && helm_release.certificate.namespace == "traefik"
    error_message = "the certificate isn't the module's own chart in traefik"
  }

  assert {
    condition     = yamldecode(helm_release.certificate.values[0]).secretName == "live-openplan-run-tls"
    error_message = "the certificate's Secret isn't live-openplan-run-tls"
  }

  assert {
    condition     = yamldecode(helm_release.certificate.values[0]).dnsNames == ["live.openplan.run", "*.live.openplan.run"]
    error_message = "the certificate doesn't cover live.openplan.run and the names under it"
  }

  assert {
    condition     = yamldecode(helm_release.certificate.values[0]).issuer == "letsencrypt"
    error_message = "the certificate isn't issued by the letsencrypt ClusterIssuer"
  }
}

run "default_certificate" {
  # Every instance's Ingress gets it without a TLS Secret of its own.
  assert {
    condition     = yamldecode(helm_release.traefik.values[0]).tlsStore.default.defaultCertificate.secretName == "live-openplan-run-tls"
    error_message = "Traefik's default certificate isn't live-openplan-run-tls"
  }
}

run "tailnet_only" {
  assert {
    condition     = yamldecode(helm_release.traefik.values[0]).service.spec.loadBalancerClass == "tailscale"
    error_message = "Traefik's Service isn't on the tailnet"
  }

  assert {
    condition     = yamldecode(helm_release.traefik.values[0]).service.annotations["tailscale.com/hostname"] == "openplan"
    error_message = "Traefik's tailnet device isn't named openplan"
  }

  assert {
    # A LoadBalancer Service opens NodePorts on every node by default, which
    # the LAN can reach; the operator's proxy needs only the ClusterIP.
    condition     = yamldecode(helm_release.traefik.values[0]).service.spec.allocateLoadBalancerNodePorts == false
    error_message = "Traefik's Service opens NodePorts, reachable off the tailnet"
  }
}

run "tls_store_honoured" {
  # Without its CRDs or the CRD provider, Traefik ignores the TLSStore and
  # serves its self-signed certificate to every instance, and the apply
  # still succeeds.
  assert {
    condition     = !helm_release.traefik.skip_crds && try(yamldecode(helm_release.traefik.values[0]).providers.kubernetesCRD.enabled, true)
    error_message = "Traefik won't read the TLSStore: its CRDs are skipped or the CRD provider is off"
  }
}

run "redirects_to_https" {
  # Over HTTP the browser drops the Secure sign-in cookies.
  assert {
    condition     = yamldecode(helm_release.traefik.values[0]).ports.web.http.redirections.entryPoint == { to = "websecure", scheme = "https" }
    error_message = "Traefik doesn't redirect HTTP to HTTPS"
  }
}

run "domain_drives_names" {
  variables {
    domain = "x.example.com"
  }

  assert {
    condition     = yamldecode(helm_release.certificate.values[0]).dnsNames == ["x.example.com", "*.x.example.com"]
    error_message = "the certificate's names don't follow domain"
  }
}

run "waits_for_a_cold_pull" {
  # Helm's default wait is 5 minutes. On the Proxmox cluster, a node pulling
  # several images at once took 4m55s for CloudNativePG's 40 MB operator, and
  # Helm marked the release failed seconds before the pod started.
  assert {
    condition     = helm_release.traefik.timeout == 900
    error_message = "helm_release.traefik waits ${helm_release.traefik.timeout}s, not 900"
  }
}
