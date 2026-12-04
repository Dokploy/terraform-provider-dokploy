package resources_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

const registryAddr = "dokploy_registry.test"

// TestAccRegistry_basic needs a registry the Dokploy host can `docker login`
// to, since create and update log in: set DOKPLOY_TEST_REGISTRY_URL (for
// example a local registry:2.8.3 published on localhost:5055).
func TestAccRegistry_basic(t *testing.T) {
	registryURL := os.Getenv("DOKPLOY_TEST_REGISTRY_URL")
	if registryURL == "" {
		t.Skip("DOKPLOY_TEST_REGISTRY_URL is not set; start a local registry to run this test")
	}
	name := acctest.Name(t, "infra-registry")
	c := acctest.Client(t)
	var id string
	config := func(name, user, prefix string) string {
		return fmt.Sprintf(`
resource "dokploy_registry" "test" {
  registry_name = %q
  username      = %q
  password      = "iac-e2e-password"
  registry_url  = %q
  image_prefix  = %q
}

data "dokploy_registry" "by_name" {
  registry_name = dokploy_registry.test.registry_name
  depends_on    = [dokploy_registry.test]
}

data "dokploy_registry" "by_id" {
  id = dokploy_registry.test.id
}
`, name, user, registryURL, prefix)
	}

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_registry", "registry.one", "registryId"),
		Steps: []resource.TestStep{
			{
				Config: config(name, "iac", registryURL+"/team"),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(registryAddr, tfjsonpath.New("registry_type"), knownvalue.StringExact("cloud")),
					statecheck.ExpectKnownValue(registryAddr, tfjsonpath.New("image_prefix"), knownvalue.StringExact(registryURL+"/team")),
					statecheck.CompareValuePairs(registryAddr, tfjsonpath.New("id"), "data.dokploy_registry.by_name", tfjsonpath.New("id"), compare.ValuesSame()),
					statecheck.ExpectKnownValue("data.dokploy_registry.by_id", tfjsonpath.New("username"), knownvalue.StringExact("iac")),
				},
				Check: captureID(registryAddr, &id),
			},
			{
				Config: config(name+"-renamed", "iac2", registryURL+"/other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(registryAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(registryAddr, tfjsonpath.New("username"), knownvalue.StringExact("iac2")),
				},
			},
			{
				ResourceName:            registryAddr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"password"},
			},
			{
				ResourceName:    registryAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				// The password is never read back, so the first plan after an
				// import re-sends it in place.
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(registryAddr, plancheck.ResourceActionUpdate)},
				},
				ExpectNonEmptyPlan: true,
			},
			{
				ResourceName:       registryAddr,
				ImportState:        true,
				ImportStateKind:    resource.ImportBlockWithResourceIdentity,
				ExpectNonEmptyPlan: true,
			},
			{
				PreConfig: func() {
					if err := c.Mutate(acctest.Ctx(), "registry.update", map[string]any{"registryId": id, "imagePrefix": "drifted"}, nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: config(name+"-renamed", "iac2", registryURL+"/other"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(registryAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(registryAddr, tfjsonpath.New("image_prefix"), knownvalue.StringExact(registryURL+"/other")),
					},
				},
			},
		},
	})
}
