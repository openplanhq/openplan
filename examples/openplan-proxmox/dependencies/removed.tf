# Traefik and coredns-custom are the cluster's, shared by every environment on
# it, so the platform template owns them now. An environment set up before
# that forgets them here without deleting them, and the platform template
# takes them over (its adopt_existing); a new environment never had them.
removed {
  from = helm_release.traefik

  lifecycle {
    destroy = false
  }
}

removed {
  from = kubernetes_namespace_v1.traefik

  lifecycle {
    destroy = false
  }
}

removed {
  from = kubernetes_config_map_v1.coredns_custom

  lifecycle {
    destroy = false
  }
}
