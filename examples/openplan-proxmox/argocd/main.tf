# Its own resource rather than Helm's create_namespace, which a destroy would
# leave behind.
resource "kubernetes_namespace_v1" "argocd" {
  metadata {
    name = "argocd"
  }
}

# Argo CD deploys every openplan instance on the cluster; this installs it and
# nothing else. Its Applications come later, from git. Settings follow the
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
    # Its own Dex goes unused, and notifications and the ApplicationSet
    # controller wait for the previews.
    dex            = { enabled = false }
    notifications  = { enabled = false }
    applicationSet = { replicas = 0 }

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
