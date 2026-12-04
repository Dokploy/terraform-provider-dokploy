# A server bought from Dokploy Cloud, which Terraform should not manage.
data "dokploy_server" "cloud" {
  name = "cloud-server-1"
}
