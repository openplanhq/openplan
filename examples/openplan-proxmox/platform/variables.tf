variable "dns_mode" {
  description = "k3s makes k3s's coredns-custom ConfigMap, where each environment's dependencies template writes the rewrite of its Dex host; none leaves CoreDNS alone, for a cluster whose CoreDNS has no import hook (Docker Desktop), where the rewrites are made by hand."
  type        = string
  default     = "k3s"

  validation {
    condition     = contains(["k3s", "none"], var.dns_mode)
    error_message = "dns_mode must be k3s or none."
  }
}

variable "adopt_existing" {
  description = "Take the Traefik release, its namespace and coredns-custom into this template's state on its first apply, for a cluster whose dependencies template installed them before this template existed. Leave it off on a new cluster."
  type        = bool
  default     = false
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
