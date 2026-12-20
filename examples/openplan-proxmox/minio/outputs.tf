output "endpoint" {
  description = "MinIO's S3 endpoint inside the cluster."
  value       = "http://minio.${local.namespace}.svc.cluster.local:9000"
}

output "root_secret" {
  description = "namespace/name of the Secret holding MinIO's root user and password (MINIO_ROOT_USER, MINIO_ROOT_PASSWORD)."
  value       = "${local.namespace}/${local.root_secret}"
}
