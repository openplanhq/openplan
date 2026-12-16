# What runs on the server: templates/compose.yaml and the files beside it,
# copied to /opt/openplan over SSH and started with docker compose. A change
# to any of them, a new openplan_version included, copies them again and
# runs `docker compose up -d`, which restarts only what changed. The server
# itself is never replaced for it, so nothing on its disk is lost.

locals {
  # The sub Dex issues the root user: its IDTokenSubject protobuf, base64url
  # without padding. Field 1 is the user ID, which the GitHub connector sets
  # to the numeric GitHub ID; field 2 is the connector ID, "github" in
  # dex.yaml.tftpl. Each is a tag byte (0x0a, 0x12), a length byte, then the
  # string; both are shorter than 128, so one byte holds each length.
  # jsondecode of "\u00NN" is how HCL spells the byte NN.
  root_subject = replace(replace(replace(base64encode(join("", [
    "\n", jsondecode(format("\"\\u%04x\"", length(var.root_github_user_id))), var.root_github_user_id,
    "\u0012", jsondecode(format("\"\\u%04x\"", length("github"))), "github",
  ])), "+", "-"), "/", "_"), "=", "")

  dex_config = templatefile("${path.module}/templates/dex.yaml.tftpl", {
    host             = local.host
    github_client_id = var.github_client_id
    github_orgs      = var.github_orgs
  })

  # Every value compose.yaml reads. One line each, unquoted: none has a
  # space, a quote or a $.
  env = join("", [for k, v in {
    OPENPLAN_VERSION            = var.openplan_version
    OPENPLAN_HOST               = local.host
    OPENPLAN_ROOT_SUBJECT       = local.root_subject
    OPENPLAN_TERRAFORM_TIMEOUT  = var.terraform_timeout
    EXECUTOR_SANDBOX_MEMORY_MIB = tostring(var.executor_sandbox_memory)
    POSTGRES_PASSWORD           = random_password.db["postgres"].result
    OPENPLAN_DB_PASSWORD        = random_password.db["openplan"].result
    DEX_DB_PASSWORD             = random_password.db["dex"].result
    TEMPORAL_DB_PASSWORD        = random_password.db["temporal"].result
    VALKEY_API_PASSWORD         = random_password.valkey["api"].result
    VALKEY_EXECUTOR_PASSWORD    = random_password.valkey["executor"].result
    OIDC_CLIENT_SECRET          = random_password.oidc_client_secret.result
    GITHUB_CLIENT_SECRET        = var.github_client_secret
    CREDENTIAL_ENCRYPTION_KEY   = random_id.credential_key.hex
    SESSION_ENCRYPTION_KEY      = random_id.session_key.hex
  } : "${k}=${v}\n"])

  # The files /opt/openplan holds, but .env, by name.
  files = {
    "compose.yaml"      = file("${path.module}/templates/compose.yaml")
    "Caddyfile"         = file("${path.module}/templates/Caddyfile")
    "dex.yaml"          = local.dex_config
    "init-databases.sh" = file("${path.module}/templates/init-databases.sh")
  }

  staging = "/tmp/openplan-deploy"
}

