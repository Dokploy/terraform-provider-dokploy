resource "dokploy_project" "shop" {
  name        = "shop"
  description = "Storefront and its databases"

  # Shared by every service in the project: reference them from a service as
  # "$${{project.FEATURE_FLAG}}" ($$ escapes Terraform interpolation).
  env = {
    FEATURE_FLAG = "on"
  }

  # Variables of the production environment created with the project.
  default_environment_env = {
    REGION = "eu-west"
  }
}
