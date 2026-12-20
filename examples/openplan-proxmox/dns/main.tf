# Traefik's Service, which the Tailscale operator gives a tailnet address.
data "kubernetes_service_v1" "traefik" {
  metadata {
    name      = "traefik"
    namespace = "traefik"
  }
}

locals {
  ingress = try(data.kubernetes_service_v1.traefik.status[0].load_balancer[0].ingress, [])
  # The operator lists the device's IPv6 address too; an A record takes IPv4.
  tailnet_ip = try([for i in local.ingress : i.ip if can(regex("^[0-9]+(\\.[0-9]+){3}$", i.ip))][0], "")
}

data "cloudflare_zone" "zone" {
  filter = {
    name = var.zone
  }
}

# Public records that only connect on the tailnet: the address is a 100.x one.
# DNS only, never proxied: Cloudflare's addresses can't reach a tailnet.
resource "cloudflare_dns_record" "traefik" {
  for_each = toset([var.domain, "*.${var.domain}"])

  zone_id = data.cloudflare_zone.zone.id
  name    = each.value
  type    = "A"
  content = local.tailnet_ip
  proxied = false
  ttl     = 300

  lifecycle {
    precondition {
      condition     = local.tailnet_ip != ""
      error_message = "Traefik's Service has no tailnet address yet: apply tailscale-operator, then traefik, and wait until `kubectl -n traefik get service traefik` shows an EXTERNAL-IP."
    }
  }
}

# Inside the cluster, the same names land on Traefik's Service, so a pod (the
# api reaching Dex, say) uses the URL the browser does. answer auto renames
# the reply back, or a resolver that checks the answer's name (Go's does)
# discards it. k3s imports *.override from this ConfigMap into its CoreDNS;
# every instance shares this one rewrite, so this module owns it whole.
resource "kubernetes_config_map_v1" "coredns_custom" {
  metadata {
    name      = "coredns-custom"
    namespace = "kube-system"
  }

  data = {
    "${replace(var.domain, ".", "-")}.override" = "rewrite name regex ^(.+\\.)?${replace(var.domain, ".", "\\.")}\\.?$ traefik.traefik.svc.cluster.local answer auto\n"
  }
}
