<div align="center">
  <a href="https://dokploy.com">
    <img src=".github/assets/logo.png" alt="Dokploy - Open Source Alternative to Vercel, Heroku and Netlify." width="100%"  />
  </a>
  </br>
  </br>
  <p>Join us on Discord for help, feedback, and discussions!</p>
  <a href="https://discord.gg/2tBnJ3jDJc">
    <img src="https://discordapp.com/api/guilds/1234073262418563112/widget.png?style=banner2" alt="Discord Shield"/>
  </a>
</div>
<br />


The official Terraform and OpenTofu provider for [Dokploy](https://dokploy.com). Manage your projects, applications, databases, domains and backups as code, on a self-hosted Dokploy or on Dokploy Cloud.

## ✨ Features

- **Projects and Environments**: Projects, environments and their shared variables (`${{project.X}}` references included).
- **Applications**: Deploy from a Docker image, Git, GitHub, GitLab, Bitbucket or Gitea, with env, build args, build secrets, ports and mounts.
- **Docker Compose**: Raw compose files or from Git, GitHub, GitLab, Bitbucket or Gitea, with isolated deployments and per-service domains.
- **Databases**: PostgreSQL, MySQL, MariaDB, MongoDB and Redis, with write-only passwords and password rotation.
- **Domains**: Routing through Traefik for applications and compose services, with HTTPS and certificates.
- **Backups**: Database and volume backups to any S3-compatible destination.
- **Schedules**: Cron jobs on applications, compose services, servers or Dokploy itself.
- **Infrastructure**: Remote servers, SSH keys and Docker registries.
- **Deployments**: Deploy on change, wait for the result, and redeploy on demand with `dokploy_deployment` triggers.
- **Import**: Every resource except `dokploy_deployment` can be imported from an existing Dokploy instance.

## 🚀 Getting Started

Create an API key in Dokploy (**Settings > Profile > API/CLI Keys**) and export it with the URL of your instance:

```bash
export DOKPLOY_URL=https://dokploy.example.com
export DOKPLOY_API_KEY=...
```

```hcl
terraform {
  required_providers {
    dokploy = { source = "dokploy/dokploy" }
  }
}

provider "dokploy" {}

resource "dokploy_project" "shop" {
  name = "shop"
}

resource "dokploy_postgres" "db" {
  name              = "shop-db"
  environment_id    = dokploy_project.shop.default_environment_id
  database_name     = "shop"
  database_user     = "shop"
  database_password = var.db_password
  docker_image      = "postgres:18.1"
}

resource "dokploy_application" "web" {
  name           = "shop-web"
  environment_id = dokploy_project.shop.default_environment_id

  docker {
    image = "traefik/whoami:v1.10.3"
  }

  env = {
    DATABASE_URL = dokploy_postgres.db.internal_connection_url
  }
}

resource "dokploy_domain" "web" {
  application_id = dokploy_application.web.id
  host           = "shop.example.com"
  port           = 80
  https          = true
}
```

Dokploy references such as `${{project.X}}` must be escaped in HCL: `"$${{project.X}}"`.

The state contains secrets (env variables, passwords, keys): use an encrypted remote backend.

For the full documentation of every resource and data source, see [docs/](docs/) or the Terraform Registry. Using Pulumi? See [pulumi-dokploy](https://github.com/Dokploy/pulumi-dokploy).

### Compatibility

| Provider | Dokploy |
|---|---|
| 0.x (development) | The first Dokploy release with the provider API changes (not released yet) |

[Github Sponsors](https://github.com/sponsors/Siumauricio)

### Contributors 🤝

<a href="https://github.com/dokploy/terraform-provider-dokploy/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=dokploy/terraform-provider-dokploy" alt="Contributors" />
</a>

## 🤝 Contributing

Most of the provider is generated from Dokploy's `openapi/openapi.json` and the manifests in `generator/resources/`. Check out the [Contributing Guide](CONTRIBUTING.md) for more information.

## 📄 License

[Apache-2.0](LICENSE)
