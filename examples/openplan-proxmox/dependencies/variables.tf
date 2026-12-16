variable "environment" {
  description = "The openplan environment this stack is, such as prod or dev, one of several a cluster can run. It names the hosts: openplan.<environment>.<domain>."
  type        = string

  validation {
    condition     = can(regex("^[a-z][a-z0-9-]{0,15}$", var.environment))
    error_message = "environment must be lowercase letters, digits and hyphens, starting with a letter, at most 16 characters."
  }
}

variable "domain" {
  description = "The domain under which each environment's hosts live. home.arpa is reserved for home networks."
  type        = string
  default     = "home.arpa"
}

variable "namespace" {
  description = "The namespace openplan and its dependencies run in. Empty means openplan-<environment>, so every environment on a cluster has its own."
  type        = string
  default     = null

  validation {
    condition     = var.namespace == null || can(regex("^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$", var.namespace))
    error_message = "namespace must be a Kubernetes name: lowercase letters, digits and hyphens, at most 63 characters."
  }
}

variable "dns_mode" {
  description = "How pods reach Dex at the browser's name: k3s writes this environment's rewrite into coredns-custom, which the platform template makes; none leaves CoreDNS alone, for a cluster whose CoreDNS has no import hook (Docker Desktop), where the rewrite is made by hand."
  type        = string
  default     = "k3s"

  validation {
    condition     = contains(["k3s", "none"], var.dns_mode)
    error_message = "dns_mode must be k3s or none."
  }
}

variable "dex_admin_email" {
  description = "The email the first administrator signs in to Dex with."
  type        = string
}

variable "dex_admin_user_id" {
  description = "The administrator's Dex userID, which fixes their OIDC subject (root_subject). Empty derives a stable one from the issuer."
  type        = string
  default     = null

  validation {
    condition     = var.dex_admin_user_id == null || can(regex("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$", var.dex_admin_user_id))
    error_message = "dex_admin_user_id must be a lowercase UUID."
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

# The connection and the password hash are credentials, never stack config:
# set them as stack credentials named TF_VAR_<variable>. The null default keeps
# them out of the stack's form, and the check turns a missing one into a plan
# error that names the credential. Certificates are base64, as kubeconfig
# holds them, because a credential's value is one line and a PEM is several.

variable "dex_admin_password_hash" {
  description = "bcrypt hash of the administrator's Dex password. Credential TF_VAR_dex_admin_password_hash."
  type        = string
  default     = null
  sensitive   = true

  validation {
    condition     = var.dex_admin_password_hash != null
    error_message = "Set the stack credential TF_VAR_dex_admin_password_hash to a bcrypt hash of the administrator's password."
  }

  # A plaintext password would pass Dex's config load and crash-loop Dex, and
  # the apply would sit out its rollout timeout before saying so.
  validation {
    condition     = var.dex_admin_password_hash == null || can(regex("^\\$2[aby]\\$[0-9]{2}\\$[./A-Za-z0-9]{53}$", var.dex_admin_password_hash))
    error_message = "TF_VAR_dex_admin_password_hash must be a bcrypt hash, not the password: htpasswd -BnC 10 admin | cut -d: -f2"
  }
}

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
