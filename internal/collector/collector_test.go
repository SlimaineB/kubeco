package collector

import (
	"math"
	"testing"
	"time"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/opencost"
)

func TestNormalizeFallbacks(t *testing.T) {
	w := scrapeWindow{
		start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
	}
	allocs := []opencost.Allocation{{
		Name: "pod-a",
		Properties: opencost.Properties{
			Pod: "pod-a",
		},
		CPUCost: 1,
		RAMCost: 0.5,
	}}
	samples := normalize(allocs, "cluster-x", "USD", w)
	if len(samples) != 1 {
		t.Fatalf("expected 1 sample, got %d", len(samples))
	}
	s := samples[0]
	if s.Cluster != "cluster-x" {
		t.Fatalf("expected cluster fallback, got %q", s.Cluster)
	}
	if s.Namespace != "__unallocated__" {
		t.Fatalf("expected unallocated namespace, got %q", s.Namespace)
	}
	if s.Workload != "pod-a" || s.WorkloadKind != "pod" {
		t.Fatalf("unexpected workload %q/%q", s.Workload, s.WorkloadKind)
	}
	if s.WindowStart != w.start || s.WindowEnd != w.end {
		t.Fatalf("expected fallback window, got %v - %v", s.WindowStart, s.WindowEnd)
	}
	if s.TotalCost != 1.5 {
		t.Fatalf("expected computed total 1.5, got %v", s.TotalCost)
	}
}

func TestNormalizeUsesAllocationWindow(t *testing.T) {
	allocs := []opencost.Allocation{{
		Name:       "ns",
		Properties: opencost.Properties{Cluster: "c", Namespace: "ns"},
		Window: opencost.Window{
			Start: "2026-01-01T00:00:00Z",
			End:   "2026-01-01T01:00:00Z",
		},
		TotalCost: 3,
	}}
	samples := normalize(allocs, "ignored", "EUR", scrapeWindow{})
	if samples[0].Cluster != "c" {
		t.Fatalf("expected allocation cluster, got %q", samples[0].Cluster)
	}
	if samples[0].Currency != "EUR" {
		t.Fatalf("expected currency EUR, got %q", samples[0].Currency)
	}
	if !samples[0].WindowStart.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected window start %v", samples[0].WindowStart)
	}
}

func TestAggregateRollups(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	samples := []model.CostSample{
		{Cluster: "c", Namespace: "ns", Workload: "api", WorkloadKind: "Deployment", WindowStart: start, WindowEnd: end, TotalCost: 1, CPUCost: 0.5},
		{Cluster: "c", Namespace: "ns", Workload: "api", WorkloadKind: "Deployment", WindowStart: start, WindowEnd: end, TotalCost: 2, CPUCost: 1},
		{Cluster: "c", Namespace: "ns", Workload: "worker", WorkloadKind: "Deployment", WindowStart: start, WindowEnd: end, TotalCost: 3},
	}
	rollups := aggregateRollups(samples)
	if len(rollups) != 2 {
		t.Fatalf("expected 2 rollups, got %d", len(rollups))
	}
	var api model.CostSample
	for _, r := range rollups {
		if r.Workload == "api" {
			api = r
		}
	}
	if api.TotalCost != 3 || api.CPUCost != 1.5 {
		t.Fatalf("unexpected aggregated api rollup: %+v", api)
	}
}

