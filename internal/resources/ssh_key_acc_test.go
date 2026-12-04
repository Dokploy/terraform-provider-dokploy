package resources_test

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

const sshKeyAddr = "dokploy_ssh_key.test"

func sshKeyConfig(name, description string, kp sshKeyPair) string {
	return fmt.Sprintf(`
resource "dokploy_ssh_key" "test" {
  name        = %q
  description = %q
  private_key = %q
  public_key  = %q
}
`, name, description, kp.private, kp.public)
}

func TestAccSSHKey_basic(t *testing.T) {
	name := acctest.Name(t, "infra-sshkey")
	c := acctest.Client(t)
	first, second := newSSHKeyPair(t), newSSHKeyPair(t)
	var id string

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkDestroyed(c, "dokploy_ssh_key", "sshKey.one", "sshKeyId"),
		Steps: []resource.TestStep{
			{
				Config: sshKeyConfig(name, "first", first),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(sshKeyAddr, tfjsonpath.New("name"), knownvalue.StringExact(name)),
					statecheck.ExpectKnownValue(sshKeyAddr, tfjsonpath.New("public_key"), knownvalue.StringExact(first.public)),
					statecheck.ExpectKnownValue(sshKeyAddr, tfjsonpath.New("organization_id"), knownvalue.NotNull()),
				},
				Check: captureID(sshKeyAddr, &id),
			},
			{
				Config: sshKeyConfig(name+"-renamed", "second", first),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(sshKeyAddr, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(sshKeyAddr, tfjsonpath.New("description"), knownvalue.StringExact("second")),
				},
			},
			{
				ResourceName:      sshKeyAddr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:    sshKeyAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithID,
				ImportPlanChecks: resource.ImportPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				ResourceName:    sshKeyAddr,
				ImportState:     true,
				ImportStateKind: resource.ImportBlockWithResourceIdentity,
			},
			{
				PreConfig: func() {
					if err := c.Mutate(acctest.Ctx(), "sshKey.update", map[string]any{"sshKeyId": id, "description": "changed outside terraform"}, nil); err != nil {
						t.Fatal(err)
					}
				},
				Config: sshKeyConfig(name+"-renamed", "second", first),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(sshKeyAddr, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(sshKeyAddr, tfjsonpath.New("description"), knownvalue.StringExact("second")),
					},
				},
			},
			{
				Config: sshKeyConfig(name+"-renamed", "second", second),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(sshKeyAddr, plancheck.ResourceActionDestroyBeforeCreate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue(sshKeyAddr, tfjsonpath.New("public_key"), knownvalue.StringExact(second.public)),
				},
			},
		},
	})
}
