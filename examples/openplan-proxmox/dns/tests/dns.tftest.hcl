mock_provider "kubernetes" {}
mock_provider "cloudflare" {}

variables {
  cluster_workspace    = "openplan-cluster"
  state_bucket         = "openplan-state"
  cloudflare_api_token = "cf-token-123"
}

override_module {
  target = module.cluster
  outputs = {
    host                   = "https://10.10.10.10:6443"
    cluster_ca_certificate = "ca"
    client_certificate     = "cert"
    client_key             = "key"
  }
}

override_data {
  target = data.cloudflare_zone.zone
  values = {
    id = "zone123"
  }
}

override_data {
  target = data.kubernetes_service_v1.traefik
  values = {
    status = [{ load_balancer = [{ ingress = [{ ip = "100.64.0.7", hostname = "openplan.tail1234.ts.net", ip_mode = "VIP", ports = [] }] }] }]
  }
}

run "two_records_at_the_tailnet_address" {
  assert {
    condition     = toset([for r in cloudflare_dns_record.traefik : r.name]) == toset(["live.openplan.run", "*.live.openplan.run"])
    error_message = "the records aren't live.openplan.run and *.live.openplan.run"
  }

  assert {
    condition     = alltrue([for r in cloudflare_dns_record.traefik : r.type == "A" && r.content == "100.64.0.7" && r.zone_id == "zone123"])
    error_message = "a record isn't an A record at Traefik's tailnet address in the zone"
  }

  assert {
    # Proxied, Cloudflare would answer with its own addresses, which can't
    # reach a tailnet.
    condition     = alltrue([for r in cloudflare_dns_record.traefik : r.proxied == false])
    error_message = "a record is proxied through Cloudflare"
  }
}

run "ipv4_chosen" {
  # The operator lists the device's IPv6 address too; an A record takes IPv4.
  override_data {
    target = data.kubernetes_service_v1.traefik
    values = {
      status = [{ load_balancer = [{ ingress = [{ ip = "fd7a:115c:a1e0::7", hostname = "", ip_mode = "VIP", ports = [] }, { ip = "100.64.0.7", hostname = "", ip_mode = "VIP", ports = [] }] }] }]
    }
  }

  assert {
    condition     = alltrue([for r in cloudflare_dns_record.traefik : r.content == "100.64.0.7"])
    error_message = "the records don't point at the IPv4 address"
  }
}

run "no_tailnet_address_fails" {
  command = plan

  override_data {
    target = data.kubernetes_service_v1.traefik
    values = {
      status = [{ load_balancer = [{ ingress = [] }] }]
    }
  }

  expect_failures = [cloudflare_dns_record.traefik]
}

run "coredns_custom_holds_our_rewrite" {
  assert {
    condition     = kubernetes_config_map_v1.coredns_custom.metadata[0].name == "coredns-custom" && kubernetes_config_map_v1.coredns_custom.metadata[0].namespace == "kube-system"
    error_message = "the rewrite isn't in kube-system/coredns-custom, which k3s's CoreDNS imports"
  }

  assert {
    condition     = toset(keys(kubernetes_config_map_v1.coredns_custom.data)) == toset(["live-openplan-run.override"])
    error_message = "coredns-custom's keys are ${jsonencode(keys(kubernetes_config_map_v1.coredns_custom.data))}"
  }

  assert {
    # Checked against CoreDNS 1.12.1: the name and every name under it land
    # on Traefik, answered under the name asked; live.openplan.run.evil.com
    # and notlive.openplan.run don't match.
    condition     = kubernetes_config_map_v1.coredns_custom.data["live-openplan-run.override"] == "rewrite name regex ^(.+\\.)?live\\.openplan\\.run\\.?$ traefik.traefik.svc.cluster.local answer auto\n"
    error_message = "the rewrite is ${kubernetes_config_map_v1.coredns_custom.data["live-openplan-run.override"]}"
  }
}

run "missing_cloudflare_api_token_fails" {
  command = plan

  variables {
    cloudflare_api_token = null
  }

  expect_failures = [var.cloudflare_api_token]
}
