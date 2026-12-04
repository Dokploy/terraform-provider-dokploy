package resources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

// A rotation that cannot run keeps the old _wo_version, so the next plan
// retries it.
func TestAfterDeployKeepsPendingRotation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/postgres.changePassword" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"message":"No running container found","code":"INTERNAL_SERVER_ERROR"}`))
	}))
	defer srv.Close()
	c, err := client.New(client.Config{URL: srv.URL, APIKey: "k", MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	state := PostgresModel{ID: types.StringValue("p1"), DatabasePassword: types.StringNull(), DatabasePasswordWOVersion: types.Int64Value(1)}
	plan := state
	plan.DatabasePasswordWOVersion = types.Int64Value(2)
	config := plan
	config.DatabasePasswordWO = types.StringValue("new")

	diags := postgresEngine.afterDeploy(context.Background(), &HookContext{Client: c}, plan.db(), state.db(), config.db())
	if !diags.HasError() {
		t.Fatal("want an error")
	}
	if plan.DatabasePasswordWOVersion.ValueInt64() != 1 {
		t.Fatalf("version = %v, want the state's 1", plan.DatabasePasswordWOVersion)
	}
}
