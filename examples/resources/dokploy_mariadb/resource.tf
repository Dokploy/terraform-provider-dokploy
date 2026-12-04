resource "dokploy_mariadb" "db" {
  name                   = "shop-mariadb"
  environment_id         = dokploy_project.shop.default_environment_id
  database_name          = "shop"
  database_user          = "shop"
  database_root_password = var.mariadb_root_password
  docker_image           = "mariadb:11.4"
}
