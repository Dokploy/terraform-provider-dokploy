resource "dokploy_compose" "whoami" {
  name           = "whoami"
  environment_id = dokploy_project.shop.default_environment_id

  raw {
    compose_file = file("${path.module}/docker-compose.yml")
  }

  env = {
    LOG_LEVEL = "info"
  }
}

resource "dokploy_compose" "stack" {
  name           = "stack"
  environment_id = dokploy_project.shop.default_environment_id
  compose_type   = "docker-compose"
  compose_path   = "./stack/docker-compose.yml"

  git {
    url    = "https://github.com/acme/infra.git"
    branch = "main"
  }

  delete_volumes_on_destroy = false
}
