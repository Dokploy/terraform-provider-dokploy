resource "dokploy_schedule" "cleanup" {
  name            = "Prune old images"
  schedule_type   = "server"
  server_id       = dokploy_server.worker.id
  cron_expression = "0 5 * * 0"
  timezone        = "Europe/Madrid"
  script          = "docker image prune -af --filter until=168h"
}

resource "dokploy_schedule" "reindex" {
  name            = "Reindex search"
  schedule_type   = "application"
  application_id  = dokploy_application.web.id
  cron_expression = "30 1 * * *"
  command         = "npm run reindex"
}
