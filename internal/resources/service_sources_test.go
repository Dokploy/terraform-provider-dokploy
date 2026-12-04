package resources

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func emptyApplication() *ApplicationModel {
	m := &ApplicationModel{}
	for _, ref := range m.sourceBlocks() {
		*ref.obj = types.ObjectNull(ref.types)
	}
	return m
}

func TestPutSourceNullsPreviousSource(t *testing.T) {
	state := emptyApplication()
	state.Git = types.ObjectValueMust(applicationGitAttrTypes(), map[string]attr.Value{
		"url": types.StringValue("https://x/y.git"), "branch": types.StringValue("main"),
		"ssh_key_id": types.StringNull(), "build_path": types.StringValue("/"),
	})
	plan := emptyApplication()
	plan.Docker = types.ObjectValueMust(applicationDockerAttrTypes(), map[string]attr.Value{
		"image": types.StringValue("nginx:1.27-alpine"), "registry_url": types.StringNull(),
		"username": types.StringNull(), "password": types.StringUnknown(),
	})
	body := map[string]any{}
	putSource(applicationSources, plan.sourceBlocks(), state.sourceBlocks(), body)

	want := map[string]any{
		"sourceType": "docker", "dockerImage": "nginx:1.27-alpine", "registryUrl": nil, "username": nil,
		"customGitUrl": nil, "customGitBranch": nil, "customGitSSHKeyId": nil, "customGitBuildPath": nil,
	}
	if len(body) != len(want) {
		t.Fatalf("body = %v", body)
	}
	for k, v := range want {
		if got, ok := body[k]; !ok || got != v {
			t.Errorf("%s = %v, want %v", k, got, v)
		}
	}
}

func TestReadSourceKeepsPasswordAndDefaults(t *testing.T) {
	m := emptyApplication()
	m.Docker = types.ObjectValueMust(applicationDockerAttrTypes(), map[string]attr.Value{
		"image": types.StringValue("old"), "registry_url": types.StringNull(),
		"username": types.StringValue("u"), "password": types.StringValue("secret"),
	})
	var diags diag.Diagnostics
	raw := map[string]any{"sourceType": "docker", "dockerImage": "nginx:1.27-alpine", "registryUrl": "", "username": "u", "password": "server-value"}
	readSource(applicationSources, raw, m.sourceBlocks(), &diags)
	if diags.HasError() {
		t.Fatal(diags)
	}
	got := m.Docker.Attributes()
	if got["image"].(types.String).ValueString() != "nginx:1.27-alpine" || !got["registry_url"].IsNull() || got["password"].(types.String).ValueString() != "secret" {
		t.Errorf("docker = %v", got)
	}

	raw = map[string]any{"sourceType": "github", "githubId": "g", "owner": "o", "repository": "r", "branch": "main", "buildPath": nil, "watchPaths": []any{}}
	readSource(applicationSources, raw, m.sourceBlocks(), &diags)
	if !m.Docker.IsNull() {
		t.Error("docker block should be null after the source changed")
	}
	gh := m.Github.Attributes()
	if gh["build_path"].(types.String).ValueString() != "/" || gh["trigger_type"].(types.String).ValueString() != "push" || !gh["watch_paths"].IsNull() {
		t.Errorf("github = %v", gh)
	}
}

func TestSeedDeployStatus(t *testing.T) {
	for in, want := range map[string]string{"error": "error", "done": "done", "running": "done", "idle": "done", "": "done"} {
		if got := seedDeployStatus(in).ValueString(); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestReconcileDeployStatus(t *testing.T) {
	deps := func(statuses ...string) map[string]any {
		var items []any
		for i, s := range statuses {
			items = append(items, map[string]any{"status": s, "createdAt": "2026-01-0" + string(rune('1'+i)) + "T00:00:00Z"})
		}
		return map[string]any{"deployments": items}
	}
	cases := []struct {
		current types.String
		raw     map[string]any
		want    types.String
	}{
		{types.StringNull(), deps("error", "done"), types.StringValue("done")},
		{types.StringValue("timeout"), deps("done", "error"), types.StringValue("error")},
		{types.StringValue("timeout"), deps("done", "running"), types.StringValue("timeout")},
		{types.StringValue("done"), deps("error"), types.StringValue("done")},
		{types.StringNull(), deps(), types.StringValue("done")},
		{types.StringNull(), deps("running"), types.StringValue("done")},
	}
	for i, c := range cases {
		if got := reconcileDeployStatus(c.current, "idle", c.raw); !got.Equal(c.want) {
			t.Errorf("case %d: got %v, want %v", i, got, c.want)
		}
	}
}
