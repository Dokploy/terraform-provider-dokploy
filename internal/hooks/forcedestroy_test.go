package hooks

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func TestForceDestroyOrder(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	deleted := map[string]bool{}
	appPolls := 0
	notFound := func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"not found","code":"NOT_FOUND"}`))
	}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		proc := strings.TrimPrefix(r.URL.Path, "/api/")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := r.URL.Query().Get("applicationId") + r.URL.Query().Get("postgresId") + r.URL.Query().Get("backupId") + r.URL.Query().Get("volumeBackupId") + r.URL.Query().Get("domainId")
		for _, k := range []string{"applicationId", "postgresId", "backupId", "volumeBackupId", "domainId"} {
			if v, ok := body[k].(string); ok {
				id = v
			}
		}
		if r.Method == http.MethodPost {
			calls = append(calls, proc+":"+id)
			if strings.HasSuffix(proc, ".cancelDeployment") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"Deployment cancellation only available in cloud version","code":"BAD_REQUEST"}`))
				return
			}
			deleted[id] = true
			_, _ = w.Write([]byte(`true`))
			return
		}
		if deleted[id] {
			notFound(w)
			return
		}
		switch proc {
		case "application.one":
			appPolls++
			status := "running"
			if appPolls > 2 {
				status = "done"
			}
			_, _ = w.Write([]byte(`{"applicationId":"a1","domains":[{"domainId":"d1"}],"deployments":[{"status":"` + status + `"}]}`))
		case "postgres.one":
			_, _ = w.Write([]byte(`{"postgresId":"p1","backups":[{"backupId":"b1"}]}`))
		case "volumeBackups.list":
			if r.URL.Query().Get("volumeBackupType") == "postgres" {
				_, _ = w.Write([]byte(`[{"volumeBackupId":"vb1"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected GET %s", r.URL)
		}
	})
	refs := []ServiceRef{{Kind: "applications", ID: "a1"}, {Kind: "postgres", ID: "p1"}}
	if err := ForceDestroy(context.Background(), c, refs); err != nil {
		t.Fatal(err)
	}
	want := []string{"backup.remove:b1", "volumeBackups.delete:vb1", "domain.delete:d1", "application.cancelDeployment:a1", "application.delete:a1", "postgres.remove:p1"}
	if strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestForceDestroyDetectsSurvivor(t *testing.T) {
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/redis.one":
			_, _ = w.Write([]byte(`{"redisId":"r1"}`))
		case "/api/volumeBackups.list":
			_, _ = w.Write([]byte(`[]`))
		default:
			_, _ = w.Write([]byte(`true`))
		}
	})
	err := ForceDestroy(context.Background(), c, []ServiceRef{{Kind: "redis", ID: "r1", Name: "cache"}})
	if err == nil || !strings.Contains(err.Error(), "still exists") {
		t.Fatalf("err = %v", err)
	}
}
