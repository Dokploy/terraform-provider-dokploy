package hooks

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConnectionURL(t *testing.T) {
	base := ConnectionParams{User: "shop", Password: "s3cret", Host: "shop-db-abc123", Database: "shop"}
	with := func(engine string, port int64, rs bool) ConnectionParams {
		p := base
		p.Engine, p.Port, p.ReplicaSets = engine, port, rs
		return p
	}
	cases := []struct {
		name string
		in   ConnectionParams
		want string
	}{
		{"postgres", with("postgres", 5432, false), "postgresql://shop:s3cret@shop-db-abc123:5432/shop"},
		{"mysql", with("mysql", 3306, false), "mysql://shop:s3cret@shop-db-abc123:3306/shop"},
		{"mariadb", with("mariadb", 3306, false), "mariadb://shop:s3cret@shop-db-abc123:3306/shop"},
		{"mongo", with("mongo", 27017, false), "mongodb://shop:s3cret@shop-db-abc123:27017/?authSource=admin&directConnection=true"},
		{"mongo replica set", with("mongo", 27017, true), "mongodb://shop:s3cret@shop-db-abc123:27017/?authSource=admin"},
		{"redis", with("redis", 6379, false), "redis://default:s3cret@shop-db-abc123:6379"},
		{"unknown engine", with("libsql", 8080, false), ""},
	}
	for _, c := range cases {
		if got := ConnectionURL(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestConnectionURLEncodesCredentials(t *testing.T) {
	// Every character DATABASE_PASSWORD_REGEX allows besides alphanumerics.
	password := "a@b#c%d^e&f*g(h)i_j+k-l=m[n]o{p}q|r;s:t,u.v<w>x?y~z`"
	got := ConnectionURL(ConnectionParams{Engine: "postgres", User: "us:er", Password: password, Host: "h", Port: 5432, Database: "db"})
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parse %q: %v", got, err)
	}
	pw, _ := u.User.Password()
	if u.User.Username() != "us:er" || pw != password || u.Host != "h:5432" || u.Path != "/db" {
		t.Fatalf("round trip failed: %q -> user %q, password %q, host %q, path %q", got, u.User.Username(), pw, u.Host, u.Path)
	}
}

func TestPercentEncode(t *testing.T) {
	if got := PercentEncode("aZ09-._~ @/%"); got != "aZ09-._~%20%40%2F%25" {
		t.Fatalf("got %q", got)
	}
}

func TestPostgresMajor(t *testing.T) {
	cases := []struct {
		image string
		major int
		ok    bool
	}{
		{"postgres:18.1", 18, true},
		{"postgres:16", 16, true},
		{"postgres:17-alpine", 17, true},
		{"docker.io/library/postgres:15.4", 15, true},
		{"postgres:latest", 0, false},
		{"postgres", 0, false},
		{"postgis/postgis:16-3.4", 0, false},
	}
	for _, c := range cases {
		major, ok := PostgresMajor(c.image)
		if major != c.major || ok != c.ok {
			t.Errorf("%s: got (%d, %v), want (%d, %v)", c.image, major, ok, c.major, c.ok)
		}
	}
}

func TestIsConvergenceTimeout(t *testing.T) {
	if !IsConvergenceTimeout(errString("Error on deploy postgresServiceConvergenceError: Service x did not converge within 45000ms")) {
		t.Fatal("convergence error not detected")
	}
	if IsConvergenceTimeout(errString("pull access denied")) || IsConvergenceTimeout(nil) {
		t.Fatal("false positive")
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func dbDeploy(engine, id string, timeout time.Duration) DeployRequest {
	return DeployRequest{Procedure: engine + ".deploy", IDField: engine + "Id", ID: id, Synchronous: true,
		WaitForContainer: true, ReadProcedure: engine + ".one", Timeout: timeout}
}

func TestDeployDatabaseLateConvergence(t *testing.T) {
	var polls atomic.Int32
	var marked atomic.Bool
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/mongo.one":
			_, _ = w.Write([]byte(`{"appName":"db-abc123","serverId":null,"dockerImage":"mongo:7","applicationStatus":"done"}`))
		case "/api/mongo.deploy":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"Error on deploy mongoError: Service db-abc123 did not converge within 45000ms: 0/1 tasks running (last state: new)","code":"INTERNAL_SERVER_ERROR"}`))
		case "/api/docker.getContainersByAppNameMatch":
			if r.URL.Query().Get("appName") != "db-abc123" {
				t.Errorf("wrong query %s", r.URL.RawQuery)
			}
			// The first listing happens before the deploy: the old task's
			// container runs and must not count.
			n := polls.Add(1)
			items := `{"containerId":"old","name":"db-abc123.1.old","state":"running"},{"containerId":"o","name":"db-abc123-other.1.x","state":"running"}`
			switch {
			case n > 3:
				items += `,{"containerId":"new","name":"db-abc123.1.y","state":"running"}`
			case n > 1:
				items += `,{"containerId":"new","name":"db-abc123.1.y","state":"created"}`
			}
			_, _ = w.Write([]byte("[" + items + "]"))
		case "/api/docker.getConfig":
			_, _ = w.Write([]byte(inspect("mongo:7@sha256:abc")))
		case "/api/mongo.changeStatus":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			marked.Store(body["mongoId"] == "m1" && body["applicationStatus"] == "done")
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	res := Deploy(context.Background(), c, dbDeploy("mongo", "m1", 5*time.Second))
	// Accepted on the second poll that sees the new container running.
	if res.Err != nil || res.Status != DeployStatusDone || !marked.Load() || polls.Load() != 5 {
		t.Fatalf("%+v marked=%v polls=%d", res, marked.Load(), polls.Load())
	}
}

func TestDeployDatabaseOldContainerOnly(t *testing.T) {
	var marked atomic.Bool
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/postgres.one":
			_, _ = w.Write([]byte(`{"appName":"db","serverId":null}`))
		case "/api/postgres.deploy":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"Service db did not converge within 45000ms: 0/1 tasks running (last state: rejected)","code":"INTERNAL_SERVER_ERROR"}`))
		case "/api/docker.getContainersByAppNameMatch":
			_, _ = w.Write([]byte(`[{"containerId":"old","name":"db.1.old","state":"running"}]`))
		case "/api/postgres.changeStatus":
			marked.Store(true)
		}
	})
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 50*time.Millisecond))
	if res.Status != DeployStatusTimeout || res.Err == nil || marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseFailure(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/redis.one":
			_, _ = w.Write([]byte(`{"appName":"db","serverId":null}`))
		case "/api/docker.getContainersByAppNameMatch":
			_, _ = w.Write([]byte(`[]`))
		case "/api/redis.deploy":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"Error on deploy redis: pull access denied","code":"INTERNAL_SERVER_ERROR"}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	})
	res := Deploy(context.Background(), c, dbDeploy("redis", "r1", time.Second))
	if res.Status != DeployStatusError || res.Err == nil {
		t.Fatalf("%+v", res)
	}
}

