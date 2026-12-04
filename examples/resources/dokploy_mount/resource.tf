resource "dokploy_mount" "data" {
  application_id = dokploy_application.web.id
  type           = "volume"
  volume_name    = "shop-uploads"
  mount_path     = "/app/uploads"
}

resource "dokploy_mount" "config" {
  application_id = dokploy_application.web.id
  type           = "file"
  file_path      = "config.json"
  content        = jsonencode({ feature = true })
  mount_path     = "/app/config.json"
}
