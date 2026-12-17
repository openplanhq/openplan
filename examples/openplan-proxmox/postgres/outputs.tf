output "host" {
  description = "Postgres's read-write Service, which follows the primary."
  value       = "${local.cluster_name}-rw.${kubernetes_namespace_v1.postgres.metadata[0].name}.svc.cluster.local"
}

output "provisioner_secret" {
  description = "namespace/name of the basic-auth Secret holding the provisioner role's username and password."
  value       = "${kubernetes_secret_v1.provisioner.metadata[0].namespace}/${kubernetes_secret_v1.provisioner.metadata[0].name}"
}
