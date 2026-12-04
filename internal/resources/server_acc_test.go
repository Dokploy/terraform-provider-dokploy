package resources_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

const serverAddr = "dokploy_server.test"

var serverUpdateKeys = []string{"name", "description", "ipAddress", "port", "username", "sshKeyId", "serverType", "enableDockerCleanup", "command"}

// serverConfig uses a TEST-NET address: the server is never set up, only its
// record is managed.
func serverConfig(name string, kp sshKeyPair, keyRef, extra string) string {
	return fmt.Sprintf(`
resource "dokploy_ssh_key" "a" {
  name        = "%[1]s-a"
  private_key = %[2]q
  public_key  = %[3]q
}

resource "dokploy_ssh_key" "b" {
  name        = "%[1]s-b"
  private_key = %[2]q
  public_key  = %[3]q
}

resource "dokploy_server" "test" {
  name       = %[1]q
  ip_address = "192.0.2.10"
  ssh_key_id = dokploy_ssh_key.%[4]s.id
  %[5]s
}

data "dokploy_server" "by_name" {
  name       = dokploy_server.test.name
  depends_on = [dokploy_server.test]
}

data "dokploy_ssh_key" "by_id" {
  id = dokploy_ssh_key.a.id
}

data "dokploy_ssh_key" "by_name" {
  name       = dokploy_ssh_key.a.name
  depends_on = [dokploy_ssh_key.a]
}
`, name, kp.private, kp.public, keyRef, extra)
}

func TestAccServer_basic(t *testing.T) {
	name := acctest.Name(t, "infra-server")
	c := acctest.Client(t)
	kp := newSSHKeyPair(t)
	var id string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy: checkAllDestroyed(
			checkDestroyed(c, "dokploy_server", "server.one", "serverId"),
			checkDestroyed(c, "dokploy_ssh_key", "sshKey.one", "sshKeyId"),
		),
		Steps: []resource.TestStep{
			{
				Config: serverConfig(name, kp, "a", `command = "echo custom setup"`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("command"), knownvalue.StringExact("echo custom setup")),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("port"), knownvalue.Int64Exact(22)),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("username"), knownvalue.StringExact("root")),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("server_type"), knownvalue.StringExact("deploy")),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("enable_docker_cleanup"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("app_name"), knownvalue.NotNull()),
					statecheck.CompareValuePairs(serverAddr, tfjsonpath.New("id"), "data.dokploy_server.by_name", tfjsonpath.New("id"), compare.ValuesSame()),
					statecheck.CompareValuePairs("dokploy_ssh_key.a", tfjsonpath.New("id"), "data.dokploy_ssh_key.by_name", tfjsonpath.New("id"), compare.ValuesSame()),
					statecheck.ExpectKnownValue("data.dokploy_ssh_key.by_id", tfjsonpath.New("public_key"), knownvalue.StringExact(kp.public)),
				},
				Check: captureID(serverAddr, &id),
			},
			{
				Config: serverConfig(name+"-renamed", kp, "b", `
  description           = "build box"
  port                  = 2222
  username              = "deploy"
  server_type           = "build"
  enable_docker_cleanup = false
  command               = "echo other setup"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(serverAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("port"), knownvalue.Int64Exact(2222)),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("enable_docker_cleanup"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("server_type"), knownvalue.StringExact("build")),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("command"), knownvalue.StringExact("echo other setup")),
					statecheck.CompareValuePairs(serverAddr, tfjsonpath.New("ssh_key_id"), "dokploy_ssh_key.b", tfjsonpath.New("id"), compare.ValuesSame()),
				},
			},
			{
				ResourceName:      serverAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    serverAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    serverAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					updateFull(t, c, "server.one", "serverId", id, "server.update", serverUpdateKeys, map[string]any{"port": 2200, "enableDockerCleanup": true})
				},
				Config: serverConfig(name+"-renamed", kp, "b", `
  description           = "build box"
  port                  = 2222
  username              = "deploy"
  server_type           = "build"
  enable_docker_cleanup = false
  command               = "echo other setup"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(serverAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(serverAddr, tfjsonpath.New("port"), knownvalue.Int64Exact(2222)),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("enable_docker_cleanup"), knownvalue.Bool(false)),
				},
			},
			{
				// Omitting enable_docker_cleanup goes back to the default instead of keeping false.
				Config: serverConfig(name+"-renamed", kp, "b", `port = 2222`),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("enable_docker_cleanup"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(serverAddr, tfjsonpath.New("server_type"), knownvalue.StringExact("deploy")),
				},
			},
		},
	})
}
