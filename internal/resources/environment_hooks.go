package resources

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// environmentHooks guards destroy: Dokploy deletes the row but leaves the
// services' containers running.
type environmentHooks struct{}

var _ BeforeDeleteHook[EnvironmentModel] = environmentHooks{}

func (environmentHooks) BeforeDelete(ctx context.Context, hc *HookContext, state *EnvironmentModel) diag.Diagnostics {
	var diags diag.Diagnostics
	raw, err := hc.Client.QueryRaw(ctx, "environment.one", map[string]string{"environmentId": state.ID.ValueString()})
	if err != nil {
		if !client.IsNotFound(err) {
			diags.AddError("Error checking environment services before destroy", err.Error())
		}
		return diags
	}
	services, err := hooks.ServicesInRaw(raw)
	if err != nil {
		diags.AddError("Error checking environment services before destroy", err.Error())
		return diags
	}
	if len(services) == 0 {
		return diags
	}
	if !state.ForceDestroy.ValueBool() {
		diags.AddError("Environment still has services",
			fmt.Sprintf("Destroying environment %q would orphan its running containers. Remove these services first, or set force_destroy = true to delete them: %s", state.Name.ValueString(), hooks.DescribeServices(services)))
		return diags
	}
	if err := hooks.ForceDestroy(ctx, hc.Client, services); err != nil {
		diags.AddError("Error force-destroying environment services", err.Error()+"\n\nThe environment was kept; fix the error and destroy again.")
	}
	return diags
}
