data "dokploy_project" "shop" {
  name = "shop"
}

output "shop_production_environment" {
  value = data.dokploy_project.shop.default_environment_id
}
