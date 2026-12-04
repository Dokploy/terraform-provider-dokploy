// Package provider is the public entry point of the Dokploy Terraform
// provider. It lives outside internal/ so the Pulumi bridge can import it.
package provider

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/resources"
)

// MinimumDokployVersion is the oldest Dokploy release the provider supports.
const MinimumDokployVersion = "0.31.8"

// DefaultCloudRequestsPerMinute stays under Dokploy Cloud's forced 300/min
// API key limit.
const DefaultCloudRequestsPerMinute = 240

var _ provider.Provider = (*dokployProvider)(nil)

// New returns the provider factory. version is the release version, "dev"
// for local builds and "test" in acceptance tests.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &dokployProvider{version: version}
	}
}

type dokployProvider struct {
	version string
}

type providerModel struct {
	URL                  types.String `tfsdk:"url"`
	APIKey               types.String `tfsdk:"api_key"`
	MaxRequestsPerMinute types.Int64  `tfsdk:"max_requests_per_minute"`
}

func (p *dokployProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "dokploy"
	resp.Version = p.version
}

func (p *dokployProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [Dokploy](https://dokploy.com) projects, services and infrastructure as code. One provider configuration manages one organization: the one the API key belongs to.\n\nVariable maps (`env`, `default_environment_env`, `build_args`, `build_secrets`) are authoritative: omitting one clears the variables set in the Dokploy UI, so import existing values into the configuration before the first apply.",
		Attributes: map[string]schema.Attribute{
			"url": schema.StringAttribute{
				MarkdownDescription: "Dokploy URL, for example `https://dokploy.example.com`. Defaults to the `DOKPLOY_URL` environment variable.",
				Optional:            true,
			},
			"api_key": schema.StringAttribute{
				MarkdownDescription: "Dokploy API key. Defaults to the `DOKPLOY_API_KEY` environment variable. An owner or admin key is recommended.",
				Optional:            true,
				Sensitive:           true,
			},
			"max_requests_per_minute": schema.Int64Attribute{
				MarkdownDescription: fmt.Sprintf("Client-side rate limit. Unlimited by default on self-hosted Dokploy and %d on Dokploy Cloud. Set 0 to disable.", DefaultCloudRequestsPerMinute),
				Optional:            true,
			},
		},
	}
}

func (p *dokployProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if cfg.URL.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Unknown Dokploy URL", "The provider cannot be configured with a value known only after apply.")
	}
	if cfg.APIKey.IsUnknown() {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Unknown Dokploy API key", "The provider cannot be configured with a value known only after apply.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	url := firstNonEmpty(cfg.URL.ValueString(), os.Getenv("DOKPLOY_URL"))
	apiKey := firstNonEmpty(cfg.APIKey.ValueString(), os.Getenv("DOKPLOY_API_KEY"))
	if url == "" {
		resp.Diagnostics.AddAttributeError(path.Root("url"), "Missing Dokploy URL", "Set url in the provider block or the DOKPLOY_URL environment variable.")
	}
	if apiKey == "" {
		resp.Diagnostics.AddAttributeError(path.Root("api_key"), "Missing Dokploy API key", "Set api_key in the provider block or the DOKPLOY_API_KEY environment variable.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	ctx = tflog.MaskMessageStrings(ctx, apiKey)

	tfVersion := req.TerraformVersion
	if tfVersion == "" {
		tfVersion = "unknown"
	}
	clientCfg := client.Config{
		URL:       url,
		APIKey:    apiKey,
		UserAgent: userAgent(p.version, tfVersion),
	}
	if !cfg.MaxRequestsPerMinute.IsNull() {
		clientCfg.MaxRequestsPerMinute = cfg.MaxRequestsPerMinute.ValueInt64()
	}
	c, err := client.New(clientCfg)
	if err != nil {
		resp.Diagnostics.AddError("Invalid Dokploy provider configuration", err.Error())
		return
	}

	var version client.SettingsGetDokployVersionOutput
	if err := c.Query(ctx, "settings.getDokployVersion", nil, &version); err != nil {
		resp.Diagnostics.AddError("Cannot reach Dokploy", fmt.Sprintf("Checking the Dokploy version at %s failed: %s", url, err))
		return
	}
	switch cmp, ok := compareVersions(version, MinimumDokployVersion); {
	case !ok:
		resp.Diagnostics.AddWarning("Unrecognized Dokploy version", fmt.Sprintf("Dokploy reported version %q; the provider needs %s or newer and cannot verify it.", version, MinimumDokployVersion))
	case cmp < 0:
		resp.Diagnostics.AddError("Dokploy is too old", fmt.Sprintf("Dokploy %s is older than %s, the oldest version this provider supports. Upgrade Dokploy or use an older provider release.", version, MinimumDokployVersion))
		return
	}

	var isCloud client.SettingsIsCloudOutput
	if err := c.Query(ctx, "settings.isCloud", nil, &isCloud); err != nil {
		resp.Diagnostics.AddError("Error reading Dokploy settings", err.Error())
		return
	}
	if isCloud && cfg.MaxRequestsPerMinute.IsNull() {
		clientCfg.MaxRequestsPerMinute = DefaultCloudRequestsPerMinute
		if c, err = client.New(clientCfg); err != nil {
			resp.Diagnostics.AddError("Invalid Dokploy provider configuration", err.Error())
			return
		}
	}

	var org client.OrganizationActiveOutput
	if err := c.Query(ctx, "organization.active", nil, &org); err != nil {
		resp.Diagnostics.AddError("Error reading the API key's organization", err.Error())
		return
	}
	if org.Id == "" {
		resp.Diagnostics.AddError("API key has no organization", "organization.active returned nothing; create the API key from inside an organization.")
		return
	}

	tflog.Info(ctx, "Configured Dokploy provider", map[string]any{"dokploy_version": version, "cloud": isCloud, "organization_id": org.Id})
	data := &resources.ProviderData{
		Client:           c,
		ProviderVersion:  p.version,
		DokployVersion:   version,
		IsCloud:          isCloud,
		OrganizationID:   org.Id,
		OrganizationName: org.Name,
	}
	resp.ResourceData = data
	resp.DataSourceData = data
}

func (p *dokployProvider) Resources(context.Context) []func() resource.Resource {
	return append(resources.GeneratedResources(), resources.ManualResources()...)
}

func (p *dokployProvider) DataSources(context.Context) []func() datasource.DataSource {
	return append(resources.GeneratedDataSources(), resources.ManualDataSources()...)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// compareVersions compares dotted numeric versions, ignoring a leading "v"
// and any pre-release suffix. ok is false when either side is not numeric.
func compareVersions(a, b string) (int, bool) {
	pa, okA := parseVersion(a)
	pb, okB := parseVersion(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			if pa[i] < pb[i] {
				return -1, true
			}
			return 1, true
		}
	}
	return 0, true
}

func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// userAgent identifies Pulumi runs as such: the bridge reports a Terraform
// version like "1.0.0+pulumi-terraform-bridge".
func userAgent(version, tfVersion string) string {
	if strings.Contains(tfVersion, "pulumi-terraform-bridge") {
		return "pulumi-dokploy/" + version
	}
	return fmt.Sprintf("terraform-provider-dokploy/%s (Terraform/%s)", version, tfVersion)
}
