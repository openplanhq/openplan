# The cluster template's connection, read from its state. No depends_on on the
# module: that would defer the read to apply and leave these unknown at plan.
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
