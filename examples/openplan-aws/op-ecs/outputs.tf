output "url" {
  value = "https://${local.host}"
}

output "github_callback_url" {
  description = "The Authorization callback URL of the GitHub OAuth App."
  value       = "https://${local.host}/dex/callback"
}

output "root_subject" {
  description = "The OIDC sub openplan's root grant is seeded for: the root_github_user_id user, signed in through GitHub."
  value       = local.root_subject
}

output "cluster_name" {
  value = aws_ecs_cluster.this.name
}

output "log_group" {
  value = aws_cloudwatch_log_group.this.name
}

output "artifacts_bucket" {
  value = aws_s3_bucket.artifacts.bucket
}
