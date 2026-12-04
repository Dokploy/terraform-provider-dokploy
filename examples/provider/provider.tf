terraform {
  required_providers {
    dokploy = {
      source = "dokploy/dokploy"
    }
  }
}

# url and api_key fall back to DOKPLOY_URL and DOKPLOY_API_KEY.
provider "dokploy" {
  url     = "https://dokploy.example.com"
  api_key = var.dokploy_api_key
}

variable "dokploy_api_key" {
  type      = string
  sensitive = true
}
