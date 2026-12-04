package resources_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

func TestAccDataSources(t *testing.T) {
	name := acctest.Name(t, "ds")
	config := fmt.Sprintf(`
data "dokploy_organization" "this" {}

resource "dokploy_project" "p" {
  name = %[1]q
}

resource "dokploy_environment" "staging" {
  project_id = dokploy_project.p.id
  name       = "staging"
}

data "dokploy_project" "by_name" {
  name       = dokploy_project.p.name
  depends_on = [dokploy_project.p]
}

data "dokploy_project" "by_id" {
  id = dokploy_project.p.id
}

data "dokploy_environment" "production" {
  project_id = dokploy_project.p.id
  name       = "production"
}

data "dokploy_environment" "staging" {
  project_id = dokploy_project.p.id
  name       = "staging"
  depends_on = [dokploy_environment.staging]
}
`, name)

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		CheckDestroy:             checkProjectDestroyed(acctest.Client(t)),
		Steps: []resource.TestStep{
			{
				Config: config,
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.dokploy_organization.this", tfjsonpath.New("id"), knownvalue.NotNull()),
					statecheck.ExpectKnownValue("data.dokploy_organization.this", tfjsonpath.New("name"), knownvalue.NotNull()),
					statecheck.CompareValuePairs("data.dokploy_organization.this", tfjsonpath.New("id"), "dokploy_project.p", tfjsonpath.New("organization_id"), compare.ValuesSame()),
					statecheck.CompareValuePairs("data.dokploy_project.by_name", tfjsonpath.New("id"), "dokploy_project.p", tfjsonpath.New("id"), compare.ValuesSame()),
					statecheck.CompareValuePairs("data.dokploy_project.by_id", tfjsonpath.New("default_environment_id"), "dokploy_project.p", tfjsonpath.New("default_environment_id"), compare.ValuesSame()),
					statecheck.CompareValuePairs("data.dokploy_environment.production", tfjsonpath.New("id"), "dokploy_project.p", tfjsonpath.New("default_environment_id"), compare.ValuesSame()),
					statecheck.ExpectKnownValue("data.dokploy_environment.production", tfjsonpath.New("is_default"), knownvalue.Bool(true)),
					statecheck.CompareValuePairs("data.dokploy_environment.staging", tfjsonpath.New("id"), "dokploy_environment.staging", tfjsonpath.New("id"), compare.ValuesSame()),
				},
			},
			{
				Config:      config + "\ndata \"dokploy_project\" \"missing\" {\n  name = \"" + name + "-does-not-exist\"\n}\n",
				ExpectError: regexp.MustCompile(`not found`),
			},
		},
	})
}
