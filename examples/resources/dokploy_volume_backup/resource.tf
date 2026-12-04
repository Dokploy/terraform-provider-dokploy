resource "dokploy_volume_backup" "uploads" {
  name            = "uploads"
  application_id  = dokploy_application.web.id
  volume_name     = "web-uploads"
  destination_id  = dokploy_destination.s3.id
  prefix          = "volumes/uploads"
  cron_expression = "0 2 * * *"
  turn_off        = false
}
