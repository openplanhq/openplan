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

output "ip_address" {
  description = "The server's static IP. A shell on it: Lightsail's console, Connect using SSH; or ssh ubuntu@<ip> with the ssh_private_key output."
  value       = aws_lightsail_static_ip.this.ip_address
}

output "ssh_private_key" {
  description = "The key Terraform deploys with, for ssh ubuntu@<ip_address>: tofu output -raw ssh_private_key"
  value       = tls_private_key.ssh.private_key_openssh
  sensitive   = true
}
