# k3s imports every *.override key of this ConfigMap into its CoreDNS. Each
# environment's dependencies template writes its own key (the rewrite of its
# Dex host to Traefik) and takes it away on destroy, so this module makes the
# ConfigMap and never touches its data: an apply here would otherwise delete
# every environment's rewrite. Destroying this template removes the ConfigMap
# and every key in it, so destroy it after every environment on the cluster.
#
# Docker Desktop's CoreDNS has no such hook (dns_mode none); there the rewrite
# is made by hand.
resource "kubernetes_config_map_v1" "coredns_custom" {
  count = var.dns_mode == "k3s" ? 1 : 0

  metadata {
    name      = "coredns-custom"
    namespace = "kube-system"
  }

  data = {}

  lifecycle {
    ignore_changes = [data]
  }
}
