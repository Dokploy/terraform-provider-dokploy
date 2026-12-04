# Terraform 1.11+: keep the password out of state with the write-only
# attribute. Bump the version to rotate it. internal_connection_url is null
# in this mode; build the URL from internal_host and internal_port.
ephemeral "random_password" "cache" {
  length  = 32
  special = false
}

resource "dokploy_redis" "cache" {
  name                         = "shop-cache"
  environment_id               = dokploy_project.shop.default_environment_id
  docker_image                 = "redis:7.4"
  database_password_wo         = ephemeral.random_password.cache.result
  database_password_wo_version = 1
}
