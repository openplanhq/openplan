output "service" {
  description = "Traefik's Service, which the dns template points the domain at inside the cluster."
  value       = "traefik.${kubernetes_namespace_v1.traefik.metadata[0].name}.svc.cluster.local"
}

output "ingress_class" {
  description = "The IngressClass every instance's Ingress names."
  value       = "traefik"
}
