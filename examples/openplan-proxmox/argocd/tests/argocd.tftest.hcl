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

run "chart_matches_docker_desktop" {
  # deploy/docker-desktop/argocd/apps/argocd.yaml pins the same version.
  assert {
    condition     = helm_release.argocd.repository == "https://argoproj.github.io/argo-helm" && helm_release.argocd.chart == "argo-cd" && helm_release.argocd.version == "10.11.6"
    error_message = "Argo CD isn't chart 10.11.6 from argoproj.github.io"
  }

  assert {
    condition     = helm_release.argocd.namespace == "argocd"
    error_message = "Argo CD isn't in the namespace argocd"
  }
}

run "ui_behind_traefik" {
  assert {
    condition     = yamldecode(helm_release.argocd.values[0]).server.ingress.hostname == "argocd.live.openplan.run" && yamldecode(helm_release.argocd.values[0]).server.ingress.ingressClassName == "traefik"
    error_message = "Argo CD's UI isn't at argocd.live.openplan.run through Traefik"
  }

  assert {
    # Traefik's default certificate covers *.live.openplan.run.
    condition     = yamldecode(helm_release.argocd.values[0]).server.ingress.tls == false
    error_message = "Argo CD's Ingress asks for a TLS Secret of its own"
  }

  assert {
    # Traefik terminates TLS, so the server speaks plain HTTP behind it.
    condition     = yamldecode(helm_release.argocd.values[0]).configs.params["server.insecure"] == true
    error_message = "Argo CD's server isn't plain HTTP behind Traefik"
  }
}

run "domain_drives_host" {
  variables {
    domain = "x.example.com"
  }

  assert {
    condition     = yamldecode(helm_release.argocd.values[0]).server.ingress.hostname == "argocd.x.example.com"
    error_message = "Argo CD's host doesn't follow domain"
  }
}

run "waits_for_a_cold_pull" {
  # Helm's default wait is 5 minutes. On the Proxmox cluster, a node pulling
  # several images at once took 4m55s for CloudNativePG's 40 MB operator, and
  # Helm marked the release failed seconds before the pod started.
  assert {
    condition     = helm_release.argocd.timeout == 900
    error_message = "helm_release.argocd waits ${helm_release.argocd.timeout}s, not 900"
  }
}