func TestNormalizeIdleAndEfficiency(t *testing.T) {
	w := scrapeWindow{
		start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
	}
	allocs := []opencost.Allocation{{
		Name:          "idle",
		Properties:    opencost.Properties{Node: "node-a"},
		CPURequestAvg: 4,
		CPUUsageAvg:   1,
		RAMRequestAvg: 8e9,
		RAMUsageAvg:   2e9,
		CPUCost:       2,
		RAMCost:       2,
		TotalCost:     4,
	}}
	samples := normalize(allocs, "c", "USD", w)
	s := samples[0]
	if !s.IsIdle {
		t.Fatalf("expected idle sample")
	}
	if s.Namespace != "__idle__" || s.Workload != "__idle__" || s.WorkloadKind != "idle" {
		t.Fatalf("unexpected idle identity: %q/%q/%q", s.Namespace, s.Workload, s.WorkloadKind)
	}
	if s.CPURequestHours != 4 || s.CPUUsageHours != 1 {
		t.Fatalf("unexpected cpu hours: req=%v use=%v", s.CPURequestHours, s.CPUUsageHours)
	}
	if s.RAMRequestByteHours != 8e9 || s.RAMUsageByteHours != 2e9 {
		t.Fatalf("unexpected ram hours: req=%v use=%v", s.RAMRequestByteHours, s.RAMUsageByteHours)
	}
	if s.CPUEfficiency != 0.25 || s.RAMEfficiency != 0.25 || s.TotalEfficiency != 0.25 {
		t.Fatalf("unexpected efficiency: %v/%v/%v", s.CPUEfficiency, s.RAMEfficiency, s.TotalEfficiency)
	}
}

func TestNormalizeKeepsZeroUsageWhenPodIsStuck(t *testing.T) {
	w := scrapeWindow{
		start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
	}
	allocs := []opencost.Allocation{{
		Name:          "stuck",
		Properties:    opencost.Properties{Namespace: "ns", Pod: "stuck"},
		CPUHours:      4,
		RAMByteHours:  8e9,
		CPURequestAvg: 4,
		RAMRequestAvg: 8e9,
		CPUCost:       2,
		RAMCost:       2,
		TotalCost:     4,
	}}
	samples := normalize(allocs, "c", "USD", w)
	s := samples[0]
	if s.CPUUsageHours != 0 || s.RAMUsageByteHours != 0 {
		t.Fatalf("zero usage was replaced: cpu=%v ram=%v", s.CPUUsageHours, s.RAMUsageByteHours)
	}
	if s.CPUEfficiency != 0 || s.RAMEfficiency != 0 || s.TotalEfficiency != 0 {
		t.Fatalf("unexpected efficiency for zero usage: %v/%v/%v", s.CPUEfficiency, s.RAMEfficiency, s.TotalEfficiency)
	}
}

func TestNormalizeUnallocatedIdentity(t *testing.T) {
	allocs := []opencost.Allocation{{Name: "unallocated", TotalCost: 1}}
	samples := normalize(allocs, "c", "USD", scrapeWindow{})
	if samples[0].Namespace != "__unallocated__" || samples[0].WorkloadKind != "unallocated" {
		t.Fatalf("unexpected unallocated identity: %+v", samples[0])
	}
}

func TestAggregateNodes(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	samples := []model.CostSample{
		{Cluster: "c", Node: "n1", Pod: "a", WindowStart: start, WindowEnd: end, CPURequestHours: 4, CPUUsageHours: 1, RAMRequestByteHours: 8e9, RAMUsageByteHours: 2e9, CPUCost: 2, RAMCost: 2, TotalCost: 4},
		{Cluster: "c", Node: "n1", Pod: "b", WindowStart: start, WindowEnd: end, CPURequestHours: 2, CPUUsageHours: 1, RAMRequestByteHours: 4e9, RAMUsageByteHours: 2e9, CPUCost: 1, RAMCost: 1, TotalCost: 2},
		{Cluster: "c", Node: "", WindowStart: start, WindowEnd: end, TotalCost: 100},
	}
	nodes := aggregateNodes(samples)
	if len(nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(nodes))
	}
	n := nodes[0]
	if n.Node != "n1" || n.PodCount != 2 {
		t.Fatalf("unexpected node identity/count: %+v", n)
	}
	if n.CPURequestHours != 6 || n.CPUUsageHours != 2 || n.TotalCost != 6 {
		t.Fatalf("unexpected node sums: %+v", n)
	}
	if n.CPUEfficiency != 1.0/3.0 || n.RAMEfficiency != 1.0/3.0 {
		t.Fatalf("unexpected node efficiency: %v/%v", n.CPUEfficiency, n.RAMEfficiency)
	}
}

