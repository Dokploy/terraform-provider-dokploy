package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// mariadbHooks delegates to the shared database hooks (database_hooks.go).
type mariadbHooks struct{}

var (
	_ AfterReadHook[MariadbModel, client.MariadbOneOutput] = mariadbHooks{}
	_ ModifyPlanHook[MariadbModel]                         = mariadbHooks{}
	_ AfterCreateHook[MariadbModel]                        = mariadbHooks{}
	_ AfterUpdateHook[MariadbModel]                        = mariadbHooks{}
	_ AfterDeployHook[MariadbModel]                        = mariadbHooks{}
)

func (m *MariadbModel) db() dbModel {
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

func (m *MariadbModel) dbPtr() *dbModel {
	if m == nil {
		return nil
	}
	d := m.db()
	return &d
}

func (mariadbHooks) AfterRead(_ context.Context, _ *HookContext, state *MariadbModel, _ *client.MariadbOneOutput) diag.Diagnostics {
	return mariadbEngine.afterRead(state.db())
}

func (mariadbHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, state, config *MariadbModel, resp *resource.ModifyPlanResponse) {
	mariadbEngine.modifyPlan(plan.dbPtr(), state.dbPtr(), config.dbPtr(), resp)
}

func (mariadbHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *MariadbModel, id string, _ []byte) diag.Diagnostics {
	return mariadbEngine.afterCreate(ctx, hc, plan.db(), id)
}

func (mariadbHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *MariadbModel) diag.Diagnostics {
	return mariadbEngine.afterUpdate(ctx, hc, plan.db(), state.db())
}

func (mariadbHooks) AfterDeploy(ctx context.Context, hc *HookContext, plan, state, config *MariadbModel, _ hooks.DeployResult) diag.Diagnostics {
	return mariadbEngine.afterDeploy(ctx, hc, plan.db(), state.db(), config.db())
}
