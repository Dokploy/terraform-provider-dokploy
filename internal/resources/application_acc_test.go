package resources_test

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

const (
	appAddr      = "dokploy_application.test"
	appDomain    = "dokploy_domain.app"
	appVolume    = "dokploy_mount.volume"
	appFile      = "dokploy_mount.file"
	appPort      = "dokploy_port.test"
	nginxImage   = "nginx:1.27-alpine"
	nginxImageV2 = "nginx:1.26-alpine"
)

type appCfg struct {
	prefix, name, appPrefix, image, env, trigger string
	host, fileContent                            string
}

func (c appCfg) String() string {
	trigger := ""
	if c.trigger != "" {
		trigger = fmt.Sprintf("deploy_trigger = { sha = %q }", c.trigger)
	}
	return fmt.Sprintf(`
resource "dokploy_project" "test" {
  name = "%[1]s"
}

resource "dokploy_application" "test" {
  name            = %[2]q
  app_name_prefix = %[3]q
  environment_id  = dokploy_project.test.default_environment_id
  docker {
    image = %[4]q
  }
  env = {
    GREETING = %[5]q
  }
  # Updating services on the dokploy-network overlay stalls the Docker
  # Desktop swarm used locally, and this test redeploys several times.
  detach_dokploy_network = true
  %[6]s
}

resource "dokploy_domain" "app" {
  application_id = dokploy_application.test.id
  host           = %[7]q
  port           = 80
}

resource "dokploy_mount" "volume" {
  application_id = dokploy_application.test.id
  type           = "volume"
  volume_name    = "%[1]s-data"
  mount_path     = "/data"
}

resource "dokploy_mount" "file" {
  application_id = dokploy_application.test.id
  type           = "file"
  file_path      = "hello.txt"
  content        = %[8]q
  mount_path     = "/usr/share/nginx/html/hello.txt"
}
`, c.prefix, c.name, c.appPrefix, c.image, c.env, trigger, c.host, c.fileContent)
}