func TestAggregateLabelRollups(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Hour)
	samples := []model.CostSample{
		{Cluster: "c", Namespace: "ns", Workload: "api", WorkloadKind: "Deployment", Pod: "api-1", WindowStart: start, WindowEnd: end, Labels: map[string]string{"team": "platform", "pod-template-hash": "abc"}, CPURequestHours: 4, CPUUsageHours: 2, TotalCost: 3, CPUCost: 1},
		{Cluster: "c", Namespace: "ns", Workload: "api", WorkloadKind: "Deployment", Pod: "api-2", WindowStart: start, WindowEnd: end, Labels: map[string]string{"team": "platform"}, CPURequestHours: 4, CPUUsageHours: 1, TotalCost: 5, CPUCost: 2},
		{Cluster: "c", Namespace: "ns", Workload: "worker", WorkloadKind: "Deployment", Pod: "w-1", WindowStart: start, WindowEnd: end, Labels: map[string]string{"team": "data"}, TotalCost: 2},
		{Cluster: "c", Namespace: "__idle__", Workload: "__idle__", IsIdle: true, WindowStart: start, WindowEnd: end, Labels: map[string]string{"team": "platform"}, TotalCost: 100},
	}
	c := &Collector{cfg: config.CollectorConfig{ExcludeLabelKeys: []string{"skip-me"}}}
	rollups := c.aggregateLabelRollups(samples)
	if len(rollups) != 2 {
		t.Fatalf("expected 2 label rollups (noisy and idle skipped), got %d: %+v", len(rollups), rollups)
	}
	byTeam := make(map[string]model.LabelRollup, 2)
	for _, r := range rollups {
		byTeam[r.LabelValue] = r
	}
	platform := byTeam["platform"]
	if platform.LabelKey != "team" || platform.TotalCost != 8 || platform.CPUCost != 3 {
		t.Fatalf("unexpected platform rollup: %+v", platform)
	}
	if platform.PodCount != 2 {
		t.Fatalf("expected 2 distinct pods, got %d", platform.PodCount)
	}
	if platform.CPUEfficiency != 0.375 {
		t.Fatalf("expected cpu efficiency 0.375, got %v", platform.CPUEfficiency)
	}
	if byTeam["data"].TotalCost != 2 {
		t.Fatalf("unexpected data rollup: %+v", byTeam["data"])
	}
}

func TestAggregateLabelRollupsAllowlist(t *testing.T) {
	samples := []model.CostSample{{
		Cluster: "c", Namespace: "ns", Workload: "api", Pod: "p",
		Labels: map[string]string{"team": "platform", "app": "api", "pod-template-hash": "x"},
	}}
	c := &Collector{cfg: config.CollectorConfig{LabelKeys: []string{"team", "app"}}}
	rollups := c.aggregateLabelRollups(samples)
	seen := make(map[string]bool, 2)
	for _, r := range rollups {
		seen[r.LabelKey] = true
	}
	if len(rollups) != 2 || !seen["team"] || !seen["app"] {
		t.Fatalf("expected only allowlisted keys, got %+v", rollups)
	}
}

func TestWindows(t *testing.T) {
	c := &Collector{cfg: config.CollectorConfig{Lookback: 2, Window: config.Duration(time.Hour)}}
	now := time.Date(2026, 1, 1, 10, 37, 0, 0, time.UTC)
	windows := c.windows(now)
	if len(windows) != 2 {
		t.Fatalf("expected 2 windows, got %d", len(windows))
	}
	if !windows[0].start.Equal(time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected first window start %v", windows[0].start)
	}
	if !windows[1].end.Equal(time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("unexpected last window end %v", windows[1].end)
	}
}

