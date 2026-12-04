package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// registryHooks sends the only registryType create accepts and keeps an
// imported registry in place when login_server_id (never read back) is set.
type registryHooks struct{}

var (
	_ BeforeCreateHook[RegistryModel] = registryHooks{}
	_ ModifyPlanHook[RegistryModel]   = registryHooks{}
)

func (registryHooks) BeforeCreate(_ context.Context, _ *HookContext, _ *RegistryModel, body map[string]any) diag.Diagnostics {
	body["registryType"] = "cloud"
	putNullIfMissing(body, "imagePrefix")
	return nil
}

func (registryHooks) ModifyPlan(_ context.Context, hc *HookContext, plan, state, config *RegistryModel, resp *resource.ModifyPlanResponse) {
	if plan == nil {
		return
	}
	if isCloud(hc) && config.LoginServerID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("login_server_id"), "Missing login_server_id",
			"On Dokploy Cloud, `docker login` runs on one of your servers: set `login_server_id`.")
	}
	if state != nil {
		keepInPlaceIfImported(resp, "login_server_id", state.LoginServerID)
	}
}
