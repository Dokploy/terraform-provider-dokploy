package resources

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// databaseBackupHooks derives databaseType and backupType from the parent
// id, and nests `metadata` under the database type as Dokploy stores it.
// Without a parent id Dokploy would create a web server backup, so exactly
// one is required.
type databaseBackupHooks struct{}

var (
	_ ModifyPlanHook[DatabaseBackupModel]                        = databaseBackupHooks{}
	_ BeforeCreateHook[DatabaseBackupModel]                      = databaseBackupHooks{}
	_ BeforeUpdateHook[DatabaseBackupModel]                      = databaseBackupHooks{}
	_ AfterReadHook[DatabaseBackupModel, client.BackupOneOutput] = databaseBackupHooks{}
)

type backupListItem struct {
	BackupId      string  `json:"backupId"`
	DestinationId string  `json:"destinationId"`
	Schedule      string  `json:"schedule"`
	Prefix        string  `json:"prefix"`
	Database      string  `json:"database"`
	ServiceName   *string `json:"serviceName"`
}

// parentBackups lists the parent's backups through its `.one`, which embeds
// them: Dokploy has no backup list procedure.
func parentBackups(ctx context.Context, hc *HookContext, plan *DatabaseBackupModel) ([]backupListItem, error) {
	for _, p := range []struct {
		kind  string
		value types.String
	}{
		{"postgres", plan.PostgresID},
		{"mysql", plan.MysqlID},
		{"mariadb", plan.MariadbID},
		{"mongo", plan.MongoID},
		{"compose", plan.ComposeID},
	} {
		if !known(p.value) {
			continue
		}
		var out struct {
			Backups []backupListItem `json:"backups"`
		}
		err := hc.Client.Query(ctx, p.kind+".one", map[string]string{p.kind + "Id": p.value.ValueString()}, &out)
		return out.Backups, err
	}
	return nil, fmt.Errorf("the backup has no parent id")
}

func (databaseBackupHooks) ExistingIDs(ctx context.Context, hc *HookContext, plan *DatabaseBackupModel) (map[string]bool, error) {
	backups, err := parentBackups(ctx, hc, plan)
	if err != nil {
		return nil, err
	}
	ids := make(map[string]bool, len(backups))
	for _, b := range backups {
		ids[b.BackupId] = true
	}
	return ids, nil
}

func (databaseBackupHooks) FindCreated(ctx context.Context, hc *HookContext, plan *DatabaseBackupModel, existing map[string]bool) (string, error) {
	backups, err := parentBackups(ctx, hc, plan)
	if err != nil {
		return "", err
	}
	var candidates []createdCandidate
	for _, b := range backups {
		if b.DestinationId != plan.DestinationID.ValueString() || b.Schedule != plan.Schedule.ValueString() ||
			b.Prefix != plan.Prefix.ValueString() || b.Database != plan.Database.ValueString() {
			continue
		}
		if known(plan.ServiceName) && (b.ServiceName == nil || *b.ServiceName != plan.ServiceName.ValueString()) {
			continue
		}
		candidates = append(candidates, createdCandidate{ID: b.BackupId})
	}
	return pickCreated("backup", candidates, existing)
}

var composeBackupEngines = map[string]bool{"postgres": true, "mysql": true, "mariadb": true, "mongo": true}

func (databaseBackupHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, _, config *DatabaseBackupModel, resp *resource.ModifyPlanResponse) {
	if plan == nil {
		return
	}
	kind := chooseParent(&resp.Diagnostics, []parentRef{
		{"postgres_id", "postgres", config.PostgresID},
		{"mysql_id", "mysql", config.MysqlID},
		{"mariadb_id", "mariadb", config.MariadbID},
		{"mongo_id", "mongo", config.MongoID},
		{"compose_id", "compose", config.ComposeID},
	})
	switch kind {
	case "":
		return
	case "compose":
		plan.BackupType = types.StringValue("compose")
		if config.DatabaseType.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("database_type"), "Missing database_type",
				"A compose backup needs `database_type` (postgres, mysql, mariadb or mongo) to know how to dump the database.")
		} else if known(config.DatabaseType) && !composeBackupEngines[config.DatabaseType.ValueString()] {
			resp.Diagnostics.AddAttributeError(path.Root("database_type"), "Unsupported database_type",
				"A compose backup supports postgres, mysql, mariadb or mongo.")
		}
	default:
		plan.BackupType = types.StringValue("database")
		if config.DatabaseType.IsNull() {
			plan.DatabaseType = types.StringValue(kind)
		} else if known(config.DatabaseType) && config.DatabaseType.ValueString() != kind {
			resp.Diagnostics.AddAttributeError(path.Root("database_type"), "Wrong database_type",
				fmt.Sprintf("The parent is a %s database; remove `database_type` or set it to %q.", kind, kind))
		}
		for _, a := range []struct {
			name string
			set  bool
		}{{"service_name", !config.ServiceName.IsNull()}, {"metadata", !config.Metadata.IsNull()}} {
			if a.set {
				resp.Diagnostics.AddAttributeError(path.Root(a.name), "Only for compose backups", fmt.Sprintf("`%s` only applies with `compose_id`.", a.name))
			}
		}
	}
}

func (databaseBackupHooks) BeforeCreate(ctx context.Context, _ *HookContext, plan *DatabaseBackupModel, body map[string]any) diag.Diagnostics {
	var diags diag.Diagnostics
	putValue(body, "backupType", plan.BackupType)
	if m := backupMetadata(ctx, plan, &diags); m != nil {
		body["metadata"] = m
	}
	return diags
}

func (databaseBackupHooks) BeforeUpdate(ctx context.Context, _ *HookContext, plan, _, _ *DatabaseBackupModel, body map[string]any) diag.Diagnostics {
	var diags diag.Diagnostics
	body["metadata"] = backupMetadata(ctx, plan, &diags)
	dropEmpty(body, "customName")
	return diags
}

func (databaseBackupHooks) AfterRead(_ context.Context, _ *HookContext, m *DatabaseBackupModel, r *client.BackupOneOutput) diag.Diagnostics {
	var diags diag.Diagnostics
	m.Metadata = types.MapNull(types.StringType)
	if r.Metadata == nil {
		return diags
	}
	raw, err := json.Marshal(r.Metadata)
	if err != nil {
		diags.AddError("Error reading backup metadata", err.Error())
		return diags
	}
	var byEngine map[string]map[string]any
	if err := json.Unmarshal(raw, &byEngine); err != nil {
		diags.AddError("Error reading backup metadata", err.Error())
		return diags
	}
	fields, ok := byEngine[string(r.DatabaseType)]
	if !ok || len(fields) == 0 {
		return diags
	}
	elems := make(map[string]attr.Value, len(fields))
	for k, v := range fields {
		elems[k] = types.StringValue(fmt.Sprint(v))
	}
	m.Metadata = types.MapValueMust(types.StringType, elems)
	return diags
}

func backupMetadata(ctx context.Context, plan *DatabaseBackupModel, diags *diag.Diagnostics) map[string]any {
	if !known(plan.Metadata) || !known(plan.DatabaseType) {
		return nil
	}
	fields := map[string]string{}
	diags.Append(plan.Metadata.ElementsAs(ctx, &fields, false)...)
	return map[string]any{plan.DatabaseType.ValueString(): fields}
}
