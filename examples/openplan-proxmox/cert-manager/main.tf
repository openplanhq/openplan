# Its own resource rather than Helm's create_namespace, which a destroy would
# leave behind.
resource "kubernetes_namespace_v1" "cert_manager" {
  metadata {
    name = "cert-manager"
  }
}

resource "helm_release" "cert_manager" {
  name       = "cert-manager"
  repository = "https://charts.jetstack.io"
  chart      = "cert-manager"
  version    = "v1.21.3"
  namespace  = kubernetes_namespace_v1.cert_manager.metadata[0].name

  # A cold node pulls the chart's images first. Helm's default 5-minute wait
  # ran out on this cluster for CloudNativePG's operator, seconds before its
  # pod started, while its node was pulling Argo CD's images.
  timeout = 900

  values = [yamlencode({
    crds = { enabled = true }
  })]
}

# A ClusterIssuer reads its Secrets from cert-manager's own namespace.
resource "kubernetes_secret_v1" "cloudflare" {
  metadata {
    name      = "cloudflare-api-token"
    namespace = kubernetes_namespace_v1.cert_manager.metadata[0].name
  }

  data = {
    api-token = var.cloudflare_api_token
  }
}

# Through a local chart, not kubernetes_manifest: the ClusterIssuer's CRD
# doesn't exist until cert-manager's release does, and kubernetes_manifest
# needs it at plan, so a first plan on a fresh cluster would fail.
resource "helm_release" "issuer" {
  name      = "letsencrypt-issuer"
  chart     = "${path.module}/charts/issuer"
  namespace = kubernetes_namespace_v1.cert_manager.metadata[0].name

  values = [yamlencode({
    name       = "letsencrypt"
    email      = var.acme_email
    secretName = kubernetes_secret_v1.cloudflare.metadata[0].name
    secretKey  = "api-token"
  })]

  depends_on = [helm_release.cert_manager]
}
