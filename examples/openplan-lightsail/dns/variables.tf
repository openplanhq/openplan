variable "domain_name" {
  description = "The zone to create: a domain whose name servers you then point at Route 53 (example.com), or a subdomain you delegate to it (aws.example.com). openplan is served at openplan.<domain_name> by default."
  type        = string
}
