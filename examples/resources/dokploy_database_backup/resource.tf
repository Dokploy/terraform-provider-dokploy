resource "dokploy_database_backup" "nightly" {
  postgres_id       = dokploy_postgres.main.id
  destination_id    = dokploy_destination.s3.id
  database          = "app"
  schedule          = "0 3 * * *"
  prefix            = "postgres/main"
  keep_latest_count = 14
}

# A database running inside a compose service.
resource "dokploy_database_backup" "compose_db" {
  compose_id     = dokploy_compose.stack.id
  service_name   = "db"
  database_type  = "postgres"
  metadata       = { databaseUser = "app" }
  destination_id = dokploy_destination.s3.id
  database       = "app"
  schedule       = "0 4 * * *"
  prefix         = "compose/stack"
}
