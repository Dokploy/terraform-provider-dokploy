resource "dokploy_project" "shop" {
  name = "shop"
}

resource "dokploy_environment" "staging" {
  project_id  = dokploy_project.shop.id
  name        = "staging"
  description = "Pre-production"

  env = {
    LOG_LEVEL = "debug"
    # Dokploy reference to a project variable, escaped for HCL.
    UPSTREAM = "$${{project.FEATURE_FLAG}}"
  }
}
