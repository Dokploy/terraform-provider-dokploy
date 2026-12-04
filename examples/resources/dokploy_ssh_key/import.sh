# Import by Dokploy SSH key id. The private key is adopted from Dokploy when
# the API key belongs to an owner or admin; otherwise the next apply replaces
# the key.
terraform import dokploy_ssh_key.deploy <sshKeyId>
