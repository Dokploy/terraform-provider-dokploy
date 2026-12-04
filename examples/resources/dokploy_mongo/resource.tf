resource "dokploy_mongo" "db" {
  name           = "shop-mongo"
  environment_id = dokploy_project.shop.default_environment_id
  database_user  = "shop"
  docker_image   = "mongo:7.0"
  replica_sets   = false
}
