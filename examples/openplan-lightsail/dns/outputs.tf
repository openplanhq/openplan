output "domain_name" {
  value = aws_route53_zone.this.name
}

output "name_servers" {
  description = "Set these as the domain's name servers at its registrar (GoDaddy: Domain, DNS, Nameservers, Change), or as NS records for a subdomain in its parent zone, before installing openplan/."
  value       = aws_route53_zone.this.name_servers
}
