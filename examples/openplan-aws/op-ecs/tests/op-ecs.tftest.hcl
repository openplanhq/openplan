# What op-ecs hands the containers, checked without an AWS account: the AWS
# and random providers are mocked, so every ID, ARN and password here is a
# made-up string and only what this module decides is asserted.
#
# Run from op-ecs/: tofu init -backend=false && tofu test

# The provider still validates what it's given, so the values that reach a
# CIDR or ARN argument need that shape.
mock_provider "aws" {
  mock_data "aws_vpc" {
    defaults = {
      cidr_block = "10.40.0.0/16"
    }
  }

  mock_resource "aws_iam_instance_profile" {
    defaults = {
      arn = "arn:aws:iam::123456789012:instance-profile/openplan-instance"
    }
  }

  mock_resource "aws_iam_role" {
    defaults = {
      arn = "arn:aws:iam::123456789012:role/openplan-exec"
    }
  }

  mock_resource "aws_lb" {
    defaults = {
      arn = "arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/app/openplan/0123456789abcdef"
    }
  }

  mock_resource "aws_lb_listener" {
    defaults = {
      arn = "arn:aws:elasticloadbalancing:us-east-1:123456789012:listener/app/openplan/0123456789abcdef/0123456789abcdef"
    }
  }

  mock_resource "aws_lb_target_group" {
    defaults = {
      arn = "arn:aws:elasticloadbalancing:us-east-1:123456789012:targetgroup/web/0123456789abcdef"
    }
  }

  mock_resource "aws_acm_certificate" {
    defaults = {
      arn = "arn:aws:acm:us-east-1:123456789012:certificate/00000000-0000-0000-0000-000000000000"
    }
  }

  mock_resource "aws_launch_template" {
    defaults = {
      id = "lt-0123456789abcdef0"
    }
  }

  mock_resource "aws_service_discovery_service" {
    defaults = {
      arn = "arn:aws:servicediscovery:us-east-1:123456789012:service/srv-0123456789abcdef"
    }
  }

  mock_resource "aws_ssm_parameter" {
    defaults = {
      arn = "arn:aws:ssm:us-east-1:123456789012:parameter/openplan/secret"
    }
  }

  mock_resource "aws_ecs_task_definition" {
    defaults = {
      arn = "arn:aws:ecs:us-east-1:123456789012:task-definition/openplan:1"
    }
  }
}

mock_provider "random" {}

