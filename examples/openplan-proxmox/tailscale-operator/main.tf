# Its own resource rather than Helm's create_namespace, which a destroy would
# leave behind.
resource "kubernetes_namespace_v1" "tailscale" {
  metadata {
    name = "tailscale"
  }
}

# Serves loadBalancerClass: tailscale, which puts Traefik on the tailnet.
# Destroy Traefik first: with the operator gone, nothing removes Traefik's
# device from the tailnet.
resource "helm_release" "tailscale_operator" {
  name       = "tailscale-operator"
  repository = "https://pkgs.tailscale.com/helmcharts"
  chart      = "tailscale-operator"
  version    = "1.106.6"
  namespace  = kubernetes_namespace_v1.tailscale.metadata[0].name

  values = [yamlencode({
    # So the operator's own device is recognisable in the admin console.
    operatorConfig = { hostname = "openplan-k8s-operator" }
  })]

  set_sensitive = [
    { name = "oauth.clientId", value = var.tailscale_oauth_client_id },
    { name = "oauth.clientSecret", value = var.tailscale_oauth_client_secret },
  ]
}
