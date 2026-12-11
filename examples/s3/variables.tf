variable "account_id" {
  description = "The AWS account the bucket belongs in, 12 digits. Runs with credentials for any other account are refused."
  type        = string

  validation {
    condition     = can(regex("^[0-9]{12}$", var.account_id))
    error_message = "account_id must be 12 digits, without dashes: the console shows 1234-5678-9012, which is 123456789012."
  }
}

variable "region" {
  description = "The Region the bucket is in. Any works: CloudFormation reads a template from any Region."
  type        = string
  default     = "us-east-1"
}

variable "bucket_name" {
  description = "The bucket's name, which every openplan release links to, so it never changes. The access-log bucket is named after it, with -logs."
  type        = string

  validation {
    # No dots: a dotted name doesn't match the certificate of the bucket's
    # https://<name>.s3.<region>.amazonaws.com address. At most 58 characters,
    # so the log bucket's name, with -logs, fits S3's 63.
    condition     = can(regex("^[a-z0-9][a-z0-9-]{1,56}[a-z0-9]$", var.bucket_name))
    error_message = "bucket_name must be 3 to 58 lowercase letters, digits and hyphens, starting and ending with a letter or digit."
  }
}

variable "publisher_role_arns" {
  description = "The IAM roles that may publish templates, such as the release pipeline's. Nobody else can write to the bucket, the account's administrators included."
  type        = list(string)

  validation {
    condition     = length(var.publisher_role_arns) > 0 && alltrue([for arn in var.publisher_role_arns : can(regex("^arn:aws:iam::[0-9]{12}:role/.+$", arn))])
    error_message = "publisher_role_arns must name at least one IAM role, as arn:aws:iam::<account>:role/<name>."
  }
}

variable "retention_days" {
  description = "How long a published template is locked: until then nobody, the root user included, can delete or replace it. An openplan release links to its template for as long as anyone runs it."
  type        = number
  default     = 3650

  validation {
    condition     = var.retention_days >= 1 && floor(var.retention_days) == var.retention_days
    error_message = "retention_days must be a whole number of days, at least 1."
  }
}

variable "log_retention_days" {
  description = "How long the bucket's access logs are kept."
  type        = number
  default     = 365

  validation {
    condition     = var.log_retention_days >= 1 && floor(var.log_retention_days) == var.log_retention_days
    error_message = "log_retention_days must be a whole number of days, at least 1."
  }
}

variable "monthly_budget_usd" {
  description = "The account's monthly spend, in US dollars, above which alert_emails are told."
  type        = number
  default     = 10

  validation {
    condition     = var.monthly_budget_usd > 0
    error_message = "monthly_budget_usd must be more than 0."
  }
}

variable "alert_emails" {
  description = "Who is told when the account's spend passes monthly_budget_usd."
  type        = list(string)

  validation {
    condition     = length(var.alert_emails) > 0
    error_message = "alert_emails must name at least one address: a public bucket's downloads are billed to this account, and someone has to know when they add up."
  }
}
