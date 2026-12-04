data "dokploy_organization" "this" {}

# Fail early if the API key belongs to another organization.
resource "terraform_data" "org_guard" {
  lifecycle {
    precondition {
      condition     = data.dokploy_organization.this.name == "Acme"
      error_message = "The Dokploy API key does not belong to the Acme organization."
    }
  }
}
