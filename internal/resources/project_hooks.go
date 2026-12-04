package resources

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// projectHooks manages the default (production) environment's id and env,
// and the force_destroy guard.
type projectHooks struct{}

var (
	_ AfterReadHook[ProjectModel, client.ProjectOneOutput]                     = projectHooks{}
	_ DataSourceAfterReadHook[ProjectDataSourceModel, client.ProjectOneOutput] = projectHooks{}
	_ AfterCreateHook[ProjectModel]                                            = projectHooks{}
	_ AfterUpdateHook[ProjectModel]                                            = projectHooks{}
	_ BeforeDeleteHook[ProjectModel]                                           = projectHooks{}
)

func (projectHooks) AfterRead(_ context.Context, _ *HookContext, m *ProjectModel, r *client.ProjectOneOutput) diag.Diagnostics {
	var diags diag.Diagnostics
	prior := m.DefaultEnvironmentEnv
	m.DefaultEnvironmentID = types.StringNull()
	m.DefaultEnvironmentEnv = types.MapNull(types.StringType)
	for _, e := range r.Environments {
		if e.IsDefault {
			m.DefaultEnvironmentID = types.StringValue(e.EnvironmentId)
			m.DefaultEnvironmentEnv = emptyAsNull(envFromAPI(e.Env, &diags, "default_environment_env"), prior)
		}
	}
	return diags
}

func (projectHooks) DataSourceAfterRead(_ context.Context, _ *HookContext, m *ProjectDataSourceModel, r *client.ProjectOneOutput) diag.Diagnostics {
	m.DefaultEnvironmentID = types.StringNull()
	for _, e := range r.Environments {
		if e.IsDefault {
			m.DefaultEnvironmentID = types.StringValue(e.EnvironmentId)
		}
	}
	return nil
}

func (projectHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *ProjectModel, _ string, raw []byte) diag.Diagnostics {
	if !known(plan.DefaultEnvironmentEnv) {
		return nil
	}
	envID, err := idFromResponse(raw, "environment", "environmentId")
	if err != nil {
		var diags diag.Diagnostics
		diags.AddError("Error setting default_environment_env", err.Error())
		return diags
	}
	return saveDefaultEnvironmentEnv(ctx, hc, envID, plan.DefaultEnvironmentEnv)
}

func (projectHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *ProjectModel) diag.Diagnostics {
	if plan.DefaultEnvironmentEnv.Equal(state.DefaultEnvironmentEnv) {
		return nil
	}
	return saveDefaultEnvironmentEnv(ctx, hc, state.DefaultEnvironmentID.ValueString(), plan.DefaultEnvironmentEnv)
}

func saveDefaultEnvironmentEnv(ctx context.Context, hc *HookContext, envID string, env types.Map) diag.Diagnostics {
	var diags diag.Diagnostics
	serialized := envToAPI(ctx, env, &diags)
	if diags.HasError() {
		return diags
	}
	body := map[string]any{"environmentId": envID, "env": serialized.ValueString()}
	if err := hc.Client.Mutate(ctx, "environment.update", body, nil); err != nil {
		diags.AddError("Error setting default_environment_env", err.Error())
	}
	return diags
}

func (projectHooks) BeforeDelete(ctx context.Context, hc *HookContext, state *ProjectModel) diag.Diagnostics {
	var diags diag.Diagnostics
	raw, err := hc.Client.QueryRaw(ctx, "project.one", map[string]string{"projectId": state.ID.ValueString()})
	if err != nil {
		if !client.IsNotFound(err) {
			diags.AddError("Error checking project services before destroy", err.Error())
		}
		return diags
	}
	var project struct {
		Environments []map[string]any `json:"environments"`
	}
	if err := json.Unmarshal(raw, &project); err != nil {
		diags.AddError("Error checking project services before destroy", err.Error())
		return diags
	}
	var services []hooks.ServiceRef
	for _, env := range project.Environments {
		services = append(services, hooks.ServicesInEnvironment(env)...)
	}
	if len(services) == 0 {
		return diags
	}
	if !state.ForceDestroy.ValueBool() {
		diags.AddError("Project still has services",
			fmt.Sprintf("Destroying project %q would orphan its running containers. Remove these services first, or set force_destroy = true to delete them: %s", state.Name.ValueString(), hooks.DescribeServices(services)))
		return diags
	}
	const kept = "\n\nThe project was kept; fix the error and destroy again."
	if err := hooks.ForceDestroy(ctx, hc.Client, services); err != nil {
		diags.AddError("Error force-destroying project services", err.Error()+kept)
		return diags
	}
	return diags
}
