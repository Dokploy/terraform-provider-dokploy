package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// domainHooks picks domainType from the parent and applies enabled = false
// after create, since domain.create does not take it.
type domainHooks struct{}

var (
	_ ModifyPlanHook[DomainModel]   = domainHooks{}
	_ BeforeCreateHook[DomainModel] = domainHooks{}
	_ AfterCreateHook[DomainModel]  = domainHooks{}
	_ BeforeUpdateHook[DomainModel] = domainHooks{}
)

func (domainHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, _, config *DomainModel, resp *resource.ModifyPlanResponse) {
	if plan == nil || config == nil {
		return
	}
	hasApp, hasCompose := !config.ApplicationID.IsNull(), !config.ComposeID.IsNull()
	if hasApp == hasCompose {
		resp.Diagnostics.AddAttributeError(path.Root("application_id"), "Exactly one parent is required",
			"Set exactly one of application_id and compose_id.")
		return
	}
	if hasCompose && config.ServiceName.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("service_name"), "Missing service_name",
			"service_name is required with compose_id: it names the service of the compose file that receives the traffic.")
	}
}

func (domainHooks) BeforeCreate(_ context.Context, _ *HookContext, plan *DomainModel, body map[string]any) diag.Diagnostics {
	if plan.ComposeID.IsNull() {
		body["domainType"] = "application"
	} else {
		body["domainType"] = "compose"
	}
	return nil
}

func (domainHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *DomainModel, id string, _ []byte) diag.Diagnostics {
	var diags diag.Diagnostics
	if !known(plan.Enabled) || plan.Enabled.ValueBool() {
		return diags
	}
	body := map[string]any{"domainId": id, "host": plan.Host.ValueString(), "enabled": false}
	if err := hc.Client.Mutate(ctx, "domain.update", body, nil); err != nil {
		diags.AddError("Error disabling dokploy_domain after create", err.Error())
	}
	return diags
}

func (domainHooks) BeforeUpdate(_ context.Context, _ *HookContext, plan, state, _ *DomainModel, body map[string]any) diag.Diagnostics {
	if !plan.Enabled.Equal(state.Enabled) {
		putValue(body, "enabled", plan.Enabled)
	}
	return nil
}
