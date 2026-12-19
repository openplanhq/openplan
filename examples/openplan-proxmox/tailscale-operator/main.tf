# Its own resource rather than Helm's create_namespace, which a destroy would
# leave behind.
resource "kubernetes_namespace_v1" "tailscale" {
  metadata {
    name = "tailscale"
  }
}

# Serves loadBalancerClass: tailscale, which puts Traefik on the tailnet.
# Destroy Traefik first. The operator puts a finalizer on the Services it
# exposes and removes their devices; with it gone first, Traefik's Service
# never finishes deleting, its namespace stays Terminating, traefik's destroy
# times out, and the device stays in the tailnet.
resource "helm_release" "tailscale_operator" {
  name       = "tailscale-operator"
  repository = "https://pkgs.tailscale.com/helmcharts"
  chart      = "tailscale-operator"
  version    = "1.106.6"
  namespace  = kubernetes_namespace_v1.tailscale.metadata[0].name

  # A cold node pulls the chart's images first. Helm's default 5-minute wait
  # ran out on this cluster for CloudNativePG's operator, seconds before its
  # pod started, while its node was pulling Argo CD's images.
  timeout = 900

  values = [yamlencode({
    # So the operator's own device is recognisable in the admin console.
    operatorConfig = { hostname = "openplan-k8s-operator" }
  })]

  set_sensitive = [
    { name = "oauth.clientId", value = var.tailscale_oauth_client_id },
    { name = "oauth.clientSecret", value = var.tailscale_oauth_client_secret },
  ]
}
