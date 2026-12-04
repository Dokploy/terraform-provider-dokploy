package resources_test

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/Dokploy/terraform-provider-dokploy/internal/acctest"
)

// GitHub Apps can only be created from the UI, so this uses whichever one the
// instance has and skips without one.
func TestAccGithubProviderDataSource(t *testing.T) {
	c := acctest.Client(t)
	var providers []struct {
		GithubID    string `json:"githubId"`
		GitProvider struct {
			Name string `json:"name"`
		} `json:"gitProvider"`
	}
	if err := c.Query(acctest.Ctx(), "github.githubProviders", nil, &providers); err != nil {
		t.Fatal(err)
	}
	if len(providers) == 0 {
		t.Skip("no GitHub provider configured in this Dokploy")
	}
	p := providers[0]
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { acctest.PreCheck(t) },
		ProtoV6ProviderFactories: acctest.ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: fmt.Sprintf(`
data "dokploy_github_provider" "by_id" {
  id = %q
}

data "dokploy_github_provider" "by_name" {
  name = data.dokploy_github_provider.by_id.name
}
`, p.GithubID),
				ConfigStateChecks: []statecheck.StateCheck{
					statecheck.ExpectKnownValue("data.dokploy_github_provider.by_id", tfjsonpath.New("name"), knownvalue.StringExact(p.GitProvider.Name)),
					statecheck.ExpectKnownValue("data.dokploy_github_provider.by_name", tfjsonpath.New("id"), knownvalue.StringExact(p.GithubID)),
				},
			},
			{
				Config:      `data "dokploy_github_provider" "missing" { name = "iac-e2e-svc-does-not-exist" }`,
				ExpectError: regexp.MustCompile(`GitHub provider not found`),
			},
		},
	})
}
