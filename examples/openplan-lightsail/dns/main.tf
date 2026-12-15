# The zone openplan's name lives in, apart from the server, because it has to
# be delegated before the server can get a certificate: Caddy proves it owns
# the name over HTTP, which needs the name to resolve. A new zone answers
# nothing until the registrar points at its name servers (the name_servers
# output). It costs $0.50 a month.
resource "aws_route53_zone" "this" {
  name = var.domain_name
}