func TestAccApplication_docker(t *testing.T) {
	prefix := acctest.Name(t, "svc-app")
	c := acctest.Client(t)
	ids := map[string]string{}
	base := appCfg{prefix: prefix, name: prefix, appPrefix: "iac-e2e-svc-app", image: nginxImage, env: "hello",
		host: "iac-e2e-svc-app.localhost", fileContent: "v1"}
	deploys := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			return expectDeployments(c, "deployment.all", "applicationId", ids[appAddr], want)
		}
	}

	step := func(cfg appCfg) string { return cfg.String() }
	renamed := base
	renamed.name = prefix + "-renamed"
	newEnv := renamed
	newEnv.env = "bonjour"
	newEnv.host = "iac-e2e-svc-app2.localhost"
	newEnv.fileContent = "v2"
	triggered := newEnv
	triggered.trigger = "abc123"
	replaced := triggered
	replaced.appPrefix = "iac-e2e-svc-app-b"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkServicesDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config:      strings.Replace(step(base), "docker {", "git {\n    url = \"https://example.com/x.git\"\n    branch = \"main\"\n  }\n  docker {", 1),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Exactly one source block`),
			},
			{
				Config: step(base),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("docker").AtMapKey("image"), knownvalue.StringExact(nginxImage)),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("env").AtMapKey("GREETING"), knownvalue.StringExact("hello")),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("git"), knownvalue.Null()),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("app_name_prefix"), knownvalue.StringExact("iac-e2e-svc-app")),
					statecheck.ExpectKnownValue(appDomain, tfjsonpath.New("enabled"), knownvalue.Bool(true)),
					statecheck.ExpectKnownValue(appVolume, tfjsonpath.New("type"), knownvalue.StringExact("volume")),
				},
				Check: resource.ComposeTestCheckFunc(saveIDs(ids, appAddr, appDomain, appVolume, appFile), deploys(1),
					expectLatestDeployment(c, "deployment.all", "applicationId", ids, appAddr, "done")),
			},
			importSteps(appAddr, "deploy_timeout", "deploy_trigger", "docker.password"),
			importSteps(appDomain),
			importSteps(appVolume),
			importSteps(appFile),
			importBlockStep(appAddr),
			importBlockStep(appDomain),
			importBlockStep(appVolume),
			importBlockStep(appFile),
			{
				Config: step(renamed),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				}},
				Check: deploys(1),
			},
			{
				Config: step(newEnv),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue(appAddr, tfjsonpath.New("last_deployment_status")),
					plancheck.ExpectResourceAction(appDomain, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(appFile, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("env").AtMapKey("GREETING"), knownvalue.StringExact("bonjour")),
					statecheck.ExpectKnownValue(appDomain, tfjsonpath.New("host"), knownvalue.StringExact("iac-e2e-svc-app2.localhost")),
					statecheck.ExpectKnownValue(appFile, tfjsonpath.New("content"), knownvalue.StringExact("v2")),
				},
				Check: deploys(2),
			},
			{
				Config: step(triggered),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue(appAddr, tfjsonpath.New("last_deployment_status")),
				}},
				Check: deploys(3),
			},
			{
				PreConfig: func() {
					mutate(t, c, "application.saveEnvironment", map[string]any{"applicationId": ids[appAddr], "env": "GREETING=drifted", "buildArgs": nil, "buildSecrets": nil, "createEnvFile": true})
					mutate(t, c, "application.update", map[string]any{"applicationId": ids[appAddr], "dockerImage": nginxImageV2})
					mutate(t, c, "domain.update", map[string]any{"domainId": ids[appDomain], "host": "iac-e2e-svc-app2.localhost", "port": 8080})
					mutate(t, c, "mounts.update", map[string]any{"mountId": ids[appFile], "content": "drifted"})
					mutate(t, c, "mounts.update", map[string]any{"mountId": ids[appVolume], "mountPath": "/drift"})
				},
				Config: step(triggered),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue(appAddr, tfjsonpath.New("last_deployment_status")),
					plancheck.ExpectResourceAction(appDomain, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(appFile, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(appVolume, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("docker").AtMapKey("image"), knownvalue.StringExact(nginxImage)),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("env").AtMapKey("GREETING"), knownvalue.StringExact("bonjour")),
				},
				Check: deploys(4),
			},
			{
				PreConfig: func() {
					mutate(t, c, "application.update", map[string]any{"applicationId": ids[appAddr], "sourceType": "git", "customGitUrl": "https://example.com/drift.git", "customGitBranch": "main"})
				},
				Config: step(triggered),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(appAddr, tfjsonpath.New("git"), knownvalue.Null()),
				}},
				Check: func(*terraform.State) error {
					var app map[string]any
					if err := c.Query(acctest.Ctx(), "application.one", map[string]string{"applicationId": ids[appAddr]}, &app); err != nil {
						return err
					}
					if app["sourceType"] != "docker" || app["customGitUrl"] != nil || app["dockerImage"] != nginxImage {
						return fmt.Errorf("source not restored: sourceType=%v customGitUrl=%v dockerImage=%v", app["sourceType"], app["customGitUrl"], app["dockerImage"])
					}
					return nil
				},
			},
			{
				Config: step(replaced),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(appDomain, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(appVolume, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(appFile, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
			},
		},
	})
}

// The application is never deployed: on Docker Desktop, changing the ports of
// a service on the dokploy-network overlay stalls the swarm allocator.
func portConfig(prefix, appPrefix string, published int, protocol string) string {
	return fmt.Sprintf(`
resource "dokploy_project" "test" {
  name = %[1]q
}

resource "dokploy_application" "test" {
  name             = %[1]q
  app_name_prefix  = %[2]q
  environment_id   = dokploy_project.test.default_environment_id
  deploy_on_change = false
  docker {
    image = "nginx:1.27-alpine"
  }
}

