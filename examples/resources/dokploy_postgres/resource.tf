resource "dokploy_project" "shop" {
  name = "shop"
}

# Characters Dokploy accepts in database passwords.
resource "random_password" "db" {
  length           = 32
  override_special = "_-.~@#%^&*()+=[]{}|;:,<>?"
}

resource "dokploy_postgres" "db" {
  name              = "shop-db"
  environment_id    = dokploy_project.shop.default_environment_id
  database_name     = "shop"
  database_user     = "shop"
  database_password = random_password.db.result
  docker_image      = "postgres:18.1"
  # server_id       = data.dokploy_server.worker.id # required in Dokploy Cloud

  # Publish on the host only if something outside Dokploy needs it.
  external_port = 15432

  env = {
    TZ = "UTC"
  }
}

# Services on the same server reach the database by its internal URL.
output "database_url" {
  value     = dokploy_postgres.db.internal_connection_url
  sensitive = true
}
