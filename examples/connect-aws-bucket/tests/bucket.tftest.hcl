mock_provider "aws" {}

# S3's ARN for a bucket is arn:aws:s3:::<name>, which the mock can't know.
override_resource {
  target = aws_s3_bucket.templates
  values = { arn = "arn:aws:s3:::openplan-templates" }
}

override_resource {
  target = aws_s3_bucket.logs
  values = { arn = "arn:aws:s3:::openplan-templates-logs" }
}

variables {
  account_id          = "123456789012"
  bucket_name         = "openplan-templates"
  publisher_role_arns = ["arn:aws:iam::123456789012:role/openplan-release"]
  alert_emails        = ["alerts@example.com"]
}

run "anyone_reads_templates_and_their_versions" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s if s.Sid == "ReadTemplates"]) == {
      Sid       = "ReadTemplates"
      Effect    = "Allow"
      Principal = "*"
      Action    = ["s3:GetObject", "s3:GetObjectVersion"]
      Resource  = "arn:aws:s3:::openplan-templates/templates/*"
    }
    error_message = "the bucket policy doesn't let anyone read templates/ and its versions"
  }
}

run "publishers_write_templates" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s if s.Sid == "PublishTemplates"]) == {
      Sid       = "PublishTemplates"
      Effect    = "Allow"
      Principal = { AWS = ["arn:aws:iam::123456789012:role/openplan-release"] }
      Action    = "s3:PutObject"
      Resource  = "arn:aws:s3:::openplan-templates/templates/*"
    }
    error_message = "the bucket policy doesn't let the publisher write templates/"
  }
}

run "nobody_else_writes" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s if s.Sid == "OnlyPublishersWrite"]) == {
      Sid       = "OnlyPublishersWrite"
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:PutObject"
      Resource  = "arn:aws:s3:::openplan-templates/*"
      Condition = { StringNotEquals = { "aws:PrincipalArn" = ["arn:aws:iam::123456789012:role/openplan-release"] } }
    }
    error_message = "the bucket policy doesn't refuse writes from anyone but the publisher"
  }
}

run "a_write_never_replaces_a_template" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s if s.Sid == "NeverReplace"]) == {
      Sid       = "NeverReplace"
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:PutObject"
      Resource  = "arn:aws:s3:::openplan-templates/*"
      Condition = { Null = { "s3:if-none-match" = "true" } }
    }
    error_message = "the bucket policy doesn't refuse a write without If-None-Match"
  }
}

run "nothing_is_deleted" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s if s.Sid == "NeverDelete"]) == {
      Sid       = "NeverDelete"
      Effect    = "Deny"
      Principal = "*"
      Action    = ["s3:DeleteObject", "s3:DeleteObjectVersion"]
      Resource  = "arn:aws:s3:::openplan-templates/*"
    }
    error_message = "the bucket policy doesn't refuse deletes, delete markers included"
  }
}

run "plain_http_refused" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s if s.Sid == "HttpsOnly"]) == {
      Sid       = "HttpsOnly"
      Effect    = "Deny"
      Principal = "*"
      Action    = "s3:*"
      Resource  = ["arn:aws:s3:::openplan-templates", "arn:aws:s3:::openplan-templates/*"]
      Condition = { Bool = { "aws:SecureTransport" = "false" } }
    }
    error_message = "the bucket policy doesn't refuse plain HTTP"
  }
}

run "the_policy_grants_nothing_else" {
  assert {
    condition     = [for s in jsondecode(aws_s3_bucket_policy.templates.policy).Statement : s.Sid] == ["ReadTemplates", "PublishTemplates", "OnlyPublishersWrite", "NeverReplace", "NeverDelete", "HttpsOnly"]
    error_message = "the bucket policy has statements the tests above don't cover"
  }
}

run "acls_grant_nothing" {
  assert {
    condition     = aws_s3_bucket_ownership_controls.templates.rule[0].object_ownership == "BucketOwnerEnforced" && aws_s3_bucket_public_access_block.templates.block_public_acls && aws_s3_bucket_public_access_block.templates.ignore_public_acls
    error_message = "the templates bucket still honours ACLs"
  }
}

run "templates_locked_in_compliance_mode" {
  assert {
    condition     = aws_s3_bucket.templates.object_lock_enabled && aws_s3_bucket_object_lock_configuration.templates.rule[0].default_retention[0].mode == "COMPLIANCE" && aws_s3_bucket_object_lock_configuration.templates.rule[0].default_retention[0].days == 3650
    error_message = "published templates aren't locked in COMPLIANCE mode for 3650 days"
  }
}

run "only_this_bucket_delivers_logs" {
  assert {
    condition = one([for s in jsondecode(aws_s3_bucket_policy.logs.policy).Statement : s if s.Sid == "DeliverAccessLogs"]) == {
      Sid       = "DeliverAccessLogs"
      Effect    = "Allow"
      Principal = { Service = "logging.s3.amazonaws.com" }
      Action    = "s3:PutObject"
      Resource  = "arn:aws:s3:::openplan-templates-logs/*"
      Condition = {
        ArnLike      = { "aws:SourceArn" = "arn:aws:s3:::openplan-templates" }
        StringEquals = { "aws:SourceAccount" = "123456789012" }
      }
    }
    error_message = "the log bucket doesn't take logs from the templates bucket alone"
  }
}

run "templates_url" {
  assert {
    condition     = output.templates_url == "https://openplan-templates.s3.us-east-1.amazonaws.com/templates/"
    error_message = "templates_url is ${output.templates_url}"
  }
}

run "dashed_account_id_refused" {
  command = plan

  variables {
    account_id = "1234-5678-9012"
  }

  expect_failures = [var.account_id]
}

run "dotted_bucket_name_refused" {
  command = plan

  variables {
    bucket_name = "openplan.templates"
  }

  expect_failures = [var.bucket_name]
}

run "no_publisher_refused" {
  command = plan

  variables {
    publisher_role_arns = []
  }

  expect_failures = [var.publisher_role_arns]
}

run "publisher_user_refused" {
  command = plan

  variables {
    publisher_role_arns = ["arn:aws:iam::123456789012:user/release"]
  }

  expect_failures = [var.publisher_role_arns]
}

run "no_alert_email_refused" {
  command = plan

  variables {
    alert_emails = []
  }

  expect_failures = [var.alert_emails]
}
