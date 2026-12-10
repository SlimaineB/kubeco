package api

import (
	"testing"
	"time"

	"github.com/slim/kubeco/internal/model"
)

func TestComputeRealizedSavingsRightsize(t *testing.T) {
	audits := []model.ActionAudit{
		{
			ID: "rightsize-1", Timestamp: time.Unix(100, 0), Action: "rightsize", Status: "success", Cluster: "k3s",
			Workload: "api", Before: `[{"name":"app","cpuRequest":2,"ramRequestBytes":2000}]`,
			After: `[{"name":"app","cpuRequest":0.5,"ramRequestBytes":500}]`,
		},
		{
			ID: "scale-1", Timestamp: time.Unix(90, 0), Action: "scale", Status: "success", Cluster: "k3s",
			Workload: "api", Before: `{"replicas":2}`, After: `{"replicas":0}`,
		},
		{
			ID: "failed-1", Timestamp: time.Unix(80, 0), Action: "rightsize", Status: "error", Cluster: "k3s",
			Workload: "api", Before: `[]`, After: `[]`,
		},
	}
	prices := map[string]realizedPrice{"k3s": {CPU: 1, RAM: 0.001}}
	items := computeRealizedSavings(audits, prices, realizedPrice{}, 100, time.Unix(200, 0))
	if len(items) != 3 {
		t.Fatalf("got %d items, want 3", len(items))
	}
	rightsize := items[0]
	if !rightsize.Estimated {
		t.Fatalf("rightsize not estimated: %+v", rightsize)
	}
	if rightsize.CPUSavedCores != 1.5 || rightsize.RAMSavedBytes != 1500 {
		t.Fatalf("unexpected deltas: cpu=%v ram=%v", rightsize.CPUSavedCores, rightsize.RAMSavedBytes)
	}
	if rightsize.MonthlySavings != 300 {
		t.Fatalf("monthly savings = %v, want 300", rightsize.MonthlySavings)
	}
	if rightsize.RealizedSavings != 0.08 {
		t.Fatalf("realized savings = %v, want 0.08", rightsize.RealizedSavings)
	}
	if items[1].Estimated || items[1].Reason == "" {
		t.Fatalf("scale item should be unestimated with a reason: %+v", items[1])
	}
	if items[2].Estimated || items[2].Reason == "" {
		t.Fatalf("failed item should be unestimated with a reason: %+v", items[2])
	}
}

func TestComputeRealizedSavingsFallsBackToGlobalPrice(t *testing.T) {
	audits := []model.ActionAudit{{
		ID: "rightsize-1", Action: "rightsize", Status: "success", Cluster: "other",
		Before: `[{"cpuRequest":1,"ramRequestBytes":100}]`, After: `[{"cpuRequest":1,"ramRequestBytes":100}]`,
	}}
	items := computeRealizedSavings(audits, map[string]realizedPrice{}, realizedPrice{CPU: 2, RAM: 0.5}, 10, time.Unix(200, 0))
	if !items[0].Estimated {
		t.Fatalf("expected global price fallback: %+v", items[0])
	}
	if items[0].MonthlySavings != 0 {
		t.Fatalf("monthly savings = %v, want 0", items[0].MonthlySavings)
	}
}

func TestComputeRealizedSavingsScaleSnapshots(t *testing.T) {
	audits := []model.ActionAudit{
		{
			ID: "down", Timestamp: time.Unix(0, 0), Action: "scale", Actor: "scheduler", Status: "success", Cluster: "k3s",
			Before: `{"replicas":2,"cpuRequest":2,"ramRequestBytes":2000}`,
			After:  `{"replicas":0,"cpuRequest":0,"ramRequestBytes":0}`,
		},
		{
			ID: "up", Timestamp: time.Unix(3600, 0), Action: "scale", Actor: "scheduler", Status: "success", Cluster: "k3s",
			Before: `{"replicas":0,"cpuRequest":0,"ramRequestBytes":0}`,
			After:  `{"replicas":2,"cpuRequest":2,"ramRequestBytes":2000}`,
		},
	}
	items := computeRealizedSavings(audits, map[string]realizedPrice{"k3s": {CPU: 1, RAM: 0.001}}, realizedPrice{}, 100, time.Unix(7200, 0))
	if len(items) != 2 {
		t.Fatalf("got %d items, want 2", len(items))
	}
	if !items[0].Estimated || items[0].MonthlySavings != 400 || items[0].RealizedSavings != 4 {
		t.Fatalf("unexpected scale-down item: %+v", items[0])
	}
	if !items[1].Estimated || items[1].MonthlySavings != -400 || items[1].RealizedSavings != -4 {
		t.Fatalf("unexpected scale-up item: %+v", items[1])
	}
}

func TestComputeRealizedSavingsRightsizeSnapshotUsesReplicas(t *testing.T) {
	audits := []model.ActionAudit{{
		ID: "rightsize", Action: "rightsize", Status: "success", Cluster: "k3s",
		Before: `{"replicas":3,"containers":[{"cpuRequest":1,"ramRequestBytes":100}]}`,
		After:  `{"replicas":3,"containers":[{"cpuRequest":0.5,"ramRequestBytes":50}]}`,
	}}
	items := computeRealizedSavings(audits, map[string]realizedPrice{"k3s": {CPU: 1, RAM: 0}}, realizedPrice{}, 100, time.Unix(3600, 0))
	if !items[0].Estimated {
		t.Fatalf("expected estimate: %+v", items[0])
	}
	if items[0].CPUSavedCores != 1.5 || items[0].MonthlySavings != 150 {
		t.Fatalf("unexpected replica-aware deltas: %+v", items[0])
	}
}
