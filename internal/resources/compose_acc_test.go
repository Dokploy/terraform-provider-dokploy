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
)

const (
	composeAddr       = "dokploy_compose.test"
	composeDomain     = "dokploy_domain.compose"
	composeDeployment = "dokploy_deployment.compose"
	whoamiCompose     = "services:\n  whoami:\n    image: traefik/whoami:v1.10.3\n"
)

// isolated_deployment keeps the compose off the dokploy-network overlay, which
// the local Docker Desktop swarm cannot attach containers to.
func composeConfig(prefix, appPrefix, env, host string) string {
	return fmt.Sprintf(`
resource "dokploy_project" "test" {
  name = %[1]q
}

resource "dokploy_compose" "test" {
  name                      = %[1]q
  app_name_prefix           = %[2]q
  environment_id            = dokploy_project.test.default_environment_id
  isolated_deployment       = true
  delete_volumes_on_destroy = true
  icon                      = "docker"
  raw {
    compose_file = %[5]q
  }
  env = {
    MODE = %[3]q
  }
}

resource "dokploy_domain" "compose" {
  compose_id   = dokploy_compose.test.id
  service_name = "whoami"
  host         = %[4]q
  port         = 80
}

resource "dokploy_deployment" "compose" {
  compose_id = dokploy_compose.test.id
  triggers = {
    domains = sha1(jsonencode(dokploy_domain.compose))
  }
  timeout = "10m"
}
`, prefix, appPrefix, env, host, whoamiCompose)
}

func TestAccCompose_rawWithDomainAndDeployment(t *testing.T) {
	prefix := acctest.Name(t, "svc-compose")
	c := acctest.Client(t)
	ids := map[string]string{}
	deploys := func(want int) resource.TestCheckFunc {
		return func(*terraform.State) error {
			return expectDeployments(c, "deployment.allByCompose", "composeId", ids[composeAddr], want)
		}
	}
	base := composeConfig(prefix, "iac-e2e-svc-compose", "one", "iac-e2e-svc-c1.localhost")

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkServicesDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config:      strings.Replace(base, `  service_name = "whoami"`, "", 1),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`service_name is required`),
			},
			{
				Config: base,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(composeAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
					statecheck.ExpectKnownValue(composeAddr, tfjsonpath.New("raw").AtMapKey("compose_file"), knownvalue.StringExact(whoamiCompose)),
					statecheck.ExpectKnownValue(composeAddr, tfjsonpath.New("compose_type"), knownvalue.StringExact("docker-compose")),
					statecheck.ExpectKnownValue(composeDeployment, tfjsonpath.New("status"), knownvalue.StringExact("done")),
					statecheck.ExpectKnownValue(composeDomain, tfjsonpath.New("service_name"), knownvalue.StringExact("whoami")),
				},
				Check: resource.ComposeTestCheckFunc(saveIDs(ids, composeAddr, composeDomain), deploys(2),
					expectLatestDeployment(c, "deployment.allByCompose", "composeId", ids, composeAddr, "done")),
			},
			importSteps(composeAddr, "deploy_timeout", "deploy_trigger", "delete_volumes_on_destroy"),
			importSteps(composeDomain),
			importBlockStep(composeDomain),
			// delete_volumes_on_destroy is provider-only, so the import config
			// leaves it at its default.
			func() resource.TestStep {
				s := importBlockStep(composeAddr)
				s.Config = strings.Replace(base, "  delete_volumes_on_destroy = true\n", "", 1)
				return s
			}(),
			{
				Config: composeConfig(prefix, "iac-e2e-svc-compose", "one", "iac-e2e-svc-c2.localhost"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(composeDomain, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(composeDeployment, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(composeAddr, plancheck.ResourceActionNoop),
				}},
				Check: deploys(3),
			},
			{
				Config: composeConfig(prefix, "iac-e2e-svc-compose", "two", "iac-e2e-svc-c2.localhost"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(composeAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectUnknownValue(composeAddr, tfjsonpath.New("last_deployment_status")),
					plancheck.ExpectResourceAction(composeDeployment, plancheck.ResourceActionNoop),
				}},
				Check: deploys(4),
			},
			{
				PreConfig: func() {
					mutate(t, c, "compose.update", map[string]any{"composeId": ids[composeAddr], "composeFile": whoamiCompose + "    environment:\n      - DRIFT=1\n"})
					mutate(t, c, "domain.update", map[string]any{"domainId": ids[composeDomain], "host": "iac-e2e-svc-c2.localhost", "port": 8080})
				},
				Config: composeConfig(prefix, "iac-e2e-svc-compose", "two", "iac-e2e-svc-c2.localhost"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(composeAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(composeDomain, plancheck.ResourceActionUpdate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(composeAddr, tfjsonpath.New("raw").AtMapKey("compose_file"), knownvalue.StringExact(whoamiCompose)),
				},
			},
			{
				Config: strings.Replace(composeConfig(prefix, "iac-e2e-svc-compose", "two", "iac-e2e-svc-c2.localhost"), "  icon                      = \"docker\"\n", "", 1),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(composeAddr, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(composeAddr, tfjsonpath.New("last_deployment_status"), knownvalue.StringExact("done")),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(composeAddr, tfjsonpath.New("icon"), knownvalue.Null()),
				},
				Check: func(*terraform.State) error {
					var compose map[string]any
					if err := c.Query(acctest.Ctx(), "compose.one", map[string]string{"composeId": ids[composeAddr]}, &compose); err != nil {
						return err
					}
					if v, _ := compose["icon"].(string); v != "" {
						return fmt.Errorf("Dokploy kept icon = %q", v)
					}
					return nil
				},
			},
			{
				Config: composeConfig(prefix, "iac-e2e-svc-compose-b", "two", "iac-e2e-svc-c2.localhost"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(composeAddr, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(composeDomain, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(composeDeployment, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(composeDeployment, tfjsonpath.New("status"), knownvalue.StringExact("done")),
				},
			},
		},
	})
}
