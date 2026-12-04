resource "tls_private_key" "deploy" {
  algorithm = "ED25519"
}

resource "dokploy_ssh_key" "deploy" {
  name        = "deploy"
  description = "Key for the build servers"
  private_key = tls_private_key.deploy.private_key_openssh
  public_key  = trimspace(tls_private_key.deploy.public_key_openssh)
}
