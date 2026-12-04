package resources

import (
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// ManualResources lists the hand-written resources (no manifest).
func ManualResources() []func() resource.Resource {
	return []func() resource.Resource{NewDeploymentResource}
}

// ManualDataSources lists the hand-written data sources (no manifest).
func ManualDataSources() []func() datasource.DataSource {
	return []func() datasource.DataSource{NewGithubProviderDataSource}
}