func TestLatestWindowEndAndSchedule(t *testing.T) {
	c := &Collector{cfg: config.CollectorConfig{Window: config.Duration(5 * time.Minute)}}
	now := time.Date(2026, 1, 1, 10, 37, 42, 0, time.UTC)
	latest := c.latestWindowEnd(now)
	if want := time.Date(2026, 1, 1, 10, 35, 0, 0, time.UTC); !latest.Equal(want) {
		t.Fatalf("latest window end = %v, want %v", latest, want)
	}
	if !shouldScrapeWindow(latest, time.Time{}) {
		t.Fatal("expected first scrape")
	}
	if shouldScrapeWindow(latest, latest) {
		t.Fatal("expected no scrape for the same window")
	}
	if !shouldScrapeWindow(latest.Add(5*time.Minute), latest) {
		t.Fatal("expected scrape for a newer window")
	}
}

func TestAllocationFilter(t *testing.T) {
	if got := allocationFilter(config.ClusterConfig{}); got != "" {
		t.Fatalf("expected empty filter, got %q", got)
	}
	if got := allocationFilter(config.ClusterConfig{Filter: `cluster:"prod"`}); got != `cluster:"prod"` {
		t.Fatalf("expected raw filter, got %q", got)
	}
	if got := allocationFilter(config.ClusterConfig{Filter: `cluster:"prod"`, Namespaces: []string{"team-a"}}); got != `cluster:"prod"` {
		t.Fatalf("expected raw filter to win, got %q", got)
	}
	got := allocationFilter(config.ClusterConfig{Namespaces: []string{"team-a", "team-b", "team-a", " "}})
	want := `namespace:"team-a"|namespace:"team-b"`
	if got != want {
		t.Fatalf("filter = %q, want %q", got, want)
	}
}

func TestFilterUnmountedPVCs(t *testing.T) {
	rows := []opencost.UnmountedPVC{
		{Namespace: "team-a", ClaimName: "a"},
		{Namespace: "team-b", ClaimName: "b"},
	}
	got := filterUnmountedPVCs(rows, []string{"team-b"})
	if len(got) != 1 || got[0].ClaimName != "b" {
		t.Fatalf("unexpected filtered rows: %+v", got)
	}
	if all := filterUnmountedPVCs(rows, nil); len(all) != 2 {
		t.Fatalf("expected unfiltered rows, got %+v", all)
	}
}

func TestApplyLabelSettings(t *testing.T) {
	samples := []model.CostSample{
		{Labels: map[string]string{"owner": "platform", "squad": "data", "noisy": "x", "team": "keep"}},
		{Labels: map[string]string{"squad": "data", "noisy": "y"}},
	}
	applyLabelSettings(samples, model.LabelSettings{
		Hidden: []string{"noisy"},
		Aliases: []model.LabelAlias{{
			Canonical: "team",
			Sources:   []string{"owner", "squad"},
		}},
	})
	if got := samples[0].Labels["team"]; got != "platform" {
		t.Fatalf("expected first source to win, got %q", got)
	}
	if _, ok := samples[0].Labels["owner"]; ok {
		t.Fatal("expected source key to be removed")
	}
	if _, ok := samples[0].Labels["squad"]; ok {
		t.Fatal("expected source key to be removed")
	}
	if _, ok := samples[0].Labels["noisy"]; ok {
		t.Fatal("expected hidden key to be removed")
	}
	if got := samples[1].Labels["team"]; got != "data" {
		t.Fatalf("expected fallback source, got %q", got)
	}
}

