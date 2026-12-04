package resources

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

var (
	_ resource.Resource                   = (*deploymentResource)(nil)
	_ resource.ResourceWithConfigure      = (*deploymentResource)(nil)
	_ resource.ResourceWithValidateConfig = (*deploymentResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*deploymentResource)(nil)
)

// NewDeploymentResource is dokploy_deployment, a null_resource-like trigger
// that deploys a service when its triggers change. It is hand written
// because it has no CRUD procedures of its own.
func NewDeploymentResource() resource.Resource { return &deploymentResource{} }

type deploymentResource struct{ data *ProviderData }

type DeploymentModel struct {
	ID            types.String `tfsdk:"id"`
	ApplicationID types.String `tfsdk:"application_id"`
	ComposeID     types.String `tfsdk:"compose_id"`
	PostgresID    types.String `tfsdk:"postgres_id"`
	MysqlID       types.String `tfsdk:"mysql_id"`
	MariadbID     types.String `tfsdk:"mariadb_id"`
	MongoID       types.String `tfsdk:"mongo_id"`
	RedisID       types.String `tfsdk:"redis_id"`
	Triggers      types.Map    `tfsdk:"triggers"`
	Timeout       types.String `tfsdk:"timeout"`
	Status        types.String `tfsdk:"status"`
}

// deployTarget is one kind of service dokploy_deployment can deploy.
type deployTarget struct {
	attr, router, idField, listProcedure string
	database                             bool
}

var deployTargets = []deployTarget{
	{"application_id", "application", "applicationId", "deployment.all", false},
	{"compose_id", "compose", "composeId", "deployment.allByCompose", false},
	{"postgres_id", "postgres", "postgresId", "", true},
	{"mysql_id", "mysql", "mysqlId", "", true},
	{"mariadb_id", "mariadb", "mariadbId", "", true},
	{"mongo_id", "mongo", "mongoId", "", true},
	{"redis_id", "redis", "redisId", "", true},
}

func (m *DeploymentModel) ids() map[string]types.String {
	return map[string]types.String{
		"application_id": m.ApplicationID, "compose_id": m.ComposeID, "postgres_id": m.PostgresID,
		"mysql_id": m.MysqlID, "mariadb_id": m.MariadbID, "mongo_id": m.MongoID, "redis_id": m.RedisID,
	}
}

// target returns the configured service; validation guarantees exactly one.
func (m *DeploymentModel) target() (deployTarget, string) {
	ids := m.ids()
	for _, t := range deployTargets {
		if v := ids[t.attr]; !v.IsNull() {
			return t, v.ValueString()
		}
	}
	return deployTargets[0], ""
}

func (t deployTarget) request(id string) hooks.DeployRequest {
	if t.database {
		return hooks.DeployRequest{Procedure: t.router + ".deploy", IDField: t.idField, ID: id, Synchronous: true,
			WaitForContainer: true, ReadProcedure: t.router + ".one"}
	}
	return hooks.DeployRequest{Procedure: t.router + ".deploy", IDField: t.idField, ID: id, ListProcedure: t.listProcedure}
}

func (r *deploymentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_deployment"
}

func (r *deploymentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Deploys an application, compose or database on create and whenever `triggers` change, and waits for the result. " +
			"Use it to redeploy a service when its children change (compose domains, mounts, ports) without a dependency cycle: " +
			"it depends on the service and the children, and nothing depends on it. Destroying it does nothing. " +
			"A failed deploy fails the apply; the next apply retries it.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Id of the last deployment started by this resource.",
				Computed:            true,
			},
			"application_id": serviceIDAttribute("Application to deploy. Exactly one of the `*_id` attributes."),
			"compose_id":     serviceIDAttribute("Compose to deploy."),
			"postgres_id":    serviceIDAttribute("Postgres database to deploy (for example after its mounts change)."),
			"mysql_id":       serviceIDAttribute("MySQL database to deploy."),
			"mariadb_id":     serviceIDAttribute("MariaDB database to deploy."),
			"mongo_id":       serviceIDAttribute("MongoDB database to deploy."),
			"redis_id":       serviceIDAttribute("Redis database to deploy."),
			"triggers": schema.MapAttribute{
				MarkdownDescription: "Arbitrary values; changing any of them deploys again. Typically `sha1(jsonencode(...))` of the children resources.",
				ElementType:         types.StringType,
				Optional:            true,
			},
			"timeout": schema.StringAttribute{
				MarkdownDescription: "How long to wait for the deploy (Go duration).",
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString("15m"),
			},
			"status": schema.StringAttribute{
				MarkdownDescription: "Status of the last deploy: done, error, cancelled or timeout.",
				Computed:            true,
			},
		},
	}
}

func (r *deploymentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

func (r *deploymentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m DeploymentModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	set := 0
	for _, v := range m.ids() {
		if !v.IsNull() {
			set++
		}
	}
	if set != 1 {
		resp.Diagnostics.AddAttributeError(path.Root("application_id"), "Exactly one service is required",
			"Set exactly one of application_id, compose_id, postgres_id, mysql_id, mariadb_id, mongo_id and redis_id.")
	}
	if known(m.Timeout) {
		if _, err := time.ParseDuration(m.Timeout.ValueString()); err != nil {
			resp.Diagnostics.AddAttributeError(path.Root("timeout"), "Invalid timeout", err.Error())
		}
	}
}

func (r *deploymentResource) deploy(ctx context.Context, m *DeploymentModel) error {
	t, id := m.target()
	req := t.request(id)
	req.Timeout, _ = time.ParseDuration(m.Timeout.ValueString())
	res := hooks.Deploy(ctx, r.data.Client, req)
	m.Status = types.StringValue(res.Status)
	m.ID = types.StringValue(res.DeploymentID)
	if res.DeploymentID == "" {
		m.ID = types.StringValue(req.ID + "/" + time.Now().UTC().Format(time.RFC3339))
	}
	return res.Err
}

func (r *deploymentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan DeploymentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.deploy(ctx, &plan)
	// Saved even on failure: Terraform marks it tainted and the next apply
	// deploys again.
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if err != nil {
		resp.Diagnostics.AddError("Deploy did not succeed", err.Error())
	}
}

func (r *deploymentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state DeploymentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	t, id := state.target()
	if _, err := r.data.Client.QueryRaw(ctx, t.router+".one", map[string]string{t.idField: id}); err != nil {
		if client.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading the deployed service", err.Error())
	}
}

func (r *deploymentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state DeploymentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Triggers.Equal(state.Triggers) {
		plan.ID, plan.Status = state.ID, state.Status
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	if err := r.deploy(ctx, &plan); err != nil {
		// Keep the old triggers so the next plan retries the deploy.
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		resp.Diagnostics.AddError("Deploy did not succeed", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *deploymentResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() {
		return
	}
	var plan, state DeploymentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Triggers.Equal(state.Triggers) {
		plan.ID, plan.Status = state.ID, state.Status
	} else {
		plan.ID, plan.Status = types.StringUnknown(), types.StringUnknown()
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

func (r *deploymentResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func serviceIDAttribute(description string) schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: description,
		Optional:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
}
