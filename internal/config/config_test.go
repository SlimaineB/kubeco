package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPrometheusClusterFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := `collector:
  clusters:
    - name: prod
      cluster_id: prod
      opencost_url: http://opencost:9003/
      prometheus_url: http://prometheus:80/
      prometheus_token: secret
      prometheus_tenant: tenant-a
      prometheus_cluster_label: cluster
      prometheus_headers:
        X-Scope-OrgID: tenant-b
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	lane := cfg.Collector.Clusters[0]
	if lane.PrometheusURL != "http://prometheus:80" {
		t.Errorf("PrometheusURL = %q", lane.PrometheusURL)
	}
	if lane.PrometheusToken != "secret" || lane.PrometheusTenant != "tenant-a" || lane.PrometheusClusterLabel != "cluster" {
		t.Errorf("unexpected Prometheus fields: %+v", lane)
	}
	if lane.PrometheusHeaders["X-Scope-OrgID"] != "tenant-b" {
		t.Errorf("headers = %+v", lane.PrometheusHeaders)
	}
}

func TestLoadPrometheusProxy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := `prometheus_proxy:
  addr: ":9099"
  routes:
    - name: team-a
      path_prefix: /tenant-a/
      upstream_url: http://mimir.example/prometheus/
      basic_auth:
        username: user
        password: secret
      headers:
        X-Scope-OrgID: team-a
      metric_aliases:
        pod_info: kube_pod_info
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	proxy := cfg.PrometheusProxy
	if proxy.Addr != ":9099" {
		t.Errorf("addr = %q", proxy.Addr)
	}
	if proxy.MaxBodyBytes != 8<<20 {
		t.Errorf("max_body_bytes = %d", proxy.MaxBodyBytes)
	}
	if len(proxy.Routes) != 1 {
		t.Fatalf("routes = %d", len(proxy.Routes))
	}
	route := proxy.Routes[0]
	if route.PathPrefix != "/tenant-a" {
		t.Errorf("path_prefix = %q", route.PathPrefix)
	}
	if route.UpstreamURL != "http://mimir.example/prometheus" {
		t.Errorf("upstream_url = %q", route.UpstreamURL)
	}
	if route.Headers["X-Scope-OrgID"] != "team-a" {
		t.Errorf("headers = %+v", route.Headers)
	}
	if route.MetricAliases["pod_info"] != "kube_pod_info" {
		t.Errorf("aliases = %+v", route.MetricAliases)
	}
	if route.BasicAuth.Username != "user" || route.BasicAuth.Password != "secret" {
		t.Errorf("basic_auth = %+v", route.BasicAuth)
	}
}
