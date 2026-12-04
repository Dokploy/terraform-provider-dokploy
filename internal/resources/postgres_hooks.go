package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// postgresHooks delegates to the shared database hooks (database_hooks.go).
type postgresHooks struct{}

var (
	_ AfterReadHook[PostgresModel, client.PostgresOneOutput] = postgresHooks{}
	_ ModifyPlanHook[PostgresModel]                          = postgresHooks{}
	_ AfterCreateHook[PostgresModel]                         = postgresHooks{}
	_ AfterUpdateHook[PostgresModel]                         = postgresHooks{}
	_ AfterDeployHook[PostgresModel]                         = postgresHooks{}
)

func (m *PostgresModel) db() dbModel {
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
		AllowMajorUpgrade:         &m.AllowMajorUpgrade,
	}
}

func (m *PostgresModel) dbPtr() *dbModel {
	if m == nil {
		return nil
	}
	d := m.db()
	return &d
}

func (postgresHooks) AfterRead(_ context.Context, _ *HookContext, state *PostgresModel, _ *client.PostgresOneOutput) diag.Diagnostics {
	return postgresEngine.afterRead(state.db())
}

func (postgresHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, state, config *PostgresModel, resp *resource.ModifyPlanResponse) {
	postgresEngine.modifyPlan(plan.dbPtr(), state.dbPtr(), config.dbPtr(), resp)
}

func (postgresHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *PostgresModel, id string, _ []byte) diag.Diagnostics {
	return postgresEngine.afterCreate(ctx, hc, plan.db(), id)
}

func (postgresHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *PostgresModel) diag.Diagnostics {
	return postgresEngine.afterUpdate(ctx, hc, plan.db(), state.db())
}

func (postgresHooks) AfterDeploy(ctx context.Context, hc *HookContext, plan, state, config *PostgresModel, _ hooks.DeployResult) diag.Diagnostics {
	return postgresEngine.afterDeploy(ctx, hc, plan.db(), state.db(), config.db())
}
