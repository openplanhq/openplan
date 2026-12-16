output "ingress_class" {
  description = "The IngressClass every environment's Ingresses name."
  value       = "traefik"
}

output "traefik_service" {
  description = "Traefik's Service, which each environment's CoreDNS rewrite points its Dex host at."
  value       = "traefik.${kubernetes_namespace_v1.traefik.metadata[0].name}.svc.cluster.local"
}
