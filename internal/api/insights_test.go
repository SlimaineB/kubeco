package api

import (
	"testing"

	"github.com/slim/kubeco/internal/model"
)

func TestComputeSavingsRowsKeepsBelowMinimum(t *testing.T) {
	rows := []model.CostBucket{{
		Groups:              map[string]string{"cluster": "k3s", "namespace": "app", "workload": "web", "workload_kind": "deployment"},
		CPURequestHours:     1,
		CPUUsageHours:       0.1,
		RAMRequestByteHours: 100,
		RAMUsageByteHours:   10,
		CPUCost:             1,
		RAMCost:             1,
		TotalCost:           2,
	}}
	settings := model.SavingsSettings{
		TargetHeadroomPercent:      20,
		DeadbandPercent:            10,
		AbandonedCPUThresholdCores: 0.001,
		AbandonedRAMThresholdBytes: 1,
		MinMonthlySavings:          1000,
	}
	got := computeSavingsRows(rows, settings, 1, 1)
	if len(got) != 1 {
		t.Fatalf("computeSavingsRows returned %d rows, want 1", len(got))
	}
	if got[0].Recommendation.MonthlySavings >= settings.MinMonthlySavings {
		t.Fatalf("expected below-minimum savings, got %v", got[0].Recommendation.MonthlySavings)
	}
}