func TestDeployDatabaseNeverRuns(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/postgres.one":
			_, _ = w.Write([]byte(`{"appName":"db","serverId":null}`))
		case "/api/postgres.deploy":
			_, _ = w.Write([]byte(`{}`))
		case "/api/docker.getContainersByAppNameMatch":
			_, _ = w.Write([]byte(`[]`))
		}
	})
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 50*time.Millisecond))
	if res.Status != DeployStatusTimeout || res.Err == nil {
		t.Fatalf("%+v", res)
	}
}

func inspect(image string) string {
	b, _ := json.Marshal(map[string]any{"Config": map[string]any{"Image": image}, "State": map[string]any{"Running": true}})
	return string(b)
}

// dbServer simulates a deploy that "converged" late with the given
// containers listed after the deploy and their inspect output.
func dbServer(t *testing.T, before string, after func(n int32) string, getConfig func(id string) (int, string), marked *atomic.Bool) http.HandlerFunc {
	var lists atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/postgres.one":
			_, _ = w.Write([]byte(`{"appName":"db","serverId":null,"dockerImage":"postgres:18","applicationStatus":"done"}`))
		case "/api/postgres.deploy":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"Service db did not converge within 45000ms","code":"INTERNAL_SERVER_ERROR"}`))
		case "/api/docker.getContainersByAppNameMatch":
			if n := lists.Add(1); n == 1 {
				if before == "error" {
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"message":"boom","code":"INTERNAL_SERVER_ERROR"}`))
					return
				}
				_, _ = w.Write([]byte(before))
			} else {
				_, _ = w.Write([]byte(after(n)))
			}
		case "/api/docker.getConfig":
			code, body := getConfig(r.URL.Query().Get("input"))
			w.WriteHeader(code)
			_, _ = w.Write([]byte(body))
		case "/api/postgres.changeStatus":
			marked.Store(true)
			_, _ = w.Write([]byte(`{}`))
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
	}
}

