locals {
  namespace     = coalesce(var.namespace, "openplan-${var.environment}")
  openplan_host = "openplan.${var.environment}.${var.domain}"

  # Set only when given, so an install that sets neither keeps the chart's
  # defaults and its values don't change.
  api_resources      = var.api_resources == null ? {} : { resources = { requests = var.api_resources, limits = var.api_resources } }
  executor_resources = var.executor_resources == null ? {} : { resources = { requests = var.executor_resources, limits = var.executor_resources } }
}

# The published chart at one version. No image tag is set, so the chart runs
# the images of the build it was published with: chart and images can't
# drift apart, and the template installs the same thing from any git ref.
# The names below are the Secrets and Services the dependencies template
# makes, openplan's keys included: they encrypt what its Postgres holds, so
# they live and die with it, not with this release.
resource "helm_release" "openplan" {
  name       = "openplan"
  namespace  = local.namespace
  repository = var.chart_repository
  chart      = "openplan"
  version    = var.chart_version
  wait       = true
  timeout    = 600
  # One Secret per revision otherwise, forever.
  max_history = 10

  values = [yamlencode({
    temporal = { address = "temporal:7233" }
    postgres = { urlSecret = { name = "openplan-credentials", key = "database-url" } }
    valkey = {
      api      = { urlSecret = { name = "openplan-credentials", key = "valkey-api-url" } }
      executor = { urlSecret = { name = "openplan-credentials", key = "valkey-executor-url" } }
    }
    s3 = {
      bucket                = "openplan-artifacts"
      region                = "us-east-1"
      endpoint              = "http://minio:9000"
      forcePathStyle        = true
      accessKeyIDSecret     = { name = "openplan-dependencies", key = "minio-root-user" }
      secretAccessKeySecret = { name = "openplan-dependencies", key = "minio-root-password" }
    }
    oidc = {
      issuerURL          = "https://dex.${var.environment}.${var.domain}/dex"
      clientID           = "openplan-api"
      clientSecretSecret = { name = "openplan-dependencies", key = "oidc-client-secret" }
    }
    api = merge({
      rootSubject                   = var.root_subject
      sessionEncryptionKeySecret    = { name = "openplan-keys", key = "session-encryption-key" }
      credentialEncryptionKeySecret = { name = "openplan-keys", key = "credential-encryption-key" }
      trustedCASecret               = "openplan-trusted-ca"
    }, local.api_resources)
    executor = merge({ replicas = var.executor_replicas }, local.executor_resources)
    ingress = {
      className     = "traefik"
      host          = local.openplan_host
      tlsSecretName = "openplan-tls"
    }
  })]
}
