package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// composeHooks translates the source blocks to the flat API fields, writes
// env through saveEnvironment and reconciles the deploy status.
type composeHooks struct{}

var (
	_ ModifyPlanHook[ComposeModel]                         = composeHooks{}
	_ BeforeCreateHook[ComposeModel]                       = composeHooks{}
	_ AfterCreateHook[ComposeModel]                        = composeHooks{}
	_ BeforeUpdateHook[ComposeModel]                       = composeHooks{}
	_ AfterUpdateHook[ComposeModel]                        = composeHooks{}
	_ AfterReadHook[ComposeModel, client.ComposeOneOutput] = composeHooks{}
)

var composeSources = []sourceKind{
	{block: "github", sourceType: "github", attrs: []sourceAttr{
		{tf: "github_id", api: "githubId"}, {tf: "owner", api: "owner"}, {tf: "repository", api: "repository"},
		{tf: "branch", api: "branch"}, {tf: "trigger_type", api: "triggerType", def: "push"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "gitlab", sourceType: "gitlab", attrs: []sourceAttr{
		{tf: "gitlab_id", api: "gitlabId"}, {tf: "project_id", api: "gitlabProjectId"}, {tf: "owner", api: "gitlabOwner"},
		{tf: "repository", api: "gitlabRepository"}, {tf: "path_namespace", api: "gitlabPathNamespace"},
		{tf: "branch", api: "gitlabBranch"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "bitbucket", sourceType: "bitbucket", attrs: []sourceAttr{
		{tf: "bitbucket_id", api: "bitbucketId"}, {tf: "owner", api: "bitbucketOwner"}, {tf: "repository", api: "bitbucketRepository"},
		{tf: "repository_slug", api: "bitbucketRepositorySlug"}, {tf: "branch", api: "bitbucketBranch"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "gitea", sourceType: "gitea", attrs: []sourceAttr{
		{tf: "gitea_id", api: "giteaId"}, {tf: "owner", api: "giteaOwner"}, {tf: "repository", api: "giteaRepository"},
		{tf: "branch", api: "giteaBranch"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "git", sourceType: "git", attrs: []sourceAttr{
		{tf: "url", api: "customGitUrl"}, {tf: "branch", api: "customGitBranch"}, {tf: "ssh_key_id", api: "customGitSSHKeyId"},
	}},
	{block: "raw", sourceType: "raw", attrs: []sourceAttr{
		{tf: "compose_file", api: "composeFile"},
	}},
}

func (m *ComposeModel) sourceBlocks() map[string]blockRef {
	return map[string]blockRef{
		"github":    {&m.Github, composeGithubAttrTypes()},
		"gitlab":    {&m.Gitlab, composeGitlabAttrTypes()},
		"bitbucket": {&m.Bitbucket, composeBitbucketAttrTypes()},
		"gitea":     {&m.Gitea, composeGiteaAttrTypes()},
		"git":       {&m.Git, composeGitAttrTypes()},
		"raw":       {&m.Raw, composeRawAttrTypes()},
	}
}

func (composeHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, _, config *ComposeModel, resp *resource.ModifyPlanResponse) {
	if plan == nil || config == nil {
		return
	}
	validateOneSource(composeSources, config.sourceBlocks(), resp)
}

func (composeHooks) BeforeCreate(_ context.Context, _ *HookContext, plan *ComposeModel, body map[string]any) diag.Diagnostics {
	kind, obj, _ := activeSource(composeSources, plan.sourceBlocks())
	if kind == nil {
		return nil
	}
	body["sourceType"] = kind.sourceType
	if kind.block == "raw" {
		putValue(body, "composeFile", obj.Attributes()["compose_file"])
	}
	return nil
}

func (composeHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *ComposeModel, id string, _ []byte) diag.Diagnostics {
	var diags diag.Diagnostics
	body := map[string]any{"composeId": id}
	putSource(composeSources, plan.sourceBlocks(), nil, body)
	if err := hc.Client.Mutate(ctx, "compose.update", body, nil); err != nil {
		diags.AddError("Error setting the compose source", err.Error())
		return diags
	}
	if known(plan.Env) || !plan.CreateEnvFile.ValueBool() {
		diags.Append(saveComposeEnv(ctx, hc, id, plan)...)
	}
	return diags
}

func (composeHooks) BeforeUpdate(_ context.Context, _ *HookContext, plan, state, _ *ComposeModel, body map[string]any) diag.Diagnostics {
	if !sourcesEqual(plan.sourceBlocks(), state.sourceBlocks()) {
		putSource(composeSources, plan.sourceBlocks(), state.sourceBlocks(), body)
	}
	return nil
}

func (composeHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *ComposeModel) diag.Diagnostics {
	if plan.Env.Equal(state.Env) && plan.CreateEnvFile.Equal(state.CreateEnvFile) {
		return nil
	}
	return saveComposeEnv(ctx, hc, state.ID.ValueString(), plan)
}

func saveComposeEnv(ctx context.Context, hc *HookContext, id string, plan *ComposeModel) diag.Diagnostics {
	body := map[string]any{"composeId": id, "createEnvFile": plan.CreateEnvFile.ValueBool()}
	return saveEnv(ctx, hc, "compose.saveEnvironment", body, map[string]types.Map{"env": plan.Env})
}

func (composeHooks) AfterRead(_ context.Context, _ *HookContext, m *ComposeModel, r *client.ComposeOneOutput) diag.Diagnostics {
	var diags diag.Diagnostics
	raw := toRawMap(r, &diags)
	if raw == nil {
		return diags
	}
	readSource(composeSources, raw, m.sourceBlocks(), &diags)
	m.LastDeploymentStatus = reconcileDeployStatus(m.LastDeploymentStatus, string(r.ComposeStatus), raw)
	return diags
}
