# What this module puts on the server, checked without an AWS account: the
# AWS, random and tls providers are mocked, so every ID, address and secret
# here is made up. Every run is a plan, because an apply would run the
# deploy's provisioners, which SSH to the server. Only what this module
# decides is asserted.
#
# Run from openplan/: tofu init -backend=false && tofu test

mock_provider "aws" {
  mock_resource "aws_lightsail_static_ip" {
    defaults = {
      ip_address = "203.0.113.10"
    }
  }
}

mock_provider "random" {}
mock_provider "tls" {}

variables {
  domain_name          = "example.com"
  github_client_id     = "Ov23liTestClientId"
  github_client_secret = "0123456789abcdef0123456789abcdef01234567"
  github_orgs          = ["openplanhq"]
  # GitHub's octocat.
  root_github_user_id = "583231"
}

run "root_is_the_github_user_dex_names" {
  command = plan

  assert {
    # Worked out by hand: Dex's IDTokenSubject protobuf, 0a 06 "583231"
    # 12 06 "github", then base64url without padding.
    condition     = output.root_subject == "CgY1ODMyMzESBmdpdGh1Yg"
    error_message = "root_subject isn't the sub Dex issues GitHub user 583231"
  }
}

run "openplan_is_served_at_the_domain_by_default" {
  command = plan

  # The Variables form can't send an empty subdomain, so the default must be
  # the one that serves at domain_name itself.
  assert {
    condition     = output.url == "https://example.com" && output.github_callback_url == "https://example.com/dex/callback"
    error_message = "openplan isn't served at domain_name by default"
  }
}

run "subdomain_comes_before_the_domain" {
  command = plan

  variables {
    subdomain = "openplan"
  }

  assert {
    condition     = output.url == "https://openplan.example.com" && aws_route53_record.openplan.name == "openplan.example.com"
    error_message = "subdomain openplan doesn't serve openplan at openplan.example.com"
  }
}

run "env_holds_every_setting_compose_requires" {
  command = plan

  assert {
    # compose.yaml refuses to start without each ${NAME:?}; .env must carry
    # every one, and nothing compose doesn't read.
    condition = toset(regexall("\\$\\{([A-Z_]+):\\?\\}", file("templates/compose.yaml"))[*][0]) == toset([
      for line in compact(split("\n", nonsensitive(local.env))) : split("=", line)[0]
    ])
    error_message = "the .env Terraform writes and the settings compose.yaml requires differ"
  }
}

run "env_runs_the_release_on_the_host" {
  command = plan

  assert {
    condition = alltrue([
      for line in [
        "OPENPLAN_VERSION=v0.5.0",
        "OPENPLAN_HOST=example.com",
        "OPENPLAN_ROOT_SUBJECT=CgY1ODMyMzESBmdpdGh1Yg",
        "GITHUB_CLIENT_SECRET=0123456789abcdef0123456789abcdef01234567",
      ] : contains(split("\n", nonsensitive(local.env)), line)
    ])
    error_message = ".env doesn't run v0.5.0 at example.com for GitHub user 583231"
  }
}

run "dex_admits_only_github_org_members" {
  command = plan

  assert {
    condition = {
      for k, v in yamldecode(local.dex_config) : k => v
      if contains(["issuer", "enablePasswordDB", "connectors"], k)
      } == {
      issuer           = "https://example.com/dex"
      enablePasswordDB = false
      connectors = [{
        type = "github"
        id   = "github"
        name = "GitHub"
        config = {
          clientID     = "Ov23liTestClientId"
          clientSecret = "$GITHUB_CLIENT_SECRET"
          redirectURI  = "https://example.com/dex/callback"
          useLoginAsID = false
          orgs         = [{ name = "openplanhq" }]
        }
      }]
    }
    error_message = "Dex doesn't sign people in through GitHub alone, limited to the openplanhq organization"
  }
}

run "firewall_opens_only_ssh_http_and_https" {
  command = plan

  assert {
    condition     = toset([for p in aws_lightsail_instance_public_ports.this.port_info : [p.protocol, p.from_port, p.to_port]]) == toset([["tcp", 22, 22], ["tcp", 80, 80], ["tcp", 443, 443]])
    error_message = "the server's firewall opens other ports than 22, 80 and 443"
  }
}

run "ssh_is_limited_to_ssh_cidrs_and_the_console" {
  command = plan

  variables {
    ssh_cidrs = ["198.51.100.7/32"]
  }

  assert {
    condition = [
      for p in aws_lightsail_instance_public_ports.this.port_info : [p.cidrs, p.cidr_list_aliases]
      if p.from_port == 22
    ] == [[toset(["198.51.100.7/32"]), toset(["lightsail-connect"])]]
    error_message = "SSH is open to more than ssh_cidrs and Lightsail's browser SSH"
  }
}

