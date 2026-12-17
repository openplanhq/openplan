# PEM, decoded from the base64 the cluster template keeps, as kubeconfig does.
output "host" {
  description = "The cluster's API server URL."
  value       = local.cluster.api_url
}

output "cluster_ca_certificate" {
  description = "PEM of the CA that signed the API server's certificate."
  value       = base64decode(local.cluster.cluster_ca_data)
}

output "client_certificate" {
  description = "PEM of the cluster-admin client certificate."
  value       = base64decode(local.cluster.client_certificate_data)
}

output "client_key" {
  description = "PEM of the cluster-admin client key."
  # terraform_remote_state drops the sensitive mark on outputs it reads.
  value     = sensitive(base64decode(local.cluster.client_key_data))
  sensitive = true
}
