# The cluster template's connection, read from its state. Nothing here may
# depend on a resource or pass the module a value unknown at plan: either
# defers the read to apply and leaves both providers unconfigured at plan.
module "cluster" {
  source            = "../modules/cluster"
  cluster_workspace = var.cluster_workspace
  state_bucket      = var.state_bucket
}

provider "kubernetes" {
  host                   = module.cluster.host
  cluster_ca_certificate = module.cluster.cluster_ca_certificate
  client_certificate     = module.cluster.client_certificate
  client_key             = module.cluster.client_key
}

provider "helm" {
  kubernetes = {
    host                   = module.cluster.host
    cluster_ca_certificate = module.cluster.cluster_ca_certificate
    client_certificate     = module.cluster.client_certificate
    client_key             = module.cluster.client_key
  }
}