run "ssh_from_anywhere_names_no_console_alias" {
  command = plan

  # ssh_cidrs' default. Lightsail refused lightsail-connect beside it: "You
  # cannot specify a CIDR or a CIDR list alias together with "0.0.0.0/0"".
  assert {
    condition = [
      for p in aws_lightsail_instance_public_ports.this.port_info : [p.cidrs, length(p.cidr_list_aliases)]
      if p.from_port == 22
    ] == [[toset(["0.0.0.0/0"]), 0]]
    error_message = "SSH from anywhere also names lightsail-connect, which Lightsail refuses"
  }
}

run "bootstrap_runs_under_sh" {
  command = plan

  # Lightsail runs user data as /bin/sh behind its own launch script, so the
  # script's own #! is never read, and dash refused `set -euxo pipefail`:
  # "set: Illegal option -o pipefail".
  assert {
    condition     = startswith(aws_lightsail_instance.this.user_data, "#!/bin/sh\n") && length(regexall("(?m)^set .*pipefail", aws_lightsail_instance.this.user_data)) == 0
    error_message = "bootstrap.sh asks for more than POSIX sh, which is what Lightsail runs it with"
  }
}

run "dex_reads_a_client_id_and_org_of_digits_as_text" {
  command = plan

  variables {
    github_client_id = "12345678901234567890"
    github_orgs      = ["2024"]
  }

  # Unquoted, Dex read the client ID as a number and refused to start:
  # "cannot unmarshal number into Go struct field Config.clientID of type
  # string".
  assert {
    condition = [
      yamldecode(local.dex_config).connectors[0].config.clientID,
      yamldecode(local.dex_config).connectors[0].config.orgs[0].name,
    ] == ["12345678901234567890", "2024"]
    error_message = "dex.yaml gives Dex a client ID or org name of digits as a number"
  }
}

run "server_is_snapshotted_daily" {
  command = plan

  assert {
    condition     = [for a in aws_lightsail_instance.this.add_on : [a.type, a.snapshot_time, a.status]] == [["AutoSnapshot", "20:00", "Enabled"]]
    error_message = "the server has no daily automatic snapshot at 20:00 UTC"
  }
}

run "names_are_free_of_the_server_name" {
  command = plan

  # Lightsail names are unique per region across resource types. It refused
  # the server while a key pair held "openplan", then the static IP while
  # the server did: "Some names are already in use: openplan".
  assert {
    condition     = [aws_lightsail_instance.this.name, aws_lightsail_key_pair.this.name, aws_lightsail_static_ip.this.name] == ["openplan", "openplan-ssh", "openplan-ip"]
    error_message = "the key pair or static IP shares the server's name, which Lightsail refuses"
  }
}

run "name_points_at_the_static_ip" {
  command = plan

  assert {
    condition     = aws_route53_record.openplan.name == "example.com" && aws_route53_record.openplan.records == toset(["203.0.113.10"])
    error_message = "example.com doesn't resolve to the server's static IP"
  }
}

run "a_github_login_is_refused_as_root" {
  command = plan

  variables {
    root_github_user_id = "octocat"
  }

  expect_failures = [var.root_github_user_id]
}

run "a_secret_that_would_break_env_is_refused" {
  command = plan

  variables {
    github_client_secret = "abc$def"
  }

  expect_failures = [var.github_client_secret]
}

run "snapshot_time_must_be_a_whole_hour" {
  command = plan

  variables {
    snapshot_time = "20:30"
  }

  expect_failures = [var.snapshot_time]
}

run "the_2gb_plan_is_named_for_most_regions" {
  command = plan

  variables {
    region = "eu-central-1"
  }

  assert {
    condition     = aws_lightsail_instance.this.bundle_id == "small_3_0"
    error_message = "the 2 GB plan in eu-central-1 isn't small_3_0"
  }
}

run "the_2gb_plan_is_named_for_mumbai" {
  command = plan

  variables {
    region = "ap-south-1"
  }

  assert {
    # Lightsail refused small_3_0 there: "The specified bundle does not
    # exist in this region".
    condition     = aws_lightsail_instance.this.bundle_id == "small_3_1" && aws_lightsail_instance.this.availability_zone == "ap-south-1a"
    error_message = "the 2 GB plan in ap-south-1 isn't small_3_1 in ap-south-1a"
  }
}

run "bundle_id_overrides_the_plan" {
  command = plan

  variables {
    region    = "ap-south-1"
    bundle_id = "medium_3_1"
  }

  assert {
    condition     = aws_lightsail_instance.this.bundle_id == "medium_3_1"
    error_message = "bundle_id doesn't replace the default plan"
  }
}
