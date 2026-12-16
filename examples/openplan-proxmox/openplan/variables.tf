variable "environment" {
  description = "The environment this stack is, such as prod or bench: openplan is served at openplan.<environment>.<domain>."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,15}$", var.environment))
    error_message = "environment must be lowercase letters, digits and hyphens, starting with a letter, at most 16 characters."
  }
}

variable "domain" {
  description = "The domain under which each environment's hosts live, as in the dependencies template."
  type        = string
  default     = "home.arpa"
}

variable "namespace" {
  description = "The namespace the dependencies template made: empty means openplan-<environment>, as there."
  type        = string
  default     = null

  validation {
    condition     = var.namespace == null || can(regex("^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$", var.namespace))
    error_message = "namespace must be a Kubernetes name: lowercase letters, digits and hyphens, at most 63 characters."
  }
}

variable "chart_repository" {
  description = "The registry the openplan chart comes from: releases at oci://ghcr.io/openplanhq/charts, every develop build at oci://ghcr.io/openplanhq/charts-develop."
  type        = string
  default     = "oci://ghcr.io/openplanhq/charts"
}

variable "chart_version" {
  description = "The openplan chart to install, which also picks its images: a release (0.5.0) or a develop build (0.0.0-develop.146). Changing it upgrades openplan in place."
  type        = string

  validation {
    # One exact version. Helm also takes a range, such as >=0.0.0-0, but a
    # range resolves anew at every plan, so a newer chart would upgrade
    # openplan without anyone changing the stack.
    condition     = can(regex("^[0-9]+\\.[0-9]+\\.[0-9]+(-[0-9A-Za-z.-]+)?$", var.chart_version))
    error_message = "chart_version must be one exact chart version: a release (0.5.0) or a develop build (0.0.0-develop.146)."
  }
}

variable "root_subject" {
  description = "The administrator's OIDC subject: the dependencies template's root_subject output."
  type        = string

  validation {
    condition     = var.root_subject != ""
    error_message = "root_subject is the dependencies template's root_subject output."
  }
}

variable "executor_replicas" {
  description = "Executors; each runs one Terraform run at a time."
  type        = number
  default     = 1

  validation {
    condition     = var.executor_replicas >= 1 && floor(var.executor_replicas) == var.executor_replicas
    error_message = "executor_replicas must be a whole number, at least 1."
  }
}

# Requests equal limits, as the chart has them, so each pod stays Guaranteed
# and an environment never takes more of a node than it reserved: what lets
# several environments share one cluster without one starving another.
variable "api_resources" {
  description = "The api pod's CPU and memory, its requests and limits alike, such as { cpu = \"1\", memory = \"1Gi\" }. Empty keeps the chart's 2 CPUs and 2Gi."
  type = object({
    cpu    = string
    memory = string
  })
  default = null

  validation {
    condition     = var.api_resources == null || can(regex("^([0-9]+m|[0-9]+(\\.[0-9]+)?)$", var.api_resources.cpu))
    error_message = "api_resources.cpu must be a CPU quantity, such as 500m or 1."
  }

  validation {
    condition     = var.api_resources == null || can(regex("^[0-9]+(Mi|Gi)$", var.api_resources.memory))
    error_message = "api_resources.memory must be in Mi or Gi, such as 1Gi."
  }
}

variable "executor_resources" {
  description = "Each executor pod's CPU and memory, its requests and limits alike, such as { cpu = \"1\", memory = \"2Gi\" }. Its one run's sandbox takes 1536 MiB of the memory and the executor 512 MiB, so memory is at least 2Gi. Empty keeps the chart's 2 CPUs and 2Gi."
  type = object({
    cpu    = string
    memory = string
  })
  default = null

  validation {
    condition     = var.executor_resources == null || can(regex("^([0-9]+m|[0-9]+(\\.[0-9]+)?)$", var.executor_resources.cpu))
    error_message = "executor_resources.cpu must be a CPU quantity, such as 500m or 1."
  }

  # The chart's sandbox (1536 MiB) and the executor beside it (512 MiB) are
  # counted in this pod; less memory and the kernel kills the run mid-apply.
  validation {
    condition = var.executor_resources == null || (
      can(regex("^[0-9]+(Mi|Gi)$", var.executor_resources.memory)) &&
      try(tonumber(regex("^[0-9]+", var.executor_resources.memory)) * (endswith(var.executor_resources.memory, "Gi") ? 1024 : 1), 0) >= 2048
    )
    error_message = "executor_resources.memory must be in Mi or Gi and at least 2Gi: the run's 1536 MiB sandbox and the executor's 512 MiB are counted in the pod."
  }
}

variable "cluster_workspace" {
  description = "The workspace of the cluster template, on this stack or the cluster's own, shown in its run logs (\"Switched to workspace\"). Set, the connection comes from that template's state and no TF_VAR_kube_* credential is needed."
  type        = string
  default     = null
}

variable "state_bucket" {
  description = "The bucket the cluster template's state is in: the one in TF_CLI_ARGS_init."
  type        = string
  default     = null

  validation {
    condition     = var.cluster_workspace == null || var.state_bucket != null
    error_message = "state_bucket is needed to read the cluster template's state: the bucket in TF_CLI_ARGS_init."
  }
}

# The connection is credentials, never stack config:
# set them as stack credentials named TF_VAR_<variable>. The null default keeps
# them out of the stack's form, and the check turns a missing one into a plan
# error that names the credential. Certificates are base64, as kubeconfig
# holds them, because a credential's value is one line and a PEM is several.

variable "kube_host" {
  description = "The cluster's API server URL. Credential TF_VAR_kube_host."
  type        = string
  default     = null

  validation {
    condition     = var.cluster_workspace != null || var.kube_host != null
    error_message = "Set cluster_workspace to read the cluster template's state, or the stack credential TF_VAR_kube_host to the cluster's API server URL."
  }
}

variable "kube_cluster_ca_data" {
  description = "Base64 PEM of the CA that signed the API server's certificate, as kubeconfig's certificate-authority-data. Credential TF_VAR_kube_cluster_ca_data."
  type        = string
  default     = null

  validation {
    condition     = var.cluster_workspace != null || var.kube_cluster_ca_data != null
    error_message = "Set cluster_workspace to read the cluster template's state, or the stack credential TF_VAR_kube_cluster_ca_data to the cluster CA, base64 as in kubeconfig's certificate-authority-data."
  }
}

variable "kube_client_certificate_data" {
  description = "Base64 PEM of a cluster-admin client certificate, as kubeconfig's client-certificate-data. Credential TF_VAR_kube_client_certificate_data."
  type        = string
  default     = null

  validation {
    condition     = var.cluster_workspace != null || var.kube_client_certificate_data != null
    error_message = "Set cluster_workspace to read the cluster template's state, or the stack credential TF_VAR_kube_client_certificate_data to the admin client certificate, base64 as in kubeconfig's client-certificate-data."
  }
}

variable "kube_client_key_data" {
  description = "Base64 PEM of that certificate's key, as kubeconfig's client-key-data. Credential TF_VAR_kube_client_key_data."
  type        = string
  default     = null
  sensitive   = true

  validation {
    condition     = var.cluster_workspace != null || var.kube_client_key_data != null
    error_message = "Set cluster_workspace to read the cluster template's state, or the stack credential TF_VAR_kube_client_key_data to the admin client key, base64 as in kubeconfig's client-key-data."
  }
}

variable "kube_tls_server_name" {
  description = "The name to check the API server's certificate against, when kube_host's address isn't in it (Docker Desktop: kubernetes.docker.internal)."
  type        = string
  default     = null
}
