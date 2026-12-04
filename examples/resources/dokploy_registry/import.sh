# Import by Dokploy registry id. The password is never read back: the first
# apply after an import sends the configured one again.
terraform import dokploy_registry.ghcr <registryId>
