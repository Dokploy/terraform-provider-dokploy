package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// destinationHooks owns additional_flags (the generator cannot plan-modify
// lists yet), fills the nullable inputs Dokploy requires and runs the
// optional connection check with the full payload.
type destinationHooks struct{}

var (
	_ BeforeCreateHook[DestinationModel]                           = destinationHooks{}
	_ BeforeUpdateHook[DestinationModel]                           = destinationHooks{}
	_ AfterReadHook[DestinationModel, client.DestinationOneOutput] = destinationHooks{}
	_ ModifyPlanHook[DestinationModel]                             = destinationHooks{}
)

func (destinationHooks) BeforeCreate(ctx context.Context, hc *HookContext, plan *DestinationModel, body map[string]any) diag.Diagnostics {
	var diags diag.Diagnostics
	putNullIfMissing(body, "provider")
	body["additionalFlags"] = destinationFlags(ctx, plan.AdditionalFlags, &diags)
	if !diags.HasError() && plan.Verify.ValueBool() {
		diags.Append(testDestination(ctx, hc, body)...)
	}
	return diags
}

func (destinationHooks) BeforeUpdate(ctx context.Context, hc *HookContext, plan, _, _ *DestinationModel, body map[string]any) diag.Diagnostics {
	var diags diag.Diagnostics
	body["additionalFlags"] = destinationFlags(ctx, plan.AdditionalFlags, &diags)
	// The key is write-once, and Dokploy reads it back as null or "" when unset or undecryptable.
	dropEmpty(body, "encryptionKey", "serverId")
	if !diags.HasError() && plan.Verify.ValueBool() {
		diags.Append(testDestination(ctx, hc, body)...)
	}
	return diags
}

func (destinationHooks) AfterRead(_ context.Context, _ *HookContext, m *DestinationModel, r *client.DestinationOneOutput) diag.Diagnostics {
	if r.AdditionalFlags == nil || len(*r.AdditionalFlags) == 0 {
		m.AdditionalFlags = types.ListNull(types.StringType)
	} else {
		m.AdditionalFlags = tfStringList(*r.AdditionalFlags)
	}
	return nil
}

func (destinationHooks) ModifyPlan(_ context.Context, hc *HookContext, plan, _, config *DestinationModel, resp *resource.ModifyPlanResponse) {
	if plan == nil || !isCloud(hc) || !plan.Verify.ValueBool() {
		return
	}
	if config.ServerID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("server_id"), "Missing server_id",
			"On Dokploy Cloud the connection check runs on one of your servers: set `server_id`, or set `verify = false`.")
	}
}

func destinationFlags(ctx context.Context, l types.List, diags *diag.Diagnostics) []string {
	flags := []string{}
	if known(l) {
		diags.Append(l.ElementsAs(ctx, &flags, false)...)
	}
	return flags
}

func testDestination(ctx context.Context, hc *HookContext, body map[string]any) diag.Diagnostics {
	var diags diag.Diagnostics
	payload := make(map[string]any, len(body))
	for k, v := range body {
		if k != "destinationId" {
			payload[k] = v
		}
	}
	if err := hc.Client.Mutate(ctx, "destination.testConnection", payload, nil); err != nil {
		diags.AddError("Destination connection check failed",
			"Dokploy could not list the bucket with these settings (`verify = true`): "+err.Error())
	}
	return diags
}
