locals {
  # cert-manager writes the certificate here; Traefik serves it by default.
  tls_secret = "${replace(var.domain, ".", "-")}-tls"
}

# Its own resource rather than Helm's create_namespace, which a destroy would
# leave behind.
resource "kubernetes_namespace_v1" "traefik" {
  metadata {
    name = "traefik"
  }
}

# One certificate for the name and every name under it, in Traefik's
# namespace: an Ingress can only name a Secret in its own namespace, so each
# instance would otherwise need a copy. Through a local chart, not
# kubernetes_manifest, which needs the Certificate CRD at plan.
resource "helm_release" "certificate" {
  name      = "certificate"
  chart     = "${path.module}/charts/certificate"
  namespace = kubernetes_namespace_v1.traefik.metadata[0].name

  values = [yamlencode({
    name       = replace(var.domain, ".", "-")
    secretName = local.tls_secret
    dnsNames   = [var.domain, "*.${var.domain}"]
    issuer     = "letsencrypt"
  })]
}

# One Traefik for the whole cluster, shared by every openplan on it: each
# instance's Ingress names its own host, and Traefik routes by host. Pinned to
# what the Docker Desktop install runs. k3s's own is off (cluster template).
resource "helm_release" "traefik" {
  name       = "traefik"
  repository = "https://traefik.github.io/charts"
  chart      = "traefik"
  version    = "41.7.0"
  namespace  = kubernetes_namespace_v1.traefik.metadata[0].name

  # A cold node pulls the chart's images first. Helm's default 5-minute wait
  # ran out on this cluster for CloudNativePG's operator, seconds before its
  # pod started, while its node was pulling Argo CD's images.
  timeout = 900

  values = [yamlencode({
    ports = {
      web = {
        # Over HTTP the browser drops the Secure sign-in cookies, so sign-in
        # needs HTTPS.
        http = { redirections = { entryPoint = { to = "websecure", scheme = "https" } } }
      }
    }
    # A TLSStore (a CRD, so the chart's CRDs stay installed): every Ingress
    # without a Secret of its own gets this certificate.
    tlsStore = {
      default = { defaultCertificate = { secretName = local.tls_secret } }
    }
    # Reachable on the tailnet only, as the device "openplan": the Tailscale
    # operator serves this class through the ClusterIP. A LoadBalancer
    # Service would otherwise open NodePorts on every node, which the LAN
    # reaches.
    service = {
      annotations = { "tailscale.com/hostname" = "openplan" }
      spec        = { type = "LoadBalancer", loadBalancerClass = "tailscale", allocateLoadBalancerNodePorts = false }
    }
  })]

  depends_on = [helm_release.certificate]
}
