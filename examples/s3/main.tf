# The bucket Connect AWS links to. Every user's plan and apply roles are made
# from a template in it, so it holds nothing else, anyone can read it, and
# once published a template never changes or disappears.
resource "aws_s3_bucket" "templates" {
  bucket = var.bucket_name

  # Object Lock can only be turned on when a bucket is made.
  object_lock_enabled = true
}

resource "aws_s3_bucket_versioning" "templates" {
  bucket = aws_s3_bucket.templates.id

  versioning_configuration {
    status = "Enabled"
  }
}

resource "aws_s3_bucket_object_lock_configuration" "templates" {
  bucket = aws_s3_bucket.templates.id

  rule {
    default_retention {
      # COMPLIANCE, not GOVERNANCE: no permission, the root user's included,
      # deletes a locked version or shortens its lock.
      mode = "COMPLIANCE"
      days = var.retention_days
    }
  }
}

# ACLs off, so the bucket policy is all that grants access.
resource "aws_s3_bucket_ownership_controls" "templates" {
  bucket = aws_s3_bucket.templates.id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_public_access_block" "templates" {
  bucket = aws_s3_bucket.templates.id

  block_public_acls  = true
  ignore_public_acls = true

  # Off, because anyone reading a template is the point. CloudFormation's
  # prefilled links accept only an S3 URL, so no CDN can stand in front, and
  # the bucket policy is the whole of what's public.
  block_public_policy     = false
  restrict_public_buckets = false
}

# S3's own keys, not KMS: an anonymous read can't use a KMS key.
resource "aws_s3_bucket_server_side_encryption_configuration" "templates" {
  bucket = aws_s3_bucket.templates.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_policy" "templates" {
  bucket = aws_s3_bucket.templates.id

  # S3 refuses a public policy while the public access block blocks one, and
  # a new bucket blocks them until that resource says otherwise.
  depends_on = [aws_s3_bucket_public_access_block.templates]

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        # GetObjectVersion as well, for a link pinned with ?versionId=. No
        # ListBucket: nobody needs to see what else is there.
        Sid       = "ReadTemplates"
        Effect    = "Allow"
        Principal = "*"
        Action    = ["s3:GetObject", "s3:GetObjectVersion"]
        Resource  = "${aws_s3_bucket.templates.arn}/templates/*"
      },
      {
        Sid       = "PublishTemplates"
        Effect    = "Allow"
        Principal = { AWS = var.publisher_role_arns }
        Action    = "s3:PutObject"
        Resource  = "${aws_s3_bucket.templates.arn}/templates/*"
      },
      {
        # An administrator's s3:* in their own IAM policy doesn't reach past
        # this either.
        Sid       = "OnlyPublishersWrite"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:PutObject"
        Resource  = "${aws_s3_bucket.templates.arn}/*"
        Condition = { StringNotEquals = { "aws:PrincipalArn" = var.publisher_role_arns } }
      },
      {
        # Every write must say If-None-Match: *, so it can make a new key but
        # never replace what is already published under one. The same rule
        # refuses multipart uploads, whose parts can't carry the header; a
        # template is far below their size.
        Sid       = "NeverReplace"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:PutObject"
        Resource  = "${aws_s3_bucket.templates.arn}/*"
        Condition = { Null = { "s3:if-none-match" = "true" } }
      },
      {
        # Object Lock keeps every version, but a delete without a version ID
        # still adds a delete marker, and a new upload may then take the key.
        Sid       = "NeverDelete"
        Effect    = "Deny"
        Principal = "*"
        Action    = ["s3:DeleteObject", "s3:DeleteObjectVersion"]
        Resource  = "${aws_s3_bucket.templates.arn}/*"
      },
      {
        Sid       = "HttpsOnly"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:*"
        Resource  = [aws_s3_bucket.templates.arn, "${aws_s3_bucket.templates.arn}/*"]
        Condition = { Bool = { "aws:SecureTransport" = "false" } }
      },
    ]
  })
}

# Who reads the templates and how often, so abuse shows. S3 delivers its
# access logs only to a bucket in the same account and Region, encrypted with
# S3's own keys and without Object Lock, hence a second bucket.
resource "aws_s3_bucket_logging" "templates" {
  bucket        = aws_s3_bucket.templates.id
  target_bucket = aws_s3_bucket.logs.id
  target_prefix = "templates/"
}

resource "aws_s3_bucket" "logs" {
  bucket = "${var.bucket_name}-logs"
}

resource "aws_s3_bucket_ownership_controls" "logs" {
  bucket = aws_s3_bucket.logs.id

  rule {
    object_ownership = "BucketOwnerEnforced"
  }
}

resource "aws_s3_bucket_public_access_block" "logs" {
  bucket = aws_s3_bucket.logs.id

  block_public_acls       = true
  ignore_public_acls      = true
  block_public_policy     = true
  restrict_public_buckets = true
}

resource "aws_s3_bucket_server_side_encryption_configuration" "logs" {
  bucket = aws_s3_bucket.logs.id

  rule {
    apply_server_side_encryption_by_default {
      sse_algorithm = "AES256"
    }
  }
}

resource "aws_s3_bucket_lifecycle_configuration" "logs" {
  bucket = aws_s3_bucket.logs.id

  rule {
    id     = "expire"
    status = "Enabled"

    filter {}

    expiration {
      days = var.log_retention_days
    }
  }
}

resource "aws_s3_bucket_policy" "logs" {
  bucket = aws_s3_bucket.logs.id

  policy = jsonencode({
    Version = "2012-10-17"
    Statement = [
      {
        # With ACLs off, this is how S3's log delivery gets in, and only for
        # the templates bucket's logs.
        Sid       = "DeliverAccessLogs"
        Effect    = "Allow"
        Principal = { Service = "logging.s3.amazonaws.com" }
        Action    = "s3:PutObject"
        Resource  = "${aws_s3_bucket.logs.arn}/*"
        Condition = {
          ArnLike      = { "aws:SourceArn" = aws_s3_bucket.templates.arn }
          StringEquals = { "aws:SourceAccount" = var.account_id }
        }
      },
      {
        Sid       = "HttpsOnly"
        Effect    = "Deny"
        Principal = "*"
        Action    = "s3:*"
        Resource  = [aws_s3_bucket.logs.arn, "${aws_s3_bucket.logs.arn}/*"]
        Condition = { Bool = { "aws:SecureTransport" = "false" } }
      },
    ]
  })
}

# Downloads are billed to this account. A template is a few KB, so even heavy
# downloading costs little, but someone should hear about it when it adds up.
# The budget covers the whole account, which is why the bucket gets one of its
# own.
resource "aws_budgets_budget" "monthly" {
  name         = "${var.bucket_name}-monthly"
  budget_type  = "COST"
  limit_amount = tostring(var.monthly_budget_usd)
  limit_unit   = "USD"
  time_unit    = "MONTHLY"

  notification {
    comparison_operator        = "GREATER_THAN"
    threshold                  = 100
    threshold_type             = "PERCENTAGE"
    notification_type          = "ACTUAL"
    subscriber_email_addresses = var.alert_emails
  }
}
