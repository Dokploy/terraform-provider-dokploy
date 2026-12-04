data "dokploy_project" "shop" {
  name = "shop"
}

data "dokploy_environment" "production" {
  project_id = data.dokploy_project.shop.id
  name       = "production"
}
