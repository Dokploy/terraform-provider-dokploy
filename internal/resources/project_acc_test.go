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

const projectAddr = "dokploy_project.test"

func projectConfig(name, description, flag string, forceDestroy bool) string {
	return fmt.Sprintf(`
resource "dokploy_project" "test" {
  name          = %q
  description   = %q
  force_destroy = %t
  env = {
    FEATURE_FLAG = %q
    WITH_HASH    = "a # b"
    MULTILINE    = "line1\nline2"
  }
  default_environment_env = {
    REGION = "eu"
    REF    = "$${{project.FEATURE_FLAG}}"
  }
}
`, name, description, forceDestroy, flag)
}

func TestAccProject_basic(t *testing.T) {
	name := acctest.Name(t, "project")
	c := acctest.Client(t)
	var projectID string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config: projectConfig(name, "first", "on", false),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("env").AtMapKey("MULTILINE"), knownvalue.StringExact("line1\nline2")),
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("default_environment_env").AtMapKey("REF"), knownvalue.StringExact("${{project.FEATURE_FLAG}}")),
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("default_environment_id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("organization_id"), knownvalue.NotNull()),
				},
				Check: func(s *terraform.State) error {
					projectID = s.RootModule().Resources[projectAddr].Primary.ID
					return nil
				},
			},
			{
				Config: projectConfig(name+"-renamed", "second", "off", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(projectAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("description"), knownvalue.StringExact("second")),
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("env").AtMapKey("FEATURE_FLAG"), knownvalue.StringExact("off")),
				},
			},
			{
				ResourceName:      projectAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    projectAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    projectAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					err := c.Mutate(acctest.Ctx(), "project.update", map[string]any{"projectId": projectID, "description": "changed outside terraform", "env": "FEATURE_FLAG=drift"}, nil)
					if err != nil {
						t.Fatal(err)
					}
				},
				Config: projectConfig(name+"-renamed", "second", "off", false),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(projectAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(projectAddr, tfjsonpath.New("description"), knownvalue.StringExact("second")),
					},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(projectAddr, tfjsonpath.New("env").AtMapKey("WITH_HASH"), knownvalue.StringExact("a # b")),
				},
			},
		},
	})
}

// TestAccProject_forceDestroy creates services out of band (an application
// with a domain, and a database in an extra environment) and checks the
// destroy guard, then that force_destroy removes all of it.
func TestAccProject_forceDestroy(t *testing.T) {
	name := acctest.Name(t, "project-fd")
	c := acctest.Client(t)
	var envID string
	created := map[string]string{}
	create := func(proc string, body map[string]any, idField string) error {
		var out map[string]any
		if err := c.Mutate(acctest.Ctx(), proc, body, &out); err != nil {
			return err
		}
		if id, _ := out[idField].(string); id != "" {
			created[idField] = id
			return nil
		}
		return fmt.Errorf("%s returned no %s", proc, idField)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed(c),
		Steps: []resource.TestStep{
			{
				Config: projectConfig(name, "guarded", "on", false),
				Check: func(s *terraform.State) error {
					envID = s.RootModule().Resources[projectAddr].Primary.Attributes["default_environment_id"]
					projectID := s.RootModule().Resources[projectAddr].Primary.ID
					if err := create("application.create", map[string]any{"name": acctest.Name(t, "app"), "environmentId": envID}, "applicationId"); err != nil {
						return err
					}
					if err := create("domain.create", map[string]any{"host": name + ".localhost", "applicationId": created["applicationId"], "port": 80, "https": false, "certificateType": "none", "domainType": "application"}, "domainId"); err != nil {
						return err
					}
					if err := create("environment.create", map[string]any{"name": "extra", "projectId": projectID}, "environmentId"); err != nil {
						return err
					}
					return create("redis.create", map[string]any{"name": acctest.Name(t, "cache"), "environmentId": created["environmentId"], "databasePassword": "Pw-123456"}, "redisId")
				},
			},
			{
				Config:      `# project removed`,
				ExpectError: regexp.MustCompile(`still has services`),
			},
			{
				Config: projectConfig(name, "guarded", "on", true),
			},
			{
				Config: `# project removed`,
				Check: func(*terraform.State) error {
					for idField, proc := range map[string]string{"applicationId": "application.one", "domainId": "domain.one", "environmentId": "environment.one", "redisId": "redis.one"} {
						err := c.Query(acctest.Ctx(), proc, map[string]string{idField: created[idField]}, nil)
						if !client.IsNotFound(err) {
							return fmt.Errorf("%s %s survived force_destroy: %v", proc, created[idField], err)
						}
					}
					return nil
				},
			},
		},
	})
}

func checkProjectDestroyed(c *client.Client) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for _, rs := range s.RootModule().Resources {
			if rs.Type != "dokploy_project" {
				continue
			}
			err := c.Query(acctest.Ctx(), "project.one", map[string]string{"projectId": rs.Primary.ID}, nil)
			if err == nil {
				return fmt.Errorf("project %s still exists", rs.Primary.ID)
			}
			if !client.IsNotFound(err) {
				return err
			}
		}
		return nil
	}
}
