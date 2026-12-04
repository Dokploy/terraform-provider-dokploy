data "dokploy_github_provider" "acme" {
  name = "acme"
}

output "acme_github_id" {
  value = data.dokploy_github_provider.acme.id
}
