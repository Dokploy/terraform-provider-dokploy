package resources

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// scheduleHooks checks that the target id matches schedule_type, and that
// dokploy-server schedules are not used on Dokploy Cloud.
type scheduleHooks struct{}

var _ ModifyPlanHook[ScheduleModel] = scheduleHooks{}

func (scheduleHooks) ModifyPlan(_ context.Context, hc *HookContext, plan, _, config *ScheduleModel, resp *resource.ModifyPlanResponse) {
	if plan == nil || !known(config.ScheduleType) {
		return
	}
	scheduleType := config.ScheduleType.ValueString()
	if scheduleType == "dokploy-server" && isCloud(hc) {
		resp.Diagnostics.AddAttributeError(path.Root("schedule_type"), "Not available on Dokploy Cloud",
			"`dokploy-server` schedules run on the Dokploy host, which Dokploy Cloud does not expose. Use a `server` schedule on one of your servers.")
		return
	}
	want := map[string]string{"application": "application_id", "compose": "compose_id", "server": "server_id"}[scheduleType]
	for _, t := range []struct {
		attr string
		set  bool
	}{
		{"application_id", !config.ApplicationID.IsNull()},
		{"compose_id", !config.ComposeID.IsNull()},
		{"server_id", !config.ServerID.IsNull()},
	} {
		switch {
		case t.attr == want && !t.set:
			resp.Diagnostics.AddAttributeError(path.Root(t.attr), "Missing schedule target", fmt.Sprintf("A %q schedule needs `%s`.", scheduleType, t.attr))
		case t.attr != want && t.set:
			resp.Diagnostics.AddAttributeError(path.Root(t.attr), "Unexpected schedule target", fmt.Sprintf("`%s` does not apply to a %q schedule.", t.attr, scheduleType))
		}
	}
	if scheduleType != "compose" && !config.ServiceName.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("service_name"), "Only for compose schedules", "`service_name` only applies to `compose` schedules.")
	}
}
