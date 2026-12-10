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
