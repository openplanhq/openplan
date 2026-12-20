mock_provider "kubernetes" {}
mock_provider "helm" {}

variables {
  cluster_workspace = "openplan-cluster"
  state_bucket      = "openplan-state"
}

override_module {
  target = module.cluster
  outputs = {
    host                   = "https://10.10.10.10:6443"
    cluster_ca_certificate = "ca"
    client_certificate     = "cert"
    client_key             = "key"
  }
}

run "chart_matches_docker_desktop" {
  # deploy/docker-desktop/argocd/apps/argocd.yaml pins the same version.
  assert {
    condition     = helm_release.argocd.repository == "https://argoproj.github.io/argo-helm" && helm_release.argocd.chart == "argo-cd" && helm_release.argocd.version == "10.11.6"
    error_message = "Argo CD isn't chart 10.11.6 from argoproj.github.io"
  }

  assert {
    condition     = helm_release.argocd.namespace == "argocd"
    error_message = "Argo CD isn't in the namespace argocd"
  }
}

run "ui_behind_traefik" {
  assert {
    condition     = yamldecode(helm_release.argocd.values[0]).server.ingress.hostname == "argocd.live.openplan.run" && yamldecode(helm_release.argocd.values[0]).server.ingress.ingressClassName == "traefik"
    error_message = "Argo CD's UI isn't at argocd.live.openplan.run through Traefik"
  }

  assert {
    # Traefik's default certificate covers *.live.openplan.run.
    condition     = yamldecode(helm_release.argocd.values[0]).server.ingress.tls == false
    error_message = "Argo CD's Ingress asks for a TLS Secret of its own"
  }

  assert {
    # Traefik terminates TLS, so the server speaks plain HTTP behind it.
    condition     = yamldecode(helm_release.argocd.values[0]).configs.params["server.insecure"] == true
    error_message = "Argo CD's server isn't plain HTTP behind Traefik"
  }
}

run "domain_drives_host" {
  variables {
    domain = "x.example.com"
  }

  assert {
    condition     = yamldecode(helm_release.argocd.values[0]).server.ingress.hostname == "argocd.x.example.com"
    error_message = "Argo CD's host doesn't follow domain"
  }
}

run "root_application" {
  # The one Application openplan makes: Argo CD can't register its first
  # Application itself. Everything else it runs comes from this folder in git.
  assert {
    condition     = helm_release.apps.repository == "https://argoproj.github.io/argo-helm" && helm_release.apps.chart == "argocd-apps" && helm_release.apps.version == "2.0.10" && helm_release.apps.namespace == "argocd"
    error_message = "the root Application isn't chart argocd-apps 2.0.10 from argoproj.github.io, in argocd"
  }

  assert {
    condition = yamldecode(helm_release.apps.values[0]).applications == {
      "openplan-proxmox" = {
        namespace = "argocd"
        project   = "default"
        source = {
          repoURL        = "https://github.com/openplanhq/openplan.git"
          targetRevision = "develop"
          path           = "deploy/proxmox/argocd/apps"
        }
        destination = {
          server    = "https://kubernetes.default.svc"
          namespace = "argocd"
        }
        syncPolicy = { automated = { prune = true, selfHeal = true } }
      }
    }
    error_message = "the root Application isn't openplan-proxmox on deploy/proxmox/argocd/apps at develop, syncing itself, with no finalizer"
  }
}

run "apps_revision_reaches_the_root" {
  # How a branch is tried on the cluster before it merges.
  variables {
    apps_revision = "feat/proxmox-prod"
  }

  assert {
    condition     = yamldecode(helm_release.apps.values[0]).applications["openplan-proxmox"].source.targetRevision == "feat/proxmox-prod"
    error_message = "apps_revision doesn't reach the root Application"
  }
}

run "waits_for_a_cold_pull" {
  # Helm's default wait is 5 minutes. On the Proxmox cluster, a node pulling
  # several images at once took 4m55s for CloudNativePG's 40 MB operator, and
  # Helm marked the release failed seconds before the pod started.
  assert {
    condition     = helm_release.argocd.timeout == 900
    error_message = "helm_release.argocd waits ${helm_release.argocd.timeout}s, not 900"
  }
}

run "applicationset_on" {
  # The previews are an ApplicationSet, which only its controller expands.
  assert {
    condition     = yamldecode(helm_release.argocd.values[0]).applicationSet.replicas == 1
    error_message = "Argo CD's ApplicationSet controller is off"
  }
}

run "github_token_stored" {
  # The previews' pull-request generator reads it from here.
  variables {
    github_token = "github_pat_example"
  }

  assert {
    condition     = kubernetes_secret_v1.github_token.metadata[0].name == "github-token" && kubernetes_secret_v1.github_token.metadata[0].namespace == "argocd"
    error_message = "the token isn't the Secret argocd/github-token"
  }

  assert {
    condition     = nonsensitive(kubernetes_secret_v1.github_token.data.token) == "github_pat_example"
    error_message = "the Secret's token key isn't github_token"
  }
}

run "no_github_token_empty_secret" {
  # Optional, but the Secret must exist: Argo CD's generator errors on a
  # missing Secret, and reads an empty token as "unauthenticated".
  assert {
    condition     = nonsensitive(kubernetes_secret_v1.github_token.data.token) == ""
    error_message = "with no token, there's no Secret with an empty one"
  }
}