resource "dokploy_port" "test" {
  application_id = dokploy_application.test.id
  published_port = %[3]d
  target_port    = 80
  protocol       = %[4]q
}
`, prefix, appPrefix, published, protocol)
}

func TestAccPort_basic(t *testing.T) {
	prefix := acctest.Name(t, "svc-port")
	c := acctest.Client(t)
	ids := map[string]string{}
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkServicesDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config: portConfig(prefix, "iac-e2e-svc-port", 18181, "tcp"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appPort, tfjsonpath.New("publish_mode"), knownvalue.StringExact("ingress")),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
				Check: resource.ComposeTestCheckFunc(saveIDs(ids, appAddr, appPort), func(*terraform.State) error {
					return expectDeployments(c, "deployment.all", "applicationId", ids[appAddr], 0)
				}),
			},
			importSteps(appPort),
			importBlockStep(appPort),
			{
				Config: portConfig(prefix, "iac-e2e-svc-port", 18182, "udp"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appPort, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionNoop),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appPort, tfjsonpath.New("published_port"), knownvalue.Int64Exact(18182)),
					statecheck.ExpectKnownValue(appPort, tfjsonpath.New("protocol"), knownvalue.StringExact("udp")),
				},
			},
			{
				PreConfig: func() {
					mutate(t, c, "port.update", map[string]any{"portId": ids[appPort], "publishedPort": 18183, "targetPort": 81, "protocol": "tcp", "publishMode": "host"})
				},
				Config: portConfig(prefix, "iac-e2e-svc-port", 18182, "udp"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appPort, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appPort, tfjsonpath.New("target_port"), knownvalue.Int64Exact(80)),
					statecheck.ExpectKnownValue(appPort, tfjsonpath.New("publish_mode"), knownvalue.StringExact("ingress")),
				},
			},
			{
				Config: portConfig(prefix, "iac-e2e-svc-port-b", 18182, "udp"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(appPort, plancheck.ResourceActionDestroyBeforeCreate),
				}},
			},
		},
	})
}

func TestAccApplication_gitDockerfile(t *testing.T) {
	prefix := acctest.Name(t, "svc-git")
	c := acctest.Client(t)
	ids := map[string]string{}
	config := fmt.Sprintf(`
resource "dokploy_project" "test" {
  name = %[1]q
}

resource "dokploy_application" "test" {
  name           = %[1]q
  environment_id = dokploy_project.test.default_environment_id
  build_type     = "dockerfile"
  dockerfile     = "Dockerfile"
  git {
    url        = "https://github.com/Dokploy/examples.git"
    branch     = "main"
    build_path = "/deno"
  }
}
`, prefix)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkServicesDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("git").AtMapKey("build_path"), knownvalue.StringExact("/deno")),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("docker"), knownvalue.Null()),
				},
				Check: resource.ComposeTestCheckFunc(saveIDs(ids, appAddr),
					expectLatestDeployment(c, "deployment.all", "applicationId", ids, appAddr, "done")),
			},
			importBlockStep(appAddr),
		},
	})
}

func saveIDs(ids map[string]string, addrs ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, a := range addrs {
			rs, ok := s.RootModule().Resources[a]
			if !ok {
				return fmt.Errorf("%s not in state", a)
			}
			ids[a] = rs.Primary.ID
		}
		return nil
	}
}

func importSteps(addr string, ignore ...string) resource.TestStep {
	return resource.TestStep{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: ignore}
}

func importBlockStep(addr string) resource.TestStep {
	return resource.TestStep{
		ResourceName:    addr,
		ImportState:     true,
		ImportStateKind: resource.ImportBlockWithID,
		ImportPlanChecks: resource.ImportPlanChecks{
			PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
		},
	}
}

func mutate(t *testing.T, c *client.Client, proc string, body map[string]any) {
	t.Helper()
	if err := c.Mutate(acctest.Ctx(), proc, body, nil); err != nil {
		t.Fatalf("%s: %v", proc, err)
	}
}

func listDeployments(c *client.Client, proc, param, id string) ([]map[string]any, error) {
	var items []map[string]any
	err := c.Query(acctest.Ctx(), proc, map[string]string{param: id}, &items)
	return items, err
}

func expectDeployments(c *client.Client, proc, param, id string, want int) error {
	items, err := listDeployments(c, proc, param, id)
	if err != nil {
		return err
	}
	if len(items) != want {
		return fmt.Errorf("%s has %d deployments, want %d", id, len(items), want)
	}
	return nil
}

func expectLatestDeployment(c *client.Client, proc, param string, ids map[string]string, addr, status string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		items, err := listDeployments(c, proc, param, ids[addr])
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return fmt.Errorf("%s has no deployments", addr)
		}
		latest := items[0]
		for _, it := range items {
			if fmt.Sprint(it["createdAt"]) > fmt.Sprint(latest["createdAt"]) {
				latest = it
			}
		}
		if latest["status"] != status {
			return fmt.Errorf("latest deployment of %s is %v, want %s", addr, latest["status"], status)
		}
		return nil
	}
}

func checkServicesDestroyed(c *client.Client) resource.TestCheckFunc {
	procs := map[string][2]string{
		"dokploy_project":     {"project.one", "projectId"},
		"dokploy_application": {"application.one", "applicationId"},
		"dokploy_compose":     {"compose.one", "composeId"},
		"dokploy_domain":      {"domain.one", "domainId"},
		"dokploy_mount":       {"mounts.one", "mountId"},
		"dokploy_port":        {"port.one", "portId"},
	}
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			p, ok := procs[rs.Type]
			if !ok {
				continue
			}
			err := c.Query(acctest.Ctx(), p[0], map[string]string{p[1]: rs.Primary.ID}, nil)
			if err == nil {
				return fmt.Errorf("%s %s still exists", rs.Type, rs.Primary.ID)
			}
			if !client.IsNotFound(err) {
				return err
			}
		}
		return nil
	}
}

func clearConfig(prefix string, deploy bool, extra string) string {
	return fmt.Sprintf(`
