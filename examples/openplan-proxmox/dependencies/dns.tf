# The api discovers Dex at the browser's URL while it boots. In a pod that
# name has to land on Traefik's Service; answer auto renames the reply back,
# or a resolver that checks the answer's name (Go's does) discards it.
#
# k3s imports *.override from coredns-custom into its CoreDNS. The platform
# template makes that ConfigMap, shared by every environment on the cluster;
# this writes only this environment's key, under a field manager of its own,
# and a destroy takes only that key away. force takes the key over from the
# ConfigMap's earlier owner, an environment's own coredns_custom before the
# platform template existed.
#
# Docker Desktop's CoreDNS has no such hook, and writing its whole Corefile
# from here would delete it on destroy, so there the rewrite is made by hand
# (dns_mode none).
resource "kubernetes_config_map_v1_data" "coredns" {
  count = var.dns_mode == "k3s" ? 1 : 0

  metadata {
    name      = "coredns-custom"
    namespace = "kube-system"
  }

  field_manager = "openplan-${var.environment}"
  force         = true

  data = {
    "openplan-${var.environment}.override" = "rewrite name exact ${local.dex_host} traefik.traefik.svc.cluster.local answer auto\n"
  }
}
