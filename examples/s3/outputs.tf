output "templates_url" {
  description = "Where published templates are read from: a template's link is this, then <openplan version>/connect-aws.yaml."
  value       = "https://${var.bucket_name}.s3.${var.region}.amazonaws.com/templates/"
}