resource "dokploy_project" "test" {
  name = %[1]q
}

resource "dokploy_application" "test" {
  name                   = %[1]q
  app_name_prefix        = %[1]q
  environment_id         = dokploy_project.test.default_environment_id
  deploy_on_change       = %[2]t
  detach_dokploy_network = true
  docker {
    image = %[3]q
  }
%[4]s}
`, prefix, deploy, nginxImage, extra)
}

// TestAccApplication_importAndClear checks that an import plans nothing (no
// redeploy from a seeded status) and that removing env, command, description
// and subtitle from the config clears them in Dokploy.
func TestAccApplication_importAndClear(t *testing.T) {
	prefix := acctest.Name(t, "svc-clear")
	c := acctest.Client(t)
	set := clearConfig(prefix, true, `  description = "managed"
  command     = "nginx"
  args        = ["-g", "daemon off;"]
  subtitle    = "Managed"
  env = {
    GREETING = "hello"
  }
`)
	var id string
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: set,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				},
				Check: func(s *terraform.State) error {
					id = s.RootModule().Resources[appAddr].Primary.ID
					return nil
				},
			},
			{
				ResourceName:    appAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				Config: strings.Replace(set, `subtitle    = "Managed"`, `subtitle    = "Renamed"`, 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(appAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				}},
			},
			{
				Config: clearConfig(prefix, false, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(appAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(appAddr, tfjsonpath.New("env"), knownvalue.Null()),
					plancheck.ExpectKnownValue(appAddr, tfjsonpath.New("command"), knownvalue.Null()),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("env"), knownvalue.Null()),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("command"), knownvalue.Null()),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("args"), knownvalue.Null()),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("description"), knownvalue.Null()),
					statecheck.ExpectKnownValue(appAddr, tfjsonpath.New("subtitle"), knownvalue.Null()),
				},
				Check: func(*terraform.State) error {
					var app map[string]any
					if err := c.Query(acctest.Ctx(), "application.one", map[string]string{"applicationId": id}, &app); err != nil {
						return err
					}
					for _, k := range []string{"env", "command", "description", "subtitle"} {
						if v, _ := app[k].(string); v != "" {
							return fmt.Errorf("Dokploy kept %s = %q", k, v)
						}
					}
					if args, _ := app["args"].([]any); len(args) > 0 {
						return fmt.Errorf("Dokploy kept args = %v", args)
					}
					return nil
				},
			},
			{
				Config:   clearConfig(prefix, false, ""),
				PlanOnly: true,
			},
		},
	})
}