resource "terraform_data" "deploy" {
  # A new server, or any change to what it runs, deploys again.
  triggers_replace = {
    server = aws_lightsail_instance.this.arn
    files  = sha256(jsonencode(local.files))
    env    = sha256(local.env)
  }

  connection {
    type = "ssh"
    host = aws_lightsail_static_ip.this.ip_address
    user = "ubuntu"
    # Not shown anywhere: nonsensitive only keeps OpenTofu from suppressing
    # the commands' output below, which is what says why a deploy failed.
    private_key = nonsensitive(tls_private_key.ssh.private_key_openssh)
    # A new server takes a minute or two to boot and start SSH.
    timeout = "10m"
  }

  # First boot installs Docker; wait for it. A first boot that didn't finish
  # is finished here, by running the same script again: Lightsail never runs
  # it twice, so a server whose first boot failed would otherwise stay
  # without Docker, and its output then shows in the run's log.
  provisioner "file" {
    source      = "${path.module}/templates/bootstrap.sh"
    destination = "/tmp/openplan-bootstrap.sh"
  }

  provisioner "remote-exec" {
    inline = [
      "#!/bin/bash",
      "set -euo pipefail",
      "cloud-init status --wait >/dev/null || true",
      "if [ ! -f /var/lib/openplan-bootstrap/done ]; then echo 'First boot did not finish; running bootstrap.sh again:'; sudo sh /tmp/openplan-bootstrap.sh; fi",
      "rm -f /tmp/openplan-bootstrap.sh",
      "rm -rf ${local.staging} && install -d -m 0700 ${local.staging}",
    ]
  }

  provisioner "file" {
    content     = local.files["compose.yaml"]
    destination = "${local.staging}/compose.yaml"
  }

  provisioner "file" {
    content     = local.files["Caddyfile"]
    destination = "${local.staging}/Caddyfile"
  }

  provisioner "file" {
    content     = local.files["dex.yaml"]
    destination = "${local.staging}/dex.yaml"
  }

  provisioner "file" {
    content     = local.files["init-databases.sh"]
    destination = "${local.staging}/init-databases.sh"
  }

  provisioner "file" {
    content     = local.env
    destination = "${local.staging}/.env"
  }

  # Start it, and wait until the api answers through Caddy with a real
  # certificate: that takes Postgres, Temporal, Dex, the api, and a
  # certificate from Let's Encrypt, so the whole path a browser takes.
  provisioner "remote-exec" {
    inline = [
      "#!/bin/bash",
      "set -euo pipefail",
      "cd ${local.staging}",
      "sudo install -m 0644 compose.yaml Caddyfile dex.yaml /opt/openplan/",
      "sudo install -m 0755 init-databases.sh /opt/openplan/",
      "sudo install -m 0600 .env /opt/openplan/.env",
      "cd / && rm -rf ${local.staging}",
      "cd /opt/openplan",
      # What a failed deploy prints, ending on the answer, since the end of
      # the log is what gets read: which containers are down, the last lines
      # of the three on the browser's path, whether the name points here, and
      # what the health check got. The api starts only once it can fetch
      # Dex's discovery document over HTTPS, so it waits on Caddy's
      # certificate, which waits on DNS: a name that doesn't resolve to this
      # server shows up as all three. Temporal's logs, a page a minute even
      # when it's fine, are left out.
      "diagnose() { echo '--- containers'; sudo docker compose ps -a; for s in caddy dex api; do echo \"--- $s, last 15 lines\"; sudo docker compose logs --no-color --no-log-prefix --tail 15 $s; done; echo \"--- DNS: ${local.host} is $(getent ahostsv4 ${local.host} | awk 'NR == 1 { print $1 }' | grep . || echo 'not resolvable'), this server is ${aws_lightsail_static_ip.this.ip_address}\"; echo '--- the health check'; curl -fsS -o /dev/null --max-time 10 --resolve '${local.host}:443:127.0.0.1' 'https://${local.host}/healthz' || true; }",
      # `up` fails as soon as a service that others wait on isn't healthy, and
      # leaves those others created but not started. A service that fell over
      # once while everything started at the same time is back by the next
      # try.
      "for i in 1 2 3; do sudo docker compose up -d --remove-orphans && break; if [ $i = 3 ]; then echo 'docker compose up failed three times.'; diagnose; exit 1; fi; echo 'docker compose up failed; trying again in 20s'; sleep 20; done",
      "for i in $(seq 1 90); do if curl -fsS -o /dev/null --resolve '${local.host}:443:127.0.0.1' 'https://${local.host}/healthz' 2>/dev/null; then echo 'openplan is up at https://${local.host}'; exit 0; fi; sleep 10; done",
      "echo 'openplan did not come up within 15 minutes.'; diagnose; exit 1",
    ]
  }

  depends_on = [
    aws_lightsail_static_ip_attachment.this,
    aws_lightsail_instance_public_ports.this,
    # Caddy's certificate needs the name to resolve to the server.
    aws_route53_record.openplan,
  ]
}
