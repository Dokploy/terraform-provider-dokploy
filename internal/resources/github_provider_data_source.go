package resources

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

var (
	_ datasource.DataSource                   = (*githubProviderDataSource)(nil)
	_ datasource.DataSourceWithConfigure      = (*githubProviderDataSource)(nil)
	_ datasource.DataSourceWithValidateConfig = (*githubProviderDataSource)(nil)
)

// NewGithubProviderDataSource is hand written: github.one has no typed
// output and returns the App's secrets, so the lookup uses githubProviders.
func NewGithubProviderDataSource() datasource.DataSource { return &githubProviderDataSource{} }

type githubProviderDataSource struct{ data *ProviderData }

type githubProviderModel struct {
	ID                     types.String `tfsdk:"id"`
	Name                   types.String `tfsdk:"name"`
	GithubURL              types.String `tfsdk:"github_url"`
	GitProviderID          types.String `tfsdk:"git_provider_id"`
	SharedWithOrganization types.Bool   `tfsdk:"shared_with_organization"`
}

func (d *githubProviderDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_github_provider"
}

func (d *githubProviderDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a GitHub App connected in Dokploy by `id` or `name`, for the `github` source block of applications and composes. GitHub Apps can only be created from the UI.",
		Attributes: map[string]schema.Attribute{
			"id":                       schema.StringAttribute{MarkdownDescription: "GitHub provider id (`githubId`), used as `github_id`.", Optional: true, Computed: true},
			"name":                     schema.StringAttribute{MarkdownDescription: "Name shown in Dokploy.", Optional: true, Computed: true},
			"github_url":               schema.StringAttribute{MarkdownDescription: "GitHub base URL.", Computed: true},
			"git_provider_id":          schema.StringAttribute{MarkdownDescription: "Underlying git provider id.", Computed: true},
			"shared_with_organization": schema.BoolAttribute{MarkdownDescription: "Whether every member of the organization can use it.", Computed: true},
		},
	}
}

func (d *githubProviderDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	d.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (d *githubProviderDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	var m githubProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !resp.Diagnostics.HasError() && m.ID.IsNull() && m.Name.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("id"), "Missing lookup", "Set id or name.")
	}
}

func (d *githubProviderDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var m githubProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var out client.GithubGithubProvidersOutput
	if err := d.data.Client.Query(ctx, "github.githubProviders", nil, &out); err != nil {
		resp.Diagnostics.AddError("Error listing GitHub providers", err.Error())
		return
	}
	var matches []int
	for i, p := range out {
		if known(m.ID) && p.GithubId != m.ID.ValueString() {
			continue
		}
		if known(m.Name) && p.GitProvider.Name != m.Name.ValueString() {
			continue
		}
		matches = append(matches, i)
	}
	switch len(matches) {
	case 0:
		resp.Diagnostics.AddError("GitHub provider not found", "No GitHub provider visible to the API key matches the given id or name.")
		return
	case 1:
	default:
		resp.Diagnostics.AddError("Several GitHub providers match", fmt.Sprintf("%d GitHub providers are named %q; look it up by id.", len(matches), m.Name.ValueString()))
		return
	}
	p := out[matches[0]]
	m.ID = types.StringValue(p.GithubId)
	m.Name = types.StringValue(p.GitProvider.Name)
	m.GithubURL = types.StringValue(p.GithubUrl)
	m.GitProviderID = types.StringValue(p.GitProvider.GitProviderId)
	m.SharedWithOrganization = types.BoolValue(p.GitProvider.SharedWithOrganization)
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}
