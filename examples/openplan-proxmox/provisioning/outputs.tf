output "postgres_secret" {
  description = "namespace/name of the Secret holding the provisioner role's username, password and host."
  value       = "${kubernetes_secret_v1.postgres_provisioner.metadata[0].namespace}/${kubernetes_secret_v1.postgres_provisioner.metadata[0].name}"
}

output "minio_secret" {
  description = "namespace/name of the Secret holding MinIO's root user, password and endpoint."
  value       = "${kubernetes_secret_v1.minio_root.metadata[0].namespace}/${kubernetes_secret_v1.minio_root.metadata[0].name}"
}

output "service_account" {
  description = "namespace/name of the ServiceAccount each instance's setup and cleanup Jobs run as."
  value       = "${kubernetes_service_account_v1.provisioner.metadata[0].namespace}/${kubernetes_service_account_v1.provisioner.metadata[0].name}"
}
