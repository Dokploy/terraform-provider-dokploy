resource "dokploy_server" "worker" {
  name        = "worker-1"
  description = "Hetzner CX32"
  ip_address  = "203.0.113.10"
  ssh_key_id  = dokploy_ssh_key.deploy.id
}

# Run the server setup from the Dokploy UI (Servers > Setup Server) after
# the first apply.