variables {
  domain_name          = "example.com"
  github_client_id     = "Ov23liTestClientId"
  github_client_secret = "github-client-secret-for-tests"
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

run "openplan_is_served_on_its_subdomain" {
  command = plan

  assert {
    condition     = output.url == "https://openplan.example.com" && output.github_callback_url == "https://openplan.example.com/dex/callback"
    error_message = "openplan isn't served at openplan.<domain_name> by default"
  }
}

run "empty_subdomain_serves_the_apex" {
  command = plan

  variables {
    subdomain = ""
  }

  assert {
    condition     = output.url == "https://example.com"
    error_message = "an empty subdomain doesn't serve openplan at the zone's apex"
  }
}

run "api_reads_its_database_from_postgres_url" {
  assert {
    condition = [
      for s in [for c in jsondecode(aws_ecs_task_definition.control.container_definitions) : c if c.name == "api"][0].secrets : s.name
      if contains(["POSTGRES_URL", "DATABASE_URL"], s.name)
    ] == ["POSTGRES_URL"]
    error_message = "the api doesn't get its database URL as POSTGRES_URL, the name v0.5.0 reads"
  }
}

run "api_signs_in_through_dex_on_the_host" {
  assert {
    condition = {
      for e in [for c in jsondecode(aws_ecs_task_definition.control.container_definitions) : c if c.name == "api"][0].environment : e.name => e.value
      if contains(["OPENPLAN_PUBLIC_URL", "OIDC_ISSUER_URL", "OPENPLAN_ENVIRONMENT"], e.name)
      } == {
      OPENPLAN_PUBLIC_URL  = "https://openplan.example.com"
      OIDC_ISSUER_URL      = "https://openplan.example.com/dex"
      OPENPLAN_ENVIRONMENT = "production"
    }
    error_message = "the api isn't a production install at https://openplan.example.com with Dex under /dex"
  }
}

run "executor_uses_the_v0_5_0_sandbox_settings" {
  assert {
    condition = sort([
      for e in jsondecode(aws_ecs_task_definition.executor.container_definitions)[0].environment : e.name
      if startswith(e.name, "EXECUTOR_SANDBOX_")
    ]) == tolist(["EXECUTOR_SANDBOX_MEMORY_MIB", "EXECUTOR_SANDBOX_ROOT"])
    error_message = "the executor's sandbox settings aren't v0.5.0's EXECUTOR_SANDBOX_ROOT and EXECUTOR_SANDBOX_MEMORY_MIB"
  }
}

run "executor_keeps_runs_on_disk" {
  assert {
    condition = (
      jsondecode(aws_ecs_task_definition.executor.container_definitions)[0].mountPoints == [{ sourceVolume = "runs", containerPath = "/var/lib/openplan/runs" }]
      && [for t in jsondecode(aws_ecs_task_definition.executor.container_definitions)[0].linuxParameters.tmpfs : t.containerPath] == ["/var/lib/openplan/sandboxes"]
    )
    error_message = "the run root isn't the task's disk volume, or is still a tmpfs that spends the sandboxes' memory"
  }
}

run "dex_admits_only_github_org_members" {
  assert {
    condition = {
      for k, v in yamldecode([
        for e in [for c in jsondecode(aws_ecs_task_definition.control.container_definitions) : c if c.name == "dex"][0].environment : e.value
        if e.name == "DEX_CONFIG"
      ][0]) : k => v
      if contains(["enablePasswordDB", "connectors"], k)
      } == {
      enablePasswordDB = false
      connectors = [{
        type = "github"
        id   = "github"
        name = "GitHub"
        config = {
          clientID     = "Ov23liTestClientId"
          clientSecret = "$GITHUB_CLIENT_SECRET"
          redirectURI  = "https://openplan.example.com/dex/callback"
          useLoginAsID = false
          orgs         = [{ name = "openplanhq" }]
        }
      }]
    }
    error_message = "Dex doesn't sign people in through GitHub alone, limited to the openplanhq organization"
  }
}

run "no_orgs_admits_any_github_account" {
  variables {
    github_orgs = []
  }

  assert {
    condition = !contains(keys(yamldecode([
      for e in [for c in jsondecode(aws_ecs_task_definition.control.container_definitions) : c if c.name == "dex"][0].environment : e.value
      if e.name == "DEX_CONFIG"
    ][0]).connectors[0].config), "orgs")
    error_message = "an empty github_orgs still limits sign-in to some organization"
  }
}

run "workload_identity_documents_reach_the_api" {
  assert {
    condition     = contains(one(one(aws_lb_listener_rule.api.condition).path_pattern).values, "/oidc/*")
    error_message = "the ALB doesn't route /oidc/* to the api"
  }
}

run "data_survives_destroy_by_default" {
  assert {
    condition = (
      aws_db_instance.this.deletion_protection
      && !aws_db_instance.this.skip_final_snapshot
      && !aws_s3_bucket.artifacts.force_destroy
    )
    error_message = "a destroy could delete the database or the run logs without allow_destroy"
  }
}

run "allow_destroy_lets_the_data_go" {
  variables {
    allow_destroy = true
  }

  assert {
    condition = (
      !aws_db_instance.this.deletion_protection
      && aws_db_instance.this.skip_final_snapshot
      && aws_s3_bucket.artifacts.force_destroy
    )
    error_message = "allow_destroy doesn't let a destroy remove the database and the artifacts bucket"
  }
}

run "no_github_app_by_default" {
  assert {
    condition = length([
      for e in [for c in jsondecode(aws_ecs_task_definition.control.container_definitions) : c if c.name == "api"][0].environment : e
      if e.name == "GITHUB_APP_ID"
    ]) == 0 && !contains(keys(aws_ssm_parameter.secret), "github-app-private-key")
    error_message = "a GitHub App is configured though github_app_id is empty"
  }
}

run "github_app_key_reaches_the_api_decoded" {
  variables {
    github_app_id = "123456"
    # base64 -w0 of the two lines "-----BEGIN KEY-----\nabc\n".
    github_app_private_key_base64 = "LS0tLS1CRUdJTiBLRVktLS0tLQphYmMK"
  }

  assert {
    condition = (
      aws_ssm_parameter.secret["github-app-private-key"].value == "-----BEGIN KEY-----\nabc\n"
      && contains([
        for s in [for c in jsondecode(aws_ecs_task_definition.control.container_definitions) : c if c.name == "api"][0].secrets : s.name
      ], "GITHUB_APP_PRIVATE_KEY")
    )
    error_message = "the GitHub App's key isn't stored as PEM and passed to the api as GITHUB_APP_PRIVATE_KEY"
  }
}

run "github_app_id_without_its_key_is_refused" {
  command = plan

  variables {
    github_app_id = "123456"
  }

  expect_failures = [var.github_app_private_key_base64]
}

run "a_github_login_is_refused_as_root" {
  command = plan

  variables {
    root_github_user_id = "octocat"
  }

  expect_failures = [var.root_github_user_id]
}
