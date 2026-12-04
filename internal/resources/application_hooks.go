package resources

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// applicationHooks translates the source blocks to the flat API fields,
// writes env through saveEnvironment and reconciles the deploy status.
type applicationHooks struct{}

var (
	_ ModifyPlanHook[ApplicationModel]                             = applicationHooks{}
	_ BeforeCreateHook[ApplicationModel]                           = applicationHooks{}
	_ AfterCreateHook[ApplicationModel]                            = applicationHooks{}
	_ BeforeUpdateHook[ApplicationModel]                           = applicationHooks{}
	_ AfterUpdateHook[ApplicationModel]                            = applicationHooks{}
	_ AfterReadHook[ApplicationModel, client.ApplicationOneOutput] = applicationHooks{}
)

var applicationSources = []sourceKind{
	{block: "github", sourceType: "github", attrs: []sourceAttr{
		{tf: "github_id", api: "githubId"}, {tf: "owner", api: "owner"}, {tf: "repository", api: "repository"},
		{tf: "branch", api: "branch"}, {tf: "build_path", api: "buildPath", def: "/"},
		{tf: "trigger_type", api: "triggerType", def: "push"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "gitlab", sourceType: "gitlab", attrs: []sourceAttr{
		{tf: "gitlab_id", api: "gitlabId"}, {tf: "project_id", api: "gitlabProjectId"}, {tf: "owner", api: "gitlabOwner"},
		{tf: "repository", api: "gitlabRepository"}, {tf: "path_namespace", api: "gitlabPathNamespace"},
		{tf: "branch", api: "gitlabBranch"}, {tf: "build_path", api: "gitlabBuildPath", def: "/"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "bitbucket", sourceType: "bitbucket", attrs: []sourceAttr{
		{tf: "bitbucket_id", api: "bitbucketId"}, {tf: "owner", api: "bitbucketOwner"}, {tf: "repository", api: "bitbucketRepository"},
		{tf: "repository_slug", api: "bitbucketRepositorySlug"}, {tf: "branch", api: "bitbucketBranch"},
		{tf: "build_path", api: "bitbucketBuildPath", def: "/"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "gitea", sourceType: "gitea", attrs: []sourceAttr{
		{tf: "gitea_id", api: "giteaId"}, {tf: "owner", api: "giteaOwner"}, {tf: "repository", api: "giteaRepository"},
		{tf: "branch", api: "giteaBranch"}, {tf: "build_path", api: "giteaBuildPath", def: "/"}, {tf: "watch_paths", api: "watchPaths"},
	}},
	{block: "git", sourceType: "git", attrs: []sourceAttr{
		{tf: "url", api: "customGitUrl"}, {tf: "branch", api: "customGitBranch"},
		{tf: "ssh_key_id", api: "customGitSSHKeyId"}, {tf: "build_path", api: "customGitBuildPath", def: "/"},
	}},
	{block: "docker", sourceType: "docker", attrs: []sourceAttr{
		{tf: "image", api: "dockerImage"}, {tf: "registry_url", api: "registryUrl"},
		{tf: "username", api: "username"}, {tf: "password", api: "password", noReadback: true},
	}},
}

func (m *ApplicationModel) sourceBlocks() map[string]blockRef {
	return map[string]blockRef{
		"github":    {&m.Github, applicationGithubAttrTypes()},
		"gitlab":    {&m.Gitlab, applicationGitlabAttrTypes()},
		"bitbucket": {&m.Bitbucket, applicationBitbucketAttrTypes()},
		"gitea":     {&m.Gitea, applicationGiteaAttrTypes()},
		"git":       {&m.Git, applicationGitAttrTypes()},
		"docker":    {&m.Docker, applicationDockerAttrTypes()},
	}
}

func (applicationHooks) ModifyPlan(_ context.Context, _ *HookContext, plan, _, config *ApplicationModel, resp *resource.ModifyPlanResponse) {
	if plan == nil || config == nil {
		return
	}
	validateOneSource(applicationSources, config.sourceBlocks(), resp)
}

func (applicationHooks) BeforeCreate(_ context.Context, _ *HookContext, plan *ApplicationModel, body map[string]any) diag.Diagnostics {
	if kind, _, _ := activeSource(applicationSources, plan.sourceBlocks()); kind != nil {
		body["sourceType"] = kind.sourceType
	}
	return nil
}

func (applicationHooks) AfterCreate(ctx context.Context, hc *HookContext, plan *ApplicationModel, id string, _ []byte) diag.Diagnostics {
	var diags diag.Diagnostics
	body := map[string]any{"applicationId": id}
	putSource(applicationSources, plan.sourceBlocks(), nil, body)
	if err := hc.Client.Mutate(ctx, "application.update", body, nil); err != nil {
		diags.AddError("Error setting the application source", err.Error())
		return diags
	}
	if known(plan.Env) || known(plan.BuildArgs) || known(plan.BuildSecrets) || !plan.CreateEnvFile.ValueBool() {
		diags.Append(saveApplicationEnv(ctx, hc, id, plan)...)
	}
	return diags
}

func (applicationHooks) BeforeUpdate(_ context.Context, _ *HookContext, plan, state, _ *ApplicationModel, body map[string]any) diag.Diagnostics {
	if !sourcesEqual(plan.sourceBlocks(), state.sourceBlocks()) {
		putSource(applicationSources, plan.sourceBlocks(), state.sourceBlocks(), body)
	}
	return nil
}

func (applicationHooks) AfterUpdate(ctx context.Context, hc *HookContext, plan, state, _ *ApplicationModel) diag.Diagnostics {
	if plan.Env.Equal(state.Env) && plan.BuildArgs.Equal(state.BuildArgs) && plan.BuildSecrets.Equal(state.BuildSecrets) && plan.CreateEnvFile.Equal(state.CreateEnvFile) {
		return nil
	}
	return saveApplicationEnv(ctx, hc, state.ID.ValueString(), plan)
}

func saveApplicationEnv(ctx context.Context, hc *HookContext, id string, plan *ApplicationModel) diag.Diagnostics {
	body := map[string]any{"applicationId": id, "createEnvFile": plan.CreateEnvFile.ValueBool()}
	return saveEnv(ctx, hc, "application.saveEnvironment", body, map[string]types.Map{
		"env": plan.Env, "buildArgs": plan.BuildArgs, "buildSecrets": plan.BuildSecrets,
	})
}

func (applicationHooks) AfterRead(_ context.Context, _ *HookContext, m *ApplicationModel, r *client.ApplicationOneOutput) diag.Diagnostics {
	var diags diag.Diagnostics
	raw := toRawMap(r, &diags)
	if raw == nil {
		return diags
	}
	readSource(applicationSources, raw, m.sourceBlocks(), &diags)
	m.LastDeploymentStatus = reconcileDeployStatus(m.LastDeploymentStatus, string(r.ApplicationStatus), raw)
	return diags
}

func sourcesEqual(a, b map[string]blockRef) bool {
	for k, ref := range a {
		if !ref.obj.Equal(*b[k].obj) {
			return false
		}
	}
	return true
}
