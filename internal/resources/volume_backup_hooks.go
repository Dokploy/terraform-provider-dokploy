package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// volumeBackupHooks requires exactly one service id and derives
// serviceType from it.
type volumeBackupHooks struct{}

var (
	_ ModifyPlanHook[VolumeBackupModel]   = volumeBackupHooks{}
	_ BeforeCreateHook[VolumeBackupModel] = volumeBackupHooks{}
)

func (volumeBackupHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, _, config *VolumeBackupModel, resp *resource.ModifyPlanResponse) {
	if plan == nil {
		return
	}
	kind := chooseParent(&resp.Diagnostics, []parentRef{
		{"application_id", "application", config.ApplicationID},
		{"compose_id", "compose", config.ComposeID},
		{"postgres_id", "postgres", config.PostgresID},
		{"mysql_id", "mysql", config.MysqlID},
		{"mariadb_id", "mariadb", config.MariadbID},
		{"mongo_id", "mongo", config.MongoID},
		{"redis_id", "redis", config.RedisID},
		{"libsql_id", "libsql", config.LibsqlID},
	})
	if kind == "" {
		return
	}
	plan.ServiceType = types.StringValue(kind)
	if kind != "compose" && !config.ServiceName.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("service_name"), "Only for compose volume backups", "`service_name` only applies with `compose_id`.")
	}
}

func (volumeBackupHooks) BeforeCreate(_ context.Context, _ *HookContext, plan *VolumeBackupModel, body map[string]any) diag.Diagnostics {
	putValue(body, "serviceType", plan.ServiceType)
	return nil
}
