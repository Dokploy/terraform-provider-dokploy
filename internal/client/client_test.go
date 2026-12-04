package client

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c, err := New(Config{URL: srv.URL, APIKey: "k3y", UserAgent: "terraform-provider-dokploy/test", BaseBackoff: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestMutateHeadersAndBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/project.create" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Values("Content-Type"); len(got) != 1 || got[0] != "application/json" {
			t.Errorf("content-type = %q", got)
		}
		if r.Header.Get("x-api-key") != "k3y" {
			t.Error("missing api key")
		}
		if r.Header.Get("User-Agent") != "terraform-provider-dokploy/test" {
			t.Errorf("user agent = %q", r.Header.Get("User-Agent"))
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"name":"x"}` {
			t.Errorf("body = %s", b)
		}
		_, _ = w.Write([]byte(`{"projectId":"p1"}`))
	})
	var out struct {
		ProjectID string `json:"projectId"`
	}
	if err := c.Mutate(context.Background(), "project.create", map[string]any{"name": "x"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.ProjectID != "p1" {
		t.Fatalf("got %q", out.ProjectID)
	}
}

func TestQueryParamsAndEmptyBody(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("projectId") != "a b" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
		}
		if r.Header.Get("Content-Type") != "" {
			t.Error("GET must not send a content type")
		}
	})
	var out map[string]any
	if err := c.Query(context.Background(), "project.one", map[string]string{"projectId": "a b"}, &out); err != nil {
		t.Fatal(err)
	}
}

func TestRetryHonorsRetryAfter(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) < 3 {
			w.Header().Set("X-Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte(`true`))
	})
	var ok bool
	if err := c.Mutate(context.Background(), "project.remove", nil, &ok); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || !ok {
		t.Fatalf("calls=%d ok=%v", calls.Load(), ok)
	}
}

func TestRetryGivesUp(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	err := c.Query(context.Background(), "project.all", nil, nil)
	if StatusCode(err) != http.StatusServiceUnavailable || calls.Load() != DefaultMaxAttempts {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestMutationNotRetriedOn5xx(t *testing.T) {
	var calls atomic.Int32
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	err := c.Mutate(context.Background(), "project.create", map[string]any{"name": "x"}, nil)
	if StatusCode(err) != http.StatusBadGateway || calls.Load() != 1 {
		t.Fatalf("err=%v calls=%d", err, calls.Load())
	}
}

func TestNoClientWideTimeout(t *testing.T) {
	c, err := New(Config{URL: "http://localhost", APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if c.http.Timeout != 0 {
		t.Fatalf("client-wide timeout %v would cut deploys shorter than deploy_timeout", c.http.Timeout)
	}
}

func TestErrorDecodingAndNotFound(t *testing.T) {
	cases := []struct {
		status   int
		body     string
		notFound bool
		contains string
	}{
		{404, `{"message":"Project not found","code":"NOT_FOUND","data":{"code":"NOT_FOUND","httpStatus":404}}`, true, "Project not found"},
		{400, `{"message":"Server not found","code":"BAD_REQUEST","data":{"httpStatus":400}}`, false, "Server not found"},
		{400, `{"message":"[{\"path\":[\"name\"],\"message\":\"Required\"}]","code":"BAD_REQUEST","data":{"httpStatus":400}}`, false, "name: Required"},
		{401, `{"message":"You are not authorized","code":"UNAUTHORIZED","data":{"httpStatus":401}}`, false, "not authorized"},
		{500, `oops`, false, "oops"},
	}
	for _, tc := range cases {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})
		err := c.Query(context.Background(), "x.one", nil, nil)
		if err == nil || IsNotFound(err) != tc.notFound || !strings.Contains(err.Error(), tc.contains) {
			t.Errorf("status %d: err=%v notFound=%v", tc.status, err, IsNotFound(err))
		}
	}
}

func TestOldPortNotFound(t *testing.T) {
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"Port not found","code":"BAD_REQUEST","data":{"httpStatus":400}}`))
	})
	if err := c.Query(context.Background(), "port.one", nil, nil); !IsNotFound(err) {
		t.Fatalf("port.one 400 Port not found should be not found: %v", err)
	}
	if err := c.Query(context.Background(), "domain.one", nil, nil); IsNotFound(err) {
		t.Fatalf("only port.one has the old 400: %v", err)
	}
}

func TestRetryAfterParsing(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	h := http.Header{}
	h.Set("Retry-After", now.Add(10*time.Second).Format(http.TimeFormat))
	if d, ok := RetryAfter(h, now); !ok || d != 10*time.Second {
		t.Fatalf("date form: %v %v", d, ok)
	}
	h = http.Header{}
	h.Set("X-Retry-After", "2")
	if d, ok := RetryAfter(h, now); !ok || d != 2*time.Second {
		t.Fatalf("seconds form: %v %v", d, ok)
	}
}

func TestRateLimiter(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	c, err := New(Config{URL: srv.URL, APIKey: "k", MaxRequestsPerMinute: 600})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for range 70 {
		if err := c.Query(context.Background(), "a.b", nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	// 600/min = 10/s with a burst of 60: the last 10 requests wait ~1s.
	if time.Since(start) < 800*time.Millisecond {
		t.Fatalf("limiter did not throttle: %v", time.Since(start))
	}
}

func TestRedactJSON(t *testing.T) {
	got := RedactJSON([]byte(`{"name":"a","databasePassword":"p","env":"A=1","encryptionKey":"e","previewEnv":"P=1","content":"c","nested":[{"accessKey":"x","sshKeyId":"k"}]}`))
	for _, leak := range []string{`"p"`, "A=1", `"x"`, `"e"`, "P=1", `"c"`} {
		if strings.Contains(got, leak) {
			t.Errorf("leaked %s in %s", leak, got)
		}
	}
	if !strings.Contains(got, `"sshKeyId":"k"`) || !strings.Contains(got, `"name":"a"`) {
		t.Errorf("over-redacted: %s", got)
	}
}
