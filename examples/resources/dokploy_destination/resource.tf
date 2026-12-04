resource "dokploy_destination" "s3" {
  name              = "backups"
  s3_provider       = "AWS"
  access_key        = var.backup_access_key
  secret_access_key = var.backup_secret_key
  bucket            = "acme-dokploy-backups"
  region            = "eu-west-1"
  endpoint          = "https://s3.eu-west-1.amazonaws.com"
  verify            = true
}
