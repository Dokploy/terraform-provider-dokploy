package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
	"github.com/Dokploy/terraform-provider-dokploy/internal/hooks"
)

// redisHooks delegates to the shared database hooks (database_hooks.go).
type redisHooks struct{}

var (
	_ AfterReadHook[RedisModel, client.RedisOneOutput] = redisHooks{}
	_ ModifyPlanHook[RedisModel]                       = redisHooks{}
	_ AfterCreateHook[RedisModel]                      = redisHooks{}
	_ AfterUpdateHook[RedisModel]                      = redisHooks{}
	_ AfterDeployHook[RedisModel]                      = redisHooks{}
)

func (m *RedisModel) db() dbModel {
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
	}
}

func (m *RedisModel) dbPtr() *dbModel {
	if m == nil {
		return nil
	}
	d := m.db()
	return &d
}

func (redisHooks) AfterRead(_ context.Context, _ *HookContext, state *RedisModel, _ *client.RedisOneOutput) diag.Diagnostics {
	return redisEngine.afterRead(state.db())
}

func (redisHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, state, config *RedisModel, resp *resource.ModifyPlanResponse) {
	redisEngine.modifyPlan(plan.dbPtr(), state.dbPtr(), config.dbPtr(), resp)
}

func (redisHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *RedisModel, id string, _ []byte) diag.Diagnostics {
	return redisEngine.afterCreate(ctx, hc, plan.db(), id)
}

func (redisHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *RedisModel) diag.Diagnostics {
	return redisEngine.afterUpdate(ctx, hc, plan.db(), state.db())
}

func (redisHooks) AfterDeploy(ctx context.Context, hc *HookContext, plan, state, config *RedisModel, _ hooks.DeployResult) diag.Diagnostics {
	return redisEngine.afterDeploy(ctx, hc, plan.db(), state.db(), config.db())
}
