package resources_test

import (
	"fmt"
	"regexp"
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

const envAddr = "dokploy_environment.test"

func environmentConfig(prefix, owner, name, description string) string {
	return fmt.Sprintf(`
resource "dokploy_project" "a" {
  name = "%[1]s-a"
}

resource "dokploy_project" "b" {
  name = "%[1]s-b"
}

resource "dokploy_environment" "test" {
  project_id  = dokploy_project.%[2]s.id
  name        = %[3]q
  description = %[4]q
  env = {
    TIER = "backend"
  }
}
`, prefix, owner, name, description)
}

func TestAccEnvironment_basic(t *testing.T) {
	prefix := acctest.Name(t, "env")
	c := acctest.Client(t)
	var envID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkEnvironmentDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config:      environmentConfig(prefix, "a", "production", "x"),
				ExpectError: regexp.MustCompile(`production`),
				PlanOnly:    true,
			},
			{
				Config: environmentConfig(prefix, "a", "staging", "first"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(envAddr, tfjsonpath.New("is_default"), knownvalue.Bool(false)),
					statecheck.ExpectKnownValue(envAddr, tfjsonpath.New("env").AtMapKey("TIER"), knownvalue.StringExact("backend")),
				},
				Check: func(s *terraform.State) error {
					envID = s.RootModule().Resources[envAddr].Primary.ID
					return nil
				},
			},
			{
				Config: environmentConfig(prefix, "a", "qa", "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(envAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(envAddr, tfjsonpath.New("name"), knownvalue.StringExact("qa")),
				},
			},
			{
				ResourceName:      envAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    envAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				PreConfig: func() {
					if err := c.Mutate(acctest.Ctx(), "environment.update", map[string]any{"environmentId": envID, "env": "TIER=frontend"}, nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: environmentConfig(prefix, "a", "qa", "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(envAddr, plancheck.ResourceActionUpdate)},
				},
			},
			{
				Config: environmentConfig(prefix, "b", "qa", "second"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(envAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
			},
		},
	})
}

func checkEnvironmentDestroyed(c *client.Client) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			proc, param := "environment.one", "environmentId"
			if rs.Type == "dokploy_project" {
				proc, param = "project.one", "projectId"
			} else if rs.Type != "dokploy_environment" {
				continue
			}
			err := c.Query(acctest.Ctx(), proc, map[string]string{param: rs.Primary.ID}, nil)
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
