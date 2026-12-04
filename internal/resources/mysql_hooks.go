package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// mysqlHooks delegates to the shared database hooks (database_hooks.go).
type mysqlHooks struct{}

var (
	_ AfterReadHook[MysqlModel, client.MysqlOneOutput] = mysqlHooks{}
	_ ModifyPlanHook[MysqlModel]                       = mysqlHooks{}
	_ AfterCreateHook[MysqlModel]                      = mysqlHooks{}
	_ AfterUpdateHook[MysqlModel]                      = mysqlHooks{}
	_ AfterDeployHook[MysqlModel]                      = mysqlHooks{}
)

func (m *MysqlModel) db() dbModel {
	if m == nil {
		return dbModel{}
	}
	return dbModel{
		ID:                        &m.ID,
		AppName:                   &m.AppName,
		ApplicationStatus:         &m.ApplicationStatus,
		LastDeploymentStatus:      &m.LastDeploymentStatus,
		DockerImage:               &m.DockerImage,
		DatabasePassword:          &m.DatabasePassword,
		DatabasePasswordWO:        &m.DatabasePasswordWO,
		DatabasePasswordWOVersion: &m.DatabasePasswordWOVersion,
		Env:                       &m.Env,
		DataVolumeName:            &m.DataVolumeName,
		InternalHost:              &m.InternalHost,
		InternalConnectionURL:     &m.InternalConnectionURL,
		InternalPort:              &m.InternalPort,
		DatabaseName:              &m.DatabaseName,
		DatabaseUser:              &m.DatabaseUser,
		DatabaseRootPassword:      &m.DatabaseRootPassword,
	}
}

func (m *MysqlModel) dbPtr() *dbModel {
	if m == nil {
		return nil
	}
	d := m.db()
	return &d
}

func (mysqlHooks) AfterRead(_ context.Context, _ *HookContext, state *MysqlModel, _ *client.MysqlOneOutput) diag.Diagnostics {
	return mysqlEngine.afterRead(state.db())
}

func (mysqlHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, state, config *MysqlModel, resp *resource.ModifyPlanResponse) {
	mysqlEngine.modifyPlan(plan.dbPtr(), state.dbPtr(), config.dbPtr(), resp)
}

func (mysqlHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *MysqlModel, id string, _ []byte) diag.Diagnostics {
	return mysqlEngine.afterCreate(ctx, hc, plan.db(), id)
}

func (mysqlHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *MysqlModel) diag.Diagnostics {
	return mysqlEngine.afterUpdate(ctx, hc, plan.db(), state.db())
}

func (mysqlHooks) AfterDeploy(ctx context.Context, hc *HookContext, plan, state, config *MysqlModel, _ hooks.DeployResult) diag.Diagnostics {
	return mysqlEngine.afterDeploy(ctx, hc, plan.db(), state.db(), config.db())
}
