output "host" {
  description = "Postgres's read-write Service, which follows the primary."
  value       = local.host
}

output "provisioner_secret" {
  description = "namespace/name of the basic-auth Secret holding the provisioner role's username and password."
  value       = "${kubernetes_secret_v1.provisioner.metadata[0].namespace}/${kubernetes_secret_v1.provisioner.metadata[0].name}"
}