const oldOnly = `[{"containerId":"old","name":"db.1.old","state":"running"}]`
const oldAndNew = `[{"containerId":"old","name":"db.1.old","state":"exited"},{"containerId":"new","name":"db.1.new","state":"running"}]`

func TestDeployDatabaseRollbackToOldImage(t *testing.T) {
	var marked atomic.Bool
	c := testClient(t, dbServer(t, oldOnly, func(int32) string { return oldAndNew },
		func(string) (int, string) { return 200, inspect("postgres:17@sha256:abc") }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 300*time.Millisecond))
	if res.Status != DeployStatusTimeout || marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseCrashLoop(t *testing.T) {
	var marked atomic.Bool
	// Each running container dies before the next poll and swarm starts another.
	after := func(n int32) string {
		return fmt.Sprintf(`[{"containerId":"c%d","name":"db.1.c%d","state":"running"}]`, n, n)
	}
	c := testClient(t, dbServer(t, oldOnly, after,
		func(string) (int, string) { return 200, inspect("postgres:18") }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 300*time.Millisecond))
	if res.Status != DeployStatusTimeout || marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseUntrustedEmptyListing(t *testing.T) {
	var marked atomic.Bool
	// The pre-deploy listing failed (Dokploy answers []), so the old
	// container looks new; its uptime gives it away.
	after := func(int32) string {
		return `[{"containerId":"old","name":"db.1.old","state":"running","status":"Up 2 hours"}]`
	}
	c := testClient(t, dbServer(t, `[]`, after,
		func(string) (int, string) { return 200, inspect("postgres:18") }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 300*time.Millisecond))
	if res.Status != DeployStatusTimeout || marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseUntrustedListingWithoutDockerPermission(t *testing.T) {
	var marked atomic.Bool
	// A previous deploy failed and left no containers; the key cannot
	// inspect, so uptime and stability decide.
	after := func(int32) string {
		return `[{"containerId":"new","name":"db.1.new","state":"running","status":"Up 3 seconds (health: starting)"}]`
	}
	c := testClient(t, dbServer(t, `[]`, after,
		func(string) (int, string) { return 403, `{"message":"Permission denied","code":"FORBIDDEN"}` }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 5*time.Second))
	if res.Status != DeployStatusDone || !marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseUntrustedListingError(t *testing.T) {
	var marked atomic.Bool
	after := func(int32) string {
		return `[{"containerId":"old","name":"db.1.old","state":"running","status":"Up 2 hours"},{"containerId":"new","name":"db.1.new","state":"running","status":"Up 2 seconds"}]`
	}
	var inspected []string
	var mu sync.Mutex
	getConfig := func(id string) (int, string) {
		mu.Lock()
		inspected = append(inspected, id)
		mu.Unlock()
		return 200, inspect("postgres:18")
	}
	c := testClient(t, dbServer(t, "error", after, getConfig, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 5*time.Second))
	mu.Lock()
	defer mu.Unlock()
	for _, q := range inspected {
		if strings.Contains(q, `"old"`) {
			t.Fatalf("inspected the old container: %s", q)
		}
	}
	if res.Status != DeployStatusDone || !marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseUntrustedListingImageChecked(t *testing.T) {
	var marked atomic.Bool
	after := func(int32) string {
		return `[{"containerId":"new","name":"db.1.new","state":"running","status":"Up Less than a second"}]`
	}
	c := testClient(t, dbServer(t, `[]`, after,
		func(string) (int, string) { return 200, inspect("docker.io/library/postgres:18@sha256:abc") }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 5*time.Second))
	if res.Status != DeployStatusDone || !marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseUnparseableStatusRetried(t *testing.T) {
	var marked atomic.Bool
	after := func(n int32) string {
		status := "Up 2 seconds"
		if n == 2 {
			status = "Up for a while"
		}
		return `[{"containerId":"new","name":"db.1.new","state":"running","status":"` + status + `"}]`
	}
	c := testClient(t, dbServer(t, `[]`, after,
		func(string) (int, string) { return 200, inspect("postgres:18") }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 5*time.Second))
	if res.Status != DeployStatusDone || !marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestUpFor(t *testing.T) {
	cases := []struct {
		status string
		want   time.Duration
		ok     bool
	}{
		{"Up Less than a second", 0, true},
		{"Up 1 second", time.Second, true},
		{"Up 42 seconds (healthy)", 42 * time.Second, true},
		{"Up About a minute", time.Minute, true},
		{"Up 3 minutes (unhealthy)", 3 * time.Minute, true},
		{"Up About an hour", time.Hour, true},
		{"Up 5 hours", 4*time.Hour + 30*time.Minute, true},
		{"Up 2 hours", 90 * time.Minute, true},
		{"Up 5 seconds (Paused)", 5 * time.Second, true},
		{"Up 3 seconds (health: starting)", 3 * time.Second, true},
		{"Up 3 days", 72 * time.Hour, true},
		{"Up 2 weeks", 14 * 24 * time.Hour, true},
		{"Exited (1) 2 seconds ago", 0, false},
		{"Restarting (1) 2 seconds ago", 0, false},
		{"Created", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := upFor(c.status)
		if got != c.want || ok != c.ok {
			t.Errorf("%q: got (%s, %v)", c.status, got, ok)
		}
	}
}

func TestDeployDatabaseInspectUnavailable(t *testing.T) {
	var marked atomic.Bool
	var answered atomic.Bool
	// docker inspect failing on the server yields null; the next poll answers.
	getConfig := func(string) (int, string) {
		if answered.Swap(true) {
			return 200, inspect("postgres:18")
		}
		return 200, `null`
	}
	c := testClient(t, dbServer(t, oldOnly, func(int32) string { return oldAndNew }, getConfig, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 5*time.Second))
	if res.Status != DeployStatusDone || !marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestDeployDatabaseWithoutDockerPermission(t *testing.T) {
	var marked atomic.Bool
	c := testClient(t, dbServer(t, oldOnly, func(int32) string { return oldAndNew },
		func(string) (int, string) { return 403, `{"message":"Permission denied","code":"FORBIDDEN"}` }, &marked))
	res := Deploy(context.Background(), c, dbDeploy("postgres", "p1", 5*time.Second))
	if res.Status != DeployStatusDone || !marked.Load() {
		t.Fatalf("%+v marked=%v", res, marked.Load())
	}
}

func TestSameImage(t *testing.T) {
	cases := []struct {
		running, planned string
		want             bool
	}{
		{"postgres:18@sha256:abc", "postgres:18", true},
		{"docker.io/library/postgres:18", "postgres:18", true},
		{"postgres@sha256:abc", "postgres", true},
		{"postgres:latest", "postgres", true},
		{"ghcr.io/org/pg:1", "ghcr.io/org/pg:1", true},
		{"localhost:5000/pg", "localhost:5000/pg:latest", true},
		{"postgres:17", "postgres:18", false},
		{"bitnami/postgresql:18", "postgres:18", false},
	}
	for _, c := range cases {
		if got := sameImage(c.running, c.planned); got != c.want {
			t.Errorf("%s vs %s: got %v", c.running, c.planned, got)
		}
	}
}
