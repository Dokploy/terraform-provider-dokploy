package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// serverHooks fills the nullable inputs server.create requires, sends
// `command` (only server.update accepts it) and turns Dokploy Cloud's limits
// on bought servers into plan errors.
type serverHooks struct{}

var (
	_ BeforeCreateHook[ServerModel] = serverHooks{}
	_ AfterCreateHook[ServerModel]  = serverHooks{}
	_ BeforeUpdateHook[ServerModel] = serverHooks{}
	_ ModifyPlanHook[ServerModel]   = serverHooks{}
)

func (serverHooks) BeforeCreate(_ context.Context, _ *HookContext, _ *ServerModel, body map[string]any) diag.Diagnostics {
	putNullIfMissing(body, "description", "sshKeyId")
	return nil
}

func (serverHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *ServerModel, id string, _ []byte) diag.Diagnostics {
	var diags diag.Diagnostics
	if !known(plan.Command) || plan.Command.ValueString() == "" {
		return diags
	}
	body := map[string]any{"serverId": id}
	putValue(body, "name", plan.Name)
	putValue(body, "description", plan.Description)
	putValue(body, "ipAddress", plan.IPAddress)
	putValue(body, "port", plan.Port)
	putValue(body, "username", plan.Username)
	putValue(body, "sshKeyId", plan.SSHKeyID)
	putValue(body, "serverType", plan.ServerType)
	putValue(body, "enableDockerCleanup", plan.EnableDockerCleanup)
	putValue(body, "command", plan.Command)
	putNullIfMissing(body, "description", "sshKeyId")
	if err := hc.Client.Mutate(ctx, "server.update", body, nil); err != nil {
		diags.AddError("Error setting command on dokploy_server", err.Error()+"\n\nThe server was created and is saved as tainted; the next apply replaces it.")
	}
	return diags
}

func (serverHooks) BeforeUpdate(_ context.Context, _ *HookContext, plan, state, _ *ServerModel, body map[string]any) diag.Diagnostics {
	if !plan.Command.Equal(state.Command) {
		// An empty command restores Dokploy's default setup script.
		body["command"] = plan.Command.ValueString()
	}
	return nil
}

func (serverHooks) ModifyPlan(_ context.Context, hc *HookContext, plan, state, _ *ServerModel, resp *resource.ModifyPlanResponse) {
	if !isCloud(hc) || state == nil || !state.IsCloudServer.ValueBool() {
		return
	}
	if plan == nil {
		resp.Diagnostics.AddError("Cannot destroy a Dokploy Cloud server",
			"Servers bought from Dokploy Cloud are terminated from Billing, not by Terraform. Stop managing it with a `removed` block (or `terraform state rm`) instead.")
		return
	}
	for _, c := range []struct {
		attr    string
		changed bool
	}{
		{"ip_address", !plan.IPAddress.Equal(state.IPAddress)},
		{"port", !plan.Port.Equal(state.Port)},
		{"username", !plan.Username.Equal(state.Username)},
		{"ssh_key_id", !plan.SSHKeyID.Equal(state.SSHKeyID)},
	} {
		if c.changed {
			resp.Diagnostics.AddAttributeError(path.Root(c.attr), "Cannot change a Dokploy Cloud server's connection",
				"The IP address, port, username and SSH key of a server bought from Dokploy Cloud cannot change. Revert this attribute to the server's current value.")
		}
	}
}
