# One Lightsail server runs every part of openplan under Docker Compose
# (templates/compose.yaml), with Caddy in front for HTTPS. Lightsail's plan
# includes the public IPv4 address, the disk and the traffic, which is what
# makes it the cheapest way to run openplan on AWS: about $12 a month for
# 2 GB, where an EC2 instance of that size with its disk and address is about
# $18, and a load balancer alone about $20.

locals {
  # Where openplan is served: the browser, Dex's issuer and GitHub's callback
  # all use this one name.
  host = var.subdomain == "" ? var.domain_name : "${var.subdomain}.${var.domain_name}"

  # The 2 GB plan. A plan's ID ends in a suffix that depends on the region:
  # Mumbai and Sydney, whose plans include less traffic, have their own
  # (ap-south-1 _2_1 and ap-southeast-2 _2_2 in the previous generation,
  # when every other region had _2_0), and any other ID is refused there.
  bundle_id = coalesce(var.bundle_id, "small_${lookup({
    "ap-south-1"     = "3_1"
    "ap-southeast-2" = "3_2"
  }, var.region, "3_0")}")
}

# The key Terraform deploys openplan with. It's in the state, like every
# other secret here; the server accepts no password.
resource "tls_private_key" "ssh" {
  algorithm = "ED25519"
}

resource "aws_lightsail_key_pair" "this" {
  # Lightsail names are unique per region across resource types, and the
  # server holds var.name: a key pair named var.name made the server fail
  # "Some names are already in use".
  name       = "${var.name}-ssh"
  public_key = tls_private_key.ssh.public_key_openssh
}

resource "aws_lightsail_instance" "this" {
  name              = var.name
  availability_zone = "${var.region}a"
  blueprint_id      = "ubuntu_24_04"
  bundle_id         = local.bundle_id
  key_pair_name     = aws_lightsail_key_pair.this.name
  user_data         = file("${path.module}/templates/bootstrap.sh")

  # Every day, of the whole disk, and so of every database and every run's
  # logs. Lightsail keeps the last seven, and deletes them with the server:
  # take a manual snapshot before deleting it.
  add_on {
    type          = "AutoSnapshot"
    snapshot_time = var.snapshot_time
    status        = "Enabled"
  }

  # Lightsail can change neither of these on a running server, so a change
  # would replace it and lose everything on its disk. A new Ubuntu image or
  # an edit to bootstrap.sh isn't worth that: they apply to a server built
  # from scratch, not to this one. bundle_id isn't here, so moving to a
  # bigger plan still shows as a replacement in the plan (see the README).
  lifecycle {
    ignore_changes = [user_data, blueprint_id]
  }
}

# A fixed address, free while it's attached, so the DNS record survives the
# server stopping and starting. Its own name, as the key pair has: named
# var.name, it failed "Some names are already in use" beside the server.
resource "aws_lightsail_static_ip" "this" {
  name = "${var.name}-ip"
}

resource "aws_lightsail_static_ip_attachment" "this" {
  static_ip_name = aws_lightsail_static_ip.this.name
  instance_name  = aws_lightsail_instance.this.name
}

# Lightsail's firewall, in place of its defaults: HTTP (Caddy answers Let's
# Encrypt and redirects to HTTPS), HTTPS, and SSH for deploying.
resource "aws_lightsail_instance_public_ports" "this" {
  instance_name = aws_lightsail_instance.this.name

  port_info {
    protocol  = "tcp"
    from_port = 80
    to_port   = 80
    cidrs     = ["0.0.0.0/0"]
  }

  port_info {
    protocol  = "tcp"
    from_port = 443
    to_port   = 443
    cidrs     = ["0.0.0.0/0"]
  }

  port_info {
    protocol  = "tcp"
    from_port = 22
    to_port   = 22
    cidrs     = var.ssh_cidrs
    # The Lightsail console's browser SSH, whatever ssh_cidrs says. Lightsail
    # refuses the alias beside 0.0.0.0/0, the default, which already lets the
    # console in: "You cannot specify a CIDR or a CIDR list alias together
    # with "0.0.0.0/0"".
    cidr_list_aliases = contains(var.ssh_cidrs, "0.0.0.0/0") ? [] : ["lightsail-connect"]
  }
}

data "aws_route53_zone" "this" {
  name         = var.domain_name
  private_zone = false
}

resource "aws_route53_record" "openplan" {
  zone_id = data.aws_route53_zone.this.zone_id
  name    = local.host
  type    = "A"
  ttl     = 300
  records = [aws_lightsail_static_ip.this.ip_address]
}
