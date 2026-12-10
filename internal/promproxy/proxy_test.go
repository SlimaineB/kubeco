package promproxy

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/slim/kubeco/internal/config"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestProxyRewritesQueryAndInjectsAuth(t *testing.T) {
	type captured struct {
		path   string
		query  url.Values
		tenant string
		user   string
		pass   string
	}
	got := make(chan captured, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		got <- captured{
			path:   r.URL.Path,
			query:  r.URL.Query(),
			tenant: r.Header.Get("X-Scope-OrgID"),
			user:   user,
			pass:   pass,
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	p, err := New(config.PrometheusProxyConfig{
		Routes: []config.PrometheusProxyRoute{{
			Name:        "team-a",
			PathPrefix:  "/tenant-a",
			UpstreamURL: upstream.URL + "/prometheus",
			Headers:     map[string]string{"X-Scope-OrgID": "team-a"},
			BasicAuth:   config.PrometheusProxyBasicAuth{Username: "user", Password: "secret"},
			MetricAliases: map[string]string{
				"pod_info": "kube_pod_info",
			},
			Timeout: config.Duration(5 * time.Second),
		}},
	}, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, `/tenant-a/api/v1/query?query=pod_info%7Bnamespace%3D%22ns%22%7D&time=1`, nil)
	p.handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusNoContent)
	}
	c := <-got
	if c.path != "/prometheus/api/v1/query" {
		t.Errorf("path = %q", c.path)
	}
	if q := c.query.Get("query"); q != `kube_pod_info{namespace="ns"}` {
		t.Errorf("query = %q", q)
	}
	if c.tenant != "team-a" {
		t.Errorf("tenant = %q", c.tenant)
	}
	if c.user != "user" || c.pass != "secret" {
		t.Errorf("basic auth = %q/%q", c.user, c.pass)
	}
}

func TestProxyRewritesPostFormBody(t *testing.T) {
	got := make(chan url.Values, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		got <- r.PostForm
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	p, err := New(config.PrometheusProxyConfig{
		Routes: []config.PrometheusProxyRoute{{
			PathPrefix:  "/mimir",
			UpstreamURL: upstream.URL,
			MetricAliases: map[string]string{
				"container_memory_allocations_bytes": "container_memory_working_set_bytes",
			},
		}},
	}, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	body := url.Values{
		"query": {`sum(container_memory_allocations_bytes{namespace="ns"})`},
		"time":  {"1700000000"},
	}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/mimir/api/v1/query", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	p.handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	form := <-got
	if q := form.Get("query"); q != `sum(container_memory_working_set_bytes{namespace="ns"})` {
		t.Errorf("query = %q", q)
	}
	if form.Get("time") != "1700000000" {
		t.Errorf("time = %q", form.Get("time"))
	}
}

func TestProxyMatchesLongestPrefix(t *testing.T) {
	newUpstream := func(body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, body)
		}))
	}
	first := newUpstream("first")
	defer first.Close()
	second := newUpstream("second")
	defer second.Close()

	p, err := New(config.PrometheusProxyConfig{
		Routes: []config.PrometheusProxyRoute{
			{Name: "short", PathPrefix: "/tenant", UpstreamURL: first.URL},
			{Name: "long", PathPrefix: "/tenant/prod", UpstreamURL: second.URL},
		},
	}, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	handler := p.handler()

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tenant/prod/api/v1/query", nil))
	if rec.Body.String() != "second" {
		t.Errorf("body = %q, want second", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tenantX/api/v1/query", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestProxyHealthDoesNotHitUpstream(t *testing.T) {
	called := false
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
	}))
	defer upstream.Close()
	p, err := New(config.PrometheusProxyConfig{
		Routes: []config.PrometheusProxyRoute{{PathPrefix: "/", UpstreamURL: upstream.URL}},
	}, testLogger())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, path := range []string{"/healthz", "/readyz", "/metrics"} {
		rec := httptest.NewRecorder()
		p.handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("%s status = %d", path, rec.Code)
		}
	}
	if called {
		t.Error("upstream was called for local endpoint")
	}
}

func TestReadSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "password")
	if err := os.WriteFile(path, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	value, err := readSecret("", path)
	if err != nil {
		t.Fatalf("readSecret: %v", err)
	}
	if value != "from-file" {
		t.Errorf("value = %q", value)
	}
	if value, err := readSecret("inline", ""); err != nil || value != "inline" {
		t.Errorf("inline = %q, %v", value, err)
	}
}

func TestProxyRejectsInvalidAlias(t *testing.T) {
	_, err := New(config.PrometheusProxyConfig{
		Routes: []config.PrometheusProxyRoute{{
			PathPrefix:    "/",
			UpstreamURL:   "http://example.com",
			MetricAliases: map[string]string{"bad name": "ok"},
		}},
	}, testLogger())
	if err == nil {
		t.Fatal("expected error")
	}
}
