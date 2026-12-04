resource "dokploy_registry" "ghcr" {
  registry_name = "GitHub"
  registry_url  = "ghcr.io"
  username      = "acme-bot"
  password      = var.ghcr_token
  image_prefix  = "ghcr.io/acme"
}
