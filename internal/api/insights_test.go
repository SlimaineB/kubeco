package api

import (
	"math"
	"testing"

	"github.com/slim/kubeco/internal/model"
)

func TestComputeSavingsRowsUsesCoverageHours(t *testing.T) {
	rows := []model.CostBucket{{
		Groups:              map[string]string{"cluster": "k3s", "namespace": "app", "workload": "web", "workload_kind": "deployment"},
		CoverageHours:       2,
		CPURequestHours:     2,
		CPUUsageHours:       1,
		RAMRequestByteHours: 2e9,
		RAMUsageByteHours:   1e9,
		CPUCost:             2,
		RAMCost:             2,
		TotalCost:           4,
	}}
	settings := model.SavingsSettings{
		TargetHeadroomPercent:      0,
		DeadbandPercent:            0,
		AbandonedCPUThresholdCores: 0.0001,
		AbandonedRAMThresholdBytes: 1,
	}
	got := computeSavingsRows(rows, settings, 168, 720)
	if len(got) != 1 {
		t.Fatalf("computeSavingsRows returned %d rows, want 1", len(got))
	}
	if got[0].CurrentCPUCores != 1 {
		t.Fatalf("current CPU = %v, want 1 (request hours / coverage)", got[0].CurrentCPUCores)
	}
	if got[0].Recommendation.UsageCPUCores != 0.5 {
		t.Fatalf("usage CPU = %v, want 0.5", got[0].Recommendation.UsageCPUCores)
	}
	if got[0].Recommendation.MonthlySavings != 720 {
		t.Fatalf("monthly savings = %v, want 720", got[0].Recommendation.MonthlySavings)
	}
}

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

func TestComputeOverallEfficiencyReconcilesWaste(t *testing.T) {
	totalSpend := 5.55628
	nonStorageWaste := 5.402100382328148
	got := computeOverallEfficiency(totalSpend, nonStorageWaste)
	if math.Abs((1-got)*totalSpend-nonStorageWaste) > 1e-9 {
		t.Fatalf("efficiency %v does not reconcile with waste: got %v, want %v", got, (1-got)*totalSpend, nonStorageWaste)
	}
	if got < 0 || got > 1 {
		t.Fatalf("efficiency out of range: %v", got)
	}
}

func TestComputeOverallEfficiencyClamps(t *testing.T) {
	if got := computeOverallEfficiency(0, 1); got != 0 {
		t.Fatalf("zero spend efficiency = %v, want 0", got)
	}
	if got := computeOverallEfficiency(1, 2); got != 0 {
		t.Fatalf("over-waste efficiency = %v, want 0", got)
	}
	if got := computeOverallEfficiency(1, -1); got != 1 {
		t.Fatalf("negative waste efficiency = %v, want 1", got)
	}
}
