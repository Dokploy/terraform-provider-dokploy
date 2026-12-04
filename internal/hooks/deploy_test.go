package hooks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dokploy/terraform-provider-dokploy/internal/client"
)

func init() {
	PollInitial = 5 * time.Millisecond
	PollMax = 10 * time.Millisecond
}

func testClient(t *testing.T, h http.HandlerFunc) *client.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := client.New(client.Config{URL: srv.URL, APIKey: "k", BaseBackoff: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestDeployFallbackPolling(t *testing.T) {
	var deployed atomic.Bool
	var polls atomic.Int32
	old := map[string]any{"deploymentId": "old", "status": "error", "createdAt": "2020-01-01T00:00:00.000Z"}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/application.deploy":
			deployed.Store(true)
			_, _ = w.Write([]byte("true"))
		case "/api/deployment.all":
			items := []any{old}
			if deployed.Load() {
				status := "running"
				if polls.Add(1) > 2 {
					status = "done"
				}
				items = append([]any{map[string]any{"deploymentId": "new", "status": status, "createdAt": time.Now().UTC().Format(time.RFC3339Nano)}}, items...)
			}
			_ = json.NewEncoder(w).Encode(items)
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	res := Deploy(context.Background(), c, DeployRequest{Procedure: "application.deploy", IDField: "applicationId", ID: "a", ListProcedure: "deployment.all", Timeout: 5 * time.Second})
	if res.Err != nil || res.Status != DeployStatusDone || res.DeploymentID != "new" {
		t.Fatalf("%+v", res)
	}
}

func TestDeployWithDeploymentID(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/deployment.all":
			_, _ = w.Write([]byte("[]"))
		case "/api/compose.deploy":
			_, _ = w.Write([]byte(`{"deploymentId":"d1"}`))
		case "/api/deployment.one":
			if r.URL.Query().Get("deploymentId") != "d1" {
				t.Errorf("wrong id %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"deploymentId":"d1","status":"error","errorMessage":"build failed"}`))
		}
	})
	res := Deploy(context.Background(), c, DeployRequest{Procedure: "compose.deploy", IDField: "composeId", ID: "c", ListProcedure: "deployment.allByCompose", Timeout: time.Second})
	if res.Status != DeployStatusError || res.Err == nil {
		t.Fatalf("%+v", res)
	}
}

func TestDeployTimeout(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/deployment.all" {
			_, _ = w.Write([]byte(`[{"deploymentId":"x","status":"running","createdAt":"` + time.Now().UTC().Format(time.RFC3339Nano) + `"}]`))
			return
		}
		_, _ = w.Write([]byte("true"))
	})
	res := Deploy(context.Background(), c, DeployRequest{Procedure: "application.deploy", IDField: "applicationId", ID: "a", ListProcedure: "deployment.all", Timeout: 50 * time.Millisecond})
	if res.Status != DeployStatusTimeout || res.Err == nil {
		t.Fatalf("%+v", res)
	}
}

func TestDeploySynchronous(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/postgres.deploy" {
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	res := Deploy(context.Background(), c, DeployRequest{Procedure: "postgres.deploy", IDField: "postgresId", ID: "p", Synchronous: true})
	if res.Status != DeployStatusDone || res.Err != nil {
		t.Fatalf("%+v", res)
	}
}
