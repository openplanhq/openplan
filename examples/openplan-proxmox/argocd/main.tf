# Its own resource rather than Helm's create_namespace, which a destroy would
# leave behind.
resource "kubernetes_namespace_v1" "argocd" {
  metadata {
    name = "argocd"
  }
}

# Argo CD deploys every openplan instance on the cluster; this installs it and
# the one Application below. Every other Application comes from git. Settings follow the
# Docker Desktop install's (deploy/docker-desktop/argocd/argocd-values.yaml).
resource "helm_release" "argocd" {
  name       = "argocd"
  repository = "https://argoproj.github.io/argo-helm"
  chart      = "argo-cd"
  version    = "10.11.6"
  namespace  = kubernetes_namespace_v1.argocd.metadata[0].name

  # A cold node pulls the chart's images first. Helm's default 5-minute wait
  # ran out on this cluster for CloudNativePG's operator, seconds before its
  # pod started, while its node was pulling Argo CD's images.
  timeout = 900

  values = [yamlencode({
    # Its own Dex goes unused, and notifications wait for the previews'
    # GitHub link. The ApplicationSet controller expands the previews.
    dex            = { enabled = false }
    notifications  = { enabled = false }
    applicationSet = { replicas = 1 }

    # Without the keep policy off, a destroy leaves Argo CD's CRDs behind.
    crds = { keep = false }

    # Traefik terminates TLS with its default certificate, so the server
    # speaks plain HTTP behind it and its Ingress names no Secret.
    configs = { params = { "server.insecure" = true } }
    server = {
      ingress = {
        enabled          = true
        ingressClassName = "traefik"
        hostname         = "argocd.${var.domain}"
        tls              = false
      }
    }
  })]
}

# The token the previews' pull-request generator lists PRs with, where
# deploy/proxmox/argocd/apps/previews.yaml looks for it. Always made: the
# generator errors on a missing Secret, but reads an empty token as
# unauthenticated, which GitHub allows 60 requests an hour from the
# cluster's address; polling every 2 minutes uses half of them.
resource "kubernetes_secret_v1" "github_token" {
  metadata {
    name      = "github-token"
    namespace = kubernetes_namespace_v1.argocd.metadata[0].name
  }

  data = {
    token = var.github_token == null ? "" : var.github_token
  }
}

# The root Application: Argo CD can't register its first Application itself,
# so openplan does, and Argo CD runs whatever deploy/proxmox/argocd/apps holds,
# prod's Application first. Through a chart, because the Application CRD
# doesn't exist at a fresh cluster's first plan.
#
# No finalizer, here or on prod's: deleting an Application leaves what it
# deployed running. A destroy removes Argo CD's CRDs with its controller, and
# a finalizer left waiting on that controller would never clear.
resource "helm_release" "apps" {
  name       = "argocd-apps"
  repository = "https://argoproj.github.io/argo-helm"
  chart      = "argocd-apps"
  version    = "2.0.10"
  namespace  = kubernetes_namespace_v1.argocd.metadata[0].name

  values = [yamlencode({
    applications = {
      "openplan-proxmox" = {
        namespace = "argocd"
        project   = "default"
        source = {
          repoURL        = "https://github.com/openplanhq/openplan.git"
          targetRevision = var.apps_revision
          path           = "deploy/proxmox/argocd/apps"
        }
        destination = {
          server    = "https://kubernetes.default.svc"
          namespace = "argocd"
        }
        syncPolicy = { automated = { prune = true, selfHeal = true } }
      }
    }
  })]

  depends_on = [helm_release.argocd]
}
