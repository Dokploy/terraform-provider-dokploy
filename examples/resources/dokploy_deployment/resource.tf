# Redeploys the compose when its domains or mounts change. It depends on the
# compose and its children, and nothing depends on it, so there is no cycle.
resource "dokploy_deployment" "whoami" {
  compose_id = dokploy_compose.whoami.id
  triggers = {
    domains = sha1(jsonencode([dokploy_domain.whoami]))
  }
  timeout = "15m"
}

# Same for the ports and mounts of an application.
resource "dokploy_deployment" "web" {
  application_id = dokploy_application.web.id
  triggers = {
    mounts = sha1(jsonencode([dokploy_mount.data, dokploy_mount.config]))
    ports  = sha1(jsonencode(dokploy_port.metrics))
  }
}
