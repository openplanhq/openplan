# A cluster set up before this module existed got Traefik and coredns-custom
# from its one dependencies template, which now forgets them without deleting
# them (its removed blocks). With adopt_existing on, the first apply here takes
# them into this module's state instead of failing on objects that already
# exist. On a new cluster there is nothing to take, so it stays off.
locals {
  adopt = var.adopt_existing ? toset(["existing"]) : toset([])
}

import {
  for_each = local.adopt
  to       = kubernetes_namespace_v1.traefik
  id       = "traefik"
}

import {
  for_each = local.adopt
  to       = helm_release.traefik
  id       = "traefik/traefik"
}

import {
  for_each = var.dns_mode == "k3s" ? local.adopt : toset([])
  to       = kubernetes_config_map_v1.coredns_custom[0]
  id       = "kube-system/coredns-custom"
}
