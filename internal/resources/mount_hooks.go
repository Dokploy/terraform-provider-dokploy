package resources

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// mountHooks maps the one configured parent id to serviceId and serviceType.
type mountHooks struct{}

var (
	_ ModifyPlanHook[MountModel]                        = mountHooks{}
	_ BeforeCreateHook[MountModel]                      = mountHooks{}
	_ AfterReadHook[MountModel, client.MountsOneOutput] = mountHooks{}
)

type mountParent struct {
	attr, serviceType string
	value             *types.String
}

func (m *MountModel) parents() []mountParent {
	return []mountParent{
		{"application_id", "application", &m.ApplicationID},
		{"compose_id", "compose", &m.ComposeID},
		{"postgres_id", "postgres", &m.PostgresID},
		{"mysql_id", "mysql", &m.MysqlID},
		{"mariadb_id", "mariadb", &m.MariadbID},
		{"mongo_id", "mongo", &m.MongoID},
		{"redis_id", "redis", &m.RedisID},
	}
}

func (mountHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, _, config *MountModel, resp *resource.ModifyPlanResponse) {
	if plan == nil || config == nil {
		return
	}
	var names []string
	set := 0
	for _, p := range config.parents() {
		names = append(names, p.attr)
		if !p.value.IsNull() {
			set++
		}
	}
	if set != 1 {
		resp.Diagnostics.AddAttributeError(path.Root("application_id"), "Exactly one parent is required",
			"Set exactly one of "+strings.Join(names, ", ")+".")
	}
}

func (mountHooks) BeforeCreate(_ context.Context, _ *HookContext, plan *MountModel, body map[string]any) diag.Diagnostics {
	for _, p := range plan.parents() {
		if known(*p.value) {
			body["serviceId"] = p.value.ValueString()
			body["serviceType"] = p.serviceType
		}
	}
	return nil
}

func (mountHooks) AfterRead(_ context.Context, _ *HookContext, m *MountModel, r *client.MountsOneOutput) diag.Diagnostics {
	ids := map[string]*string{
		"application": r.ApplicationId, "compose": r.ComposeId, "postgres": r.PostgresId, "mysql": r.MysqlId,
		"mariadb": r.MariadbId, "mongo": r.MongoId, "redis": r.RedisId,
	}
	for _, p := range m.parents() {
		*p.value = tfStringPtr(ids[p.serviceType])
	}
	return nil
}
