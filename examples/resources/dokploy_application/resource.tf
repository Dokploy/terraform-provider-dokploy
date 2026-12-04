resource "dokploy_project" "shop" {
  name = "shop"
}

resource "dokploy_application" "web" {
  name           = "web"
  environment_id = dokploy_project.shop.default_environment_id

  docker {
    image = "ghcr.io/acme/shop:1.4.2"
  }

  env = {
    PORT = "3000"
    # Dokploy reference to a project variable, escaped for HCL.
    FEATURE_FLAG = "$${{project.FEATURE_FLAG}}"
  }

  # Redeploy without changing the config, e.g. with the commit SHA from CI.
  deploy_trigger = {
    sha = var.commit_sha
  }
}

data "dokploy_github_provider" "acme" {
  name = "acme"
}

resource "dokploy_application" "api" {
  name           = "api"
  environment_id = dokploy_project.shop.default_environment_id
  build_type     = "dockerfile"
  dockerfile     = "Dockerfile"

  github {
    github_id  = data.dokploy_github_provider.acme.id
    owner      = "acme"
    repository = "api"
    branch     = "main"
  }

  build_args = {
    NODE_ENV = "production"
  }
}

variable "commit_sha" {
  type = string
}
