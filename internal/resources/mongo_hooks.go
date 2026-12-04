package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// mongoHooks delegates to the shared database hooks (database_hooks.go).
type mongoHooks struct{}

var (
	_ AfterReadHook[MongoModel, client.MongoOneOutput] = mongoHooks{}
	_ ModifyPlanHook[MongoModel]                       = mongoHooks{}
	_ AfterCreateHook[MongoModel]                      = mongoHooks{}
	_ AfterUpdateHook[MongoModel]                      = mongoHooks{}
	_ AfterDeployHook[MongoModel]                      = mongoHooks{}
)

func (m *MongoModel) db() dbModel {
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
		DatabaseUser:              &m.DatabaseUser,
		ReplicaSets:               &m.ReplicaSets,
	}
}

func (m *MongoModel) dbPtr() *dbModel {
	if m == nil {
		return nil
	}
	d := m.db()
	return &d
}

func (mongoHooks) AfterRead(_ context.Context, _ *HookContext, state *MongoModel, _ *client.MongoOneOutput) diag.Diagnostics {
	return mongoEngine.afterRead(state.db())
}

func (mongoHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, state, config *MongoModel, resp *resource.ModifyPlanResponse) {
	mongoEngine.modifyPlan(plan.dbPtr(), state.dbPtr(), config.dbPtr(), resp)
}

func (mongoHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *MongoModel, id string, _ []byte) diag.Diagnostics {
	return mongoEngine.afterCreate(ctx, hc, plan.db(), id)
}

func (mongoHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *MongoModel) diag.Diagnostics {
	return mongoEngine.afterUpdate(ctx, hc, plan.db(), state.db())
}

func (mongoHooks) AfterDeploy(ctx context.Context, hc *HookContext, plan, state, config *MongoModel, _ hooks.DeployResult) diag.Diagnostics {
	return mongoEngine.afterDeploy(ctx, hc, plan.db(), state.db(), config.db())
}
