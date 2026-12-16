# platform

What every openplan environment on a cluster shares, installed once per
cluster on the cluster's stack, after `cluster` and before any environment:

- **Traefik**, the release `traefik` in the namespace `traefik`, pinned to
  what the evaluation harness runs. Every environment's Ingresses name their
  own hosts and TLS Secrets, and Traefik routes by host. k3s's own Traefik is
  turned off by the `cluster` template.
- **k3s's `coredns-custom` ConfigMap**, empty. Each environment's
  `dependencies` writes its own key into it (the rewrite of its Dex host to
  Traefik) and takes it away on destroy. This module never touches the
  ConfigMap's data, so an apply here leaves every environment's rewrite in
  place.

Destroy it only after every environment on the cluster: a destroy deletes
`coredns-custom` with every key in it, and Traefik with it, so no
environment can be reached.

## Variables

| Variable | Default | |
|---|---|---|
| `dns_mode` | `k3s` | `k3s` makes `coredns-custom`; `none` leaves CoreDNS alone, on Docker Desktop |
| `adopt_existing` | `false` | on a cluster whose one environment's `dependencies` installed Traefik and `coredns-custom` before this module existed: the first apply imports them instead of failing on objects that already exist. Leave it off on a new cluster |
| `cluster_workspace`, `state_bucket` | | the cluster template's workspace and the state bucket, as in `dependencies`: the connection comes from its state |

Without `cluster_workspace`, the connection comes from the same
`TF_VAR_kube_*` credentials as `dependencies`.

## Outputs

`ingress_class` (`traefik`) and `traefik_service`, the name each
environment's CoreDNS rewrite points at.
