package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/volumes"
)

func TestEnrichPVUsage(t *testing.T) {
	pvs := []model.PVAsset{
		{Cluster: "prod", ClaimName: "data", ClaimNamespace: "apps", CapacityBytes: 100},
		{Cluster: "prod", ClaimName: "logs", Namespace: "ops"},
		{Cluster: "prod", ClaimName: "missing", ClaimNamespace: "apps", CapacityBytes: 10},
	}
	usage := map[volumes.Key]volumes.Usage{
		{Cluster: "prod", Namespace: "apps", Claim: "data"}: {UsedBytes: 60, AvailableBytes: 40, CapacityBytes: 100},
		{Cluster: "prod", Namespace: "ops", Claim: "logs"}:  {UsedBytes: 20, AvailableBytes: 30, CapacityBytes: 50},
	}
	matched, used, capacity := enrichPVUsage(pvs, usage)
	if matched != 2 || used != 80 || capacity != 150 {
		t.Fatalf("totals = %d %v %v", matched, used, capacity)
	}
	if !pvs[0].UsageAvailable || pvs[0].UsageRatio != 0.6 || pvs[0].UsedBytes != 60 {
		t.Fatalf("data not enriched: %+v", pvs[0])
	}
	if pvs[1].CapacityBytes != 50 || pvs[1].UsageRatio != 0.4 {
		t.Fatalf("logs not enriched: %+v", pvs[1])
	}
	if pvs[2].UsageAvailable {
		t.Fatalf("missing claim marked available: %+v", pvs[2])
	}
}

func TestVolumeUsageQueriesPrometheus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
			return
		}
		query := r.Form.Get("query")
		if !strings.Contains(query, `cluster="prod"`) {
			t.Errorf("query missing cluster label: %s", query)
		}
		value := "60"
		switch {
		case strings.Contains(query, "kubelet_volume_stats_capacity_bytes"):
			value = "100"
		case strings.Contains(query, "kubelet_volume_stats_available_bytes"):
			value = "40"
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"apps","persistentvolumeclaim":"data"},"value":[1733800000,%q]}]}}`, value)
	}))
	defer srv.Close()

	server := &Server{clusters: []config.ClusterConfig{{
		Name:                   "prod",
		ClusterID:              "prod",
		PrometheusURL:          srv.URL,
		PrometheusClusterLabel: "cluster",
	}}}
	usage, warnings := server.volumeUsage(context.Background(), nil)
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}
	item, ok := usage[volumes.Key{Cluster: "prod", Namespace: "apps", Claim: "data"}]
	if !ok {
		t.Fatalf("missing usage key: %+v", usage)
	}
	if item.UsedBytes != 60 || item.CapacityBytes != 100 || item.AvailableBytes != 40 {
		t.Fatalf("unexpected usage: %+v", item)
	}
}
