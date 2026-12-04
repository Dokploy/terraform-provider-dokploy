resource "dokploy_mysql" "db" {
  name           = "shop-mysql"
  environment_id = dokploy_project.shop.default_environment_id
  database_name  = "shop"
  database_user  = "shop"
  docker_image   = "mysql:8.4"
  # database_password and database_root_password are generated when omitted.
}