func TestAggregatePVAssets(t *testing.T) {
	w := scrapeWindow{
		start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
	}
	allocs := []opencost.Allocation{{
		Name: "pod-a",
		Properties: opencost.Properties{
			Cluster:    "c",
			Namespace:  "ns",
			Controller: "api",
			Pod:        "pod-a",
			Node:       "node-a",
			Labels:     map[string]string{"owner": "platform", "noisy": "x"},
		},
		Window: opencost.Window{Start: "2026-01-01T00:00:00Z", End: "2026-01-01T01:00:00Z"},
		PVs: map[string]opencost.PVEntry{
			"cluster=c:name=pvc-123": {ByteHours: 3600, Cost: 1.5, ProviderID: "pvc-123"},
		},
	}}
	meta := map[string]pvMeta{
		"pvc-123": {ClaimName: "data", ClaimNamespace: "ns", StorageClass: "standard", CapacityBytes: 1024},
	}
	rows := aggregatePVAssets(allocs, "ignored", "USD", w, meta, model.LabelSettings{
		Hidden:  []string{"noisy"},
		Aliases: []model.LabelAlias{{Canonical: "team", Sources: []string{"owner", "squad"}}},
	})
	if len(rows) != 1 {
		t.Fatalf("expected 1 pv row, got %d", len(rows))
	}
	r := rows[0]
	if r.PV != "pvc-123" || r.ClaimName != "data" || r.ClaimNamespace != "ns" {
		t.Fatalf("unexpected pv identity %+v", r)
	}
	if r.StorageClass != "standard" || r.CapacityBytes != 1024 || r.Cost != 1.5 {
		t.Fatalf("unexpected pv metadata %+v", r)
	}
	if r.Namespace != "ns" || r.Workload != "api" || r.Pod != "pod-a" || r.Node != "node-a" {
		t.Fatalf("unexpected scope %+v", r)
	}
	if r.Labels["team"] != "platform" {
		t.Fatalf("expected normalized team label, got %+v", r.Labels)
	}
	if _, ok := r.Labels["owner"]; ok {
		t.Fatalf("expected source label removed, got %+v", r.Labels)
	}
	if _, ok := r.Labels["noisy"]; ok {
		t.Fatalf("expected hidden label removed, got %+v", r.Labels)
	}
	if !r.WindowStart.Equal(w.start) || !r.WindowEnd.Equal(w.end) {
		t.Fatalf("unexpected window %v - %v", r.WindowStart, r.WindowEnd)
	}
}

func TestAggregatePVWaste(t *testing.T) {
	w := scrapeWindow{
		start: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
	}
	rows := aggregatePVWaste([]opencost.UnmountedPVC{{
		Namespace:      "ns",
		ClaimName:      "data",
		PV:             "pv-1",
		StorageClass:   "standard",
		CapacityBytes:  2 * 1024 * 1024 * 1024,
		PricePerGBHour: 0.0001,
	}}, "c", "USD", w)
	if len(rows) != 1 {
		t.Fatalf("expected 1 row, got %d", len(rows))
	}
	row := rows[0]
	if row.Cluster != "c" || row.Namespace != "ns" || row.ClaimName != "data" || row.PV != "pv-1" {
		t.Fatalf("unexpected identity: %+v", row)
	}
	if !row.WindowStart.Equal(w.start) || !row.WindowEnd.Equal(w.end) {
		t.Fatalf("unexpected window: %+v", row)
	}
	if math.Abs(row.Cost-0.0002) > 1e-9 {
		t.Fatalf("expected cost 0.0002, got %v", row.Cost)
	}
}

func TestApplyCommitments(t *testing.T) {
	at := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	samples := []model.CostSample{{
		Cluster: "prod", Namespace: "api", Workload: "web", Node: "node-a",
		Labels:      map[string]string{"team": "platform"},
		WindowStart: at, CPUCost: 10, RAMCost: 20, PVCost: 2, TotalCost: 32,
	}}
	applyCommitments(samples, []model.Commitment{{
		ScopeType: "label", ScopeValue: "team=platform", DiscountPercent: 25, Enabled: true,
	}})
	if samples[0].CPUCost != 7.5 || samples[0].RAMCost != 15 || samples[0].PVCost != 1.5 || samples[0].TotalCost != 24 {
		t.Fatalf("unexpected discounted sample: %+v", samples[0])
	}
	assets := []model.PVAsset{{
		Cluster: "prod", Namespace: "api", Workload: "web", Node: "node-a",
		Labels: map[string]string{"team": "platform"}, WindowStart: at, Cost: 4,
	}}
	applyPVAssetCommitments(assets, []model.Commitment{{
		ScopeType: "label", ScopeValue: "team=platform", DiscountPercent: 25, Enabled: true,
	}})
	if assets[0].Cost != 3 {
		t.Fatalf("expected discounted PV cost 3, got %v", assets[0].Cost)
	}
}
