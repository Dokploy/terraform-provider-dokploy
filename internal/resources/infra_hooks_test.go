package resources

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestChooseParent(t *testing.T) {
	ref := func(attr, kind string, v types.String) parentRef { return parentRef{attr, kind, v} }
	cases := []struct {
		name    string
		parents []parentRef
		want    string
		errPart string
	}{
		{"one known", []parentRef{ref("a_id", "a", types.StringValue("x")), ref("b_id", "b", types.StringNull())}, "a", ""},
		{"one unknown", []parentRef{ref("a_id", "a", types.StringNull()), ref("b_id", "b", types.StringUnknown())}, "b", ""},
		{"none", []parentRef{ref("a_id", "a", types.StringNull()), ref("b_id", "b", types.StringValue(""))}, "", "Set exactly one of `a_id`, `b_id`"},
		{"two", []parentRef{ref("a_id", "a", types.StringValue("x")), ref("b_id", "b", types.StringUnknown())}, "", "got `a_id`, `b_id`"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var diags diag.Diagnostics
			if got := chooseParent(&diags, tc.parents); got != tc.want {
				t.Fatalf("kind = %q, want %q", got, tc.want)
			}
			assertDiag(t, diags, tc.errPart)
		})
	}
}

func TestScheduleDokployServerRejectedOnCloud(t *testing.T) {
	m := &ScheduleModel{ScheduleType: types.StringValue("dokploy-server"), ApplicationID: types.StringNull(), ComposeID: types.StringNull(), ServerID: types.StringNull(), ServiceName: types.StringNull()}
	for _, cloud := range []bool{false, true} {
		resp := &resource.ModifyPlanResponse{}
		scheduleHooks{}.ModifyPlan(context.Background(), &HookContext{Data: &ProviderData{IsCloud: cloud}}, m, nil, m, resp)
		want := ""
		if cloud {
			want = "Not available on Dokploy Cloud"
		}
		assertDiag(t, resp.Diagnostics, want)
	}
}

func TestServerCloudRestrictions(t *testing.T) {
	state := &ServerModel{IsCloudServer: types.BoolValue(true), IPAddress: types.StringValue("203.0.113.1"), Port: types.Int64Value(22), Username: types.StringValue("root"), SSHKeyID: types.StringValue("k")}
	changed := *state
	changed.Port = types.Int64Value(2222)
	cloud := &HookContext{Data: &ProviderData{IsCloud: true}}

	cases := []struct {
		name  string
		hc    *HookContext
		plan  *ServerModel
		state *ServerModel
		want  string
	}{
		{"self-hosted change", &HookContext{Data: &ProviderData{}}, &changed, state, ""},
		{"cloud same connection", cloud, state, state, ""},
		{"cloud connection change", cloud, &changed, state, "connection"},
		{"cloud destroy", cloud, nil, state, "Cannot destroy"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp := &resource.ModifyPlanResponse{}
			serverHooks{}.ModifyPlan(context.Background(), tc.hc, tc.plan, tc.state, tc.plan, resp)
			assertDiag(t, resp.Diagnostics, tc.want)
		})
	}
}

func assertDiag(t *testing.T, diags diag.Diagnostics, want string) {
	t.Helper()
	if want == "" {
		if diags.HasError() {
			t.Fatalf("unexpected error: %v", diags)
		}
		return
	}
	for _, d := range diags.Errors() {
		if strings.Contains(d.Summary()+" "+d.Detail(), want) {
			return
		}
	}
	t.Fatalf("want an error containing %q, got %v", want, diags)
}
