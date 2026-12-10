package api

import (
	"net/url"
	"testing"

	"github.com/slim/kubeco/internal/config"
)

func TestCompareTargets(t *testing.T) {
	base := krrWorkloadView{
		KRRCPUAvailable: true,
		KRRRAMAvailable: true,
		KRRCPUCores:     1,
		KRRRAMBytes:     100,
	}
	comp := savingsComputation{OpenCostTargetCPU: 1, OpenCostTargetRAM: 100}
	if got := compareTargets(base, comp); got != "agree" {
		t.Fatalf("agree = %q", got)
	}
	base.KRRCPUCores = 0.5
	if got := compareTargets(base, comp); got != "krr-lower" {
		t.Fatalf("krr-lower = %q", got)
	}
	base.KRRCPUCores = 2
	if got := compareTargets(base, comp); got != "opencost-lower" {
		t.Fatalf("opencost-lower = %q", got)
	}
	base.KRRCPUCores = 0.5
	base.KRRRAMBytes = 200
	if got := compareTargets(base, comp); got != "mixed" {
		t.Fatalf("mixed = %q", got)
	}
}

func TestKRRParams(t *testing.T) {
	values := url.Values{"cpu_percentile": {"99.5"}, "points_required": {"250"}}
	if got := floatParam(values, "cpu_percentile", 95, 1, 100); got != 99.5 {
		t.Fatalf("floatParam = %v", got)
	}
	if got := intParam(values, "points_required", 100, 1, 1000); got != 250 {
		t.Fatalf("intParam = %v", got)
	}
	if got := floatParam(values, "cpu_percentile", 95, 1, 99); got != 95 {
		t.Fatalf("out of range floatParam = %v", got)
	}
}

func TestKRClusters(t *testing.T) {
	s := &Server{clusters: []config.ClusterConfig{
		{Name: "k3s", ClusterID: "k3s", PrometheusURL: "http://prom"},
		{Name: "cloud", ClusterID: "prod", PrometheusURL: "http://prom2"},
		{Name: "disabled"},
	}}
	if got := s.krrClusters(nil); len(got) != 2 {
		t.Fatalf("all lanes = %d", len(got))
	}
	if got := s.krrClusters([]string{"prod"}); len(got) != 1 || got[0].Name != "cloud" {
		t.Fatalf("filtered lanes = %+v", got)
	}
}
