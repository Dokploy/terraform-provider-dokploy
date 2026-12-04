resource "dokploy_domain" "web" {
  application_id   = dokploy_application.web.id
  host             = "shop.example.com"
  port             = 3000
  https            = true
  certificate_type = "letsencrypt"
}

# Compose domains need a redeploy of the compose: see dokploy_deployment.
resource "dokploy_domain" "whoami" {
  compose_id   = dokploy_compose.whoami.id
  service_name = "whoami"
  host         = "whoami.example.com"
  port         = 80
}
