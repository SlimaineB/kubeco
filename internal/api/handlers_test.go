package api

import (
	"math"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/slim/kubeco/internal/model"
)

func TestParseWindow(t *testing.T) {
	cases := map[string]time.Duration{
		"1h":  time.Hour,
		"24h": 24 * time.Hour,
		"7d":  7 * 24 * time.Hour,
		"2w":  14 * 24 * time.Hour,
		"90m": 90 * time.Minute,
	}
	for input, want := range cases {
		got, err := parseWindow(input)
		if err != nil {
			t.Fatalf("parseWindow(%q): %v", input, err)
		}
		if got != want {
			t.Fatalf("parseWindow(%q) = %v, want %v", input, got, want)
		}
	}
	if _, err := parseWindow("nope"); err == nil {
		t.Fatal("expected error for invalid duration")
	}
}

func TestParseStepAuto(t *testing.T) {
	if got := autoStep(30 * time.Minute); got != 5*time.Minute {
		t.Fatalf("expected 5m, got %v", got)
	}
	if got := autoStep(24 * time.Hour); got != time.Hour {
		t.Fatalf("expected 1h, got %v", got)
	}
	if got := autoStep(30 * 24 * time.Hour); got != 24*time.Hour {
		t.Fatalf("expected 24h, got %v", got)
	}
}

func TestParseCostQuery(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/v1/costs?window=7d&groupBy=namespace,workload&cluster=prod,staging&label=app=api&pod=api-1,api-2&node=node-1&step=6h", nil)
	q, err := parseCostQuery(r)
	if err != nil {
		t.Fatalf("parseCostQuery: %v", err)
	}
	if len(q.GroupBy) != 2 || q.GroupBy[0] != "namespace" || q.GroupBy[1] != "workload" {
		t.Fatalf("unexpected groupBy %v", q.GroupBy)
	}
	if len(q.Clusters) != 2 {
		t.Fatalf("unexpected clusters %v", q.Clusters)
	}
	if len(q.Pods) != 2 || q.Pods[0] != "api-1" {
		t.Fatalf("unexpected pods %v", q.Pods)
	}
	if len(q.Nodes) != 1 || q.Nodes[0] != "node-1" {
		t.Fatalf("unexpected nodes %v", q.Nodes)
	}
	if q.Labels["app"] != "api" {
		t.Fatalf("unexpected labels %v", q.Labels)
	}
	if q.Step != 6*time.Hour {
		t.Fatalf("unexpected step %v", q.Step)
	}
	if span := q.To.Sub(q.From); span != 7*24*time.Hour {
		t.Fatalf("unexpected span %v", span)
	}
}

func TestWasteFor(t *testing.T) {
	row := model.CostBucket{CPUCost: 10, RAMCost: 5, CPUEfficiency: 0.25, RAMEfficiency: 0.5}
	if got := wasteFor(row); got != 10 {
		t.Fatalf("expected waste 10, got %v", got)
	}
	row.CPUEfficiency = 1
	row.RAMEfficiency = 1
	if got := wasteFor(row); got != 0 {
		t.Fatalf("expected no waste, got %v", got)
	}
}

func TestValidateBudget(t *testing.T) {
	b, err := validateBudget(budgetRequest{
		Name:       "prod monthly",
		ScopeType:  "namespace",
		ScopeValue: "prod",
		Amount:     500,
	})
	if err != nil {
		t.Fatalf("validateBudget: %v", err)
	}
	if b.Period != "monthly" || b.Currency != "USD" || b.WarnRatio != 0.8 {
		t.Fatalf("unexpected defaults: %+v", b)
	}

	if _, err := validateBudget(budgetRequest{Name: "x", Amount: 0}); err == nil {
		t.Fatal("expected error for non-positive amount")
	}
	if _, err := validateBudget(budgetRequest{Name: "x", ScopeType: "namespace", Amount: 1}); err == nil {
		t.Fatal("expected error for missing scope value")
	}
	if _, err := validateBudget(budgetRequest{Name: "x", ScopeType: "label", ScopeValue: "app", Amount: 1}); err == nil {
		t.Fatal("expected error for malformed label scope")
	}
}

func TestGroupKeyStable(t *testing.T) {
	a := groupKey(map[string]string{"namespace": "ns", "cluster": "c"})
	b := groupKey(map[string]string{"cluster": "c", "namespace": "ns"})
	if a != b {
		t.Fatalf("group key not stable: %q vs %q", a, b)
	}
	if groupKey(nil) != "total" {
		t.Fatal("expected total key for empty groups")
	}
}

func TestParsePage(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/v1/summary?limit=50&offset=25&sort=cpuCost&order=asc", nil)
	p := parsePage(r, "totalCost", "desc", []string{"name", "totalCost", "cpuCost"}, 25)
	if p.Limit != 50 || p.Offset != 25 || p.Sort != "cpuCost" || p.Order != "asc" {
		t.Fatalf("unexpected page params: %+v", p)
	}
	start, end := p.bounds(120)
	if start != 25 || end != 75 {
		t.Fatalf("unexpected bounds: %d %d", start, end)
	}

	r = httptest.NewRequest("GET", "/api/v1/summary?limit=9999&offset=-1&sort=nope&order=sideways", nil)
	p = parsePage(r, "totalCost", "desc", []string{"name", "totalCost"}, 25)
	if p.Limit != 25 || p.Offset != 0 || p.Sort != "totalCost" || p.Order != "desc" {
		t.Fatalf("invalid params not ignored: %+v", p)
	}
	start, end = p.bounds(10)
	if start != 0 || end != 10 {
		t.Fatalf("unexpected clamped bounds: %d %d", start, end)
	}

	p.Offset = 40
	start, end = p.bounds(10)
	if start != 10 || end != 10 {
		t.Fatalf("offset past total should be empty: %d %d", start, end)
	}
}

func TestMergeCostRows(t *testing.T) {
	now := time.Now().UTC()
	rows := []model.CostBucket{
		{Groups: map[string]string{"namespace": "a"}, Bucket: now, TotalCost: 2, CPUCost: 1, CPURequestHours: 2, CPUUsageHours: 1, CoverageHours: 1},
		{Groups: map[string]string{"namespace": "a"}, Bucket: now.Add(time.Hour), TotalCost: 3, CPUCost: 2, CPURequestHours: 2, CPUUsageHours: 1, CoverageHours: 1},
		{Groups: map[string]string{"namespace": "b"}, Bucket: now, TotalCost: 4, CPUCost: 1, CoverageHours: 1},
	}
	merged := mergeCostRows(rows)
	if len(merged) != 2 {
		t.Fatalf("expected 2 merged rows, got %d", len(merged))
	}
	for _, row := range merged {
		if !row.Bucket.IsZero() {
			t.Fatalf("merged bucket should be cleared: %v", row.Bucket)
		}
		switch row.Groups["namespace"] {
		case "a":
			if row.TotalCost != 5 || row.CPUCost != 3 {
				t.Fatalf("unexpected merged a: %+v", row)
			}
			if row.CPUEfficiency != 0.5 {
				t.Fatalf("efficiency not recomputed: %+v", row)
			}
			if row.CoverageHours != 2 {
				t.Fatalf("coverage hours not summed: %+v", row)
			}
		case "b":
			if row.TotalCost != 4 {
				t.Fatalf("unexpected merged b: %+v", row)
			}
		default:
			t.Fatalf("unexpected group: %+v", row.Groups)
		}
	}
}

func TestNormalizeLabelSettings(t *testing.T) {
	got, err := normalizeLabelSettings(model.LabelSettings{
		Hidden: []string{" noisy ", "noisy"},
		Aliases: []model.LabelAlias{
			{Canonical: "team", Sources: []string{"owner", "squad", "owner"}},
		},
	})
	if err != nil {
		t.Fatalf("normalizeLabelSettings: %v", err)
	}
	if len(got.Hidden) != 1 || got.Hidden[0] != "noisy" {
		t.Fatalf("unexpected hidden %v", got.Hidden)
	}
	if len(got.Aliases) != 1 || len(got.Aliases[0].Sources) != 2 {
		t.Fatalf("unexpected aliases %+v", got.Aliases)
	}
	if _, err := normalizeLabelSettings(model.LabelSettings{Aliases: []model.LabelAlias{{Canonical: "team"}}}); err == nil {
		t.Fatal("expected error for alias without sources")
	}
}

func TestNormalizeExclusionSettings(t *testing.T) {
	got, err := normalizeExclusionSettings(model.ExclusionSettings{Rules: []model.ExclusionRule{
		{Field: "namespace", Values: []string{" kube-system ", "kube-system", ""}},
		{Field: "label:team", Values: []string{"platform"}},
	}})
	if err != nil {
		t.Fatalf("normalizeExclusionSettings: %v", err)
	}
	if len(got.Rules) != 2 || len(got.Rules[0].Values) != 1 {
		t.Fatalf("unexpected rules %+v", got.Rules)
	}
	if _, err := normalizeExclusionSettings(model.ExclusionSettings{Rules: []model.ExclusionRule{{Field: "bad", Values: []string{"x"}}}}); err == nil {
		t.Fatal("expected error for unsupported field")
	}
}

func TestApplyExclusions(t *testing.T) {
	q := model.CostQuery{}
	applyExclusions(&q, model.ExclusionSettings{Rules: []model.ExclusionRule{
		{Field: "cluster", Values: []string{"dev"}},
		{Field: "namespace", Values: []string{"kube-system"}},
		{Field: "label:team", Values: []string{"platform"}},
	}})
	if len(q.ExcludeClusters) != 1 || q.ExcludeClusters[0] != "dev" {
		t.Fatalf("unexpected cluster exclusions %v", q.ExcludeClusters)
	}
	if len(q.ExcludeNamespaces) != 1 || q.ExcludeNamespaces[0] != "kube-system" {
		t.Fatalf("unexpected namespace exclusions %v", q.ExcludeNamespaces)
	}
	if got := q.ExcludeLabels["team"]; len(got) != 1 || got[0] != "platform" {
		t.Fatalf("unexpected label exclusions %v", q.ExcludeLabels)
	}
}

func TestFilterLabelKeys(t *testing.T) {
	keys := []model.LabelKeyInfo{
		{Key: "owner", Pods: 4, Cost: 10},
		{Key: "squad", Pods: 6, Cost: 12},
		{Key: "hidden", Pods: 2, Cost: 3},
		{Key: "app", Pods: 8, Cost: 20},
	}
	got := filterLabelKeys(keys, model.LabelSettings{
		Hidden: []string{"hidden"},
		Aliases: []model.LabelAlias{{
			Canonical: "team",
			Sources:   []string{"owner", "squad"},
		}},
	})
	if len(got) != 2 {
		t.Fatalf("expected 2 keys, got %+v", got)
	}
	if got[0].Key != "app" || got[1].Key != "team" {
		t.Fatalf("unexpected order/keys %+v", got)
	}
	if got[1].Pods != 6 || got[1].Cost != 12 {
		t.Fatalf("unexpected merged stats %+v", got[1])
	}
}

func TestPVWasteMonthly(t *testing.T) {
	if got := pvWasteMonthly(model.PVWaste{
		CapacityBytes:  2 * 1024 * 1024 * 1024,
		PricePerGBHour: 0.0001,
	}, 100, 730); math.Abs(got-0.146) > 1e-9 {
		t.Fatalf("expected priced monthly cost 0.146, got %v", got)
	}
	if got := pvWasteMonthly(model.PVWaste{Cost: 0.001}, 730, 730); math.Abs(got-0.73) > 1e-9 {
		t.Fatalf("expected fallback monthly cost 0.73, got %v", got)
	}
}

func TestNormalizeSavingsSettings(t *testing.T) {
	settings, err := normalizeSavingsSettings(model.SavingsSettings{
		TargetHeadroomPercent: 25,
		DeadbandPercent:       5,
		MonthlyHours:          720,
		Commitments: []model.Commitment{{
			Name:            "AWS compute",
			Provider:        "aws",
			ScopeType:       "label",
			ScopeValue:      "team=platform",
			DiscountPercent: 30.126,
			StartDate:       "2026-01-01",
			EndDate:         "2026-12-31",
			Enabled:         true,
		}},
	})
	if err != nil {
		t.Fatalf("normalize savings settings: %v", err)
	}
	if settings.MonthlyHours != 720 || settings.Commitments[0].DiscountPercent != 30.13 {
		t.Fatalf("unexpected settings: %+v", settings)
	}
	if settings.Commitments[0].ID == "" {
		t.Fatal("expected generated commitment id")
	}
	settings, err = normalizeSavingsSettings(model.SavingsSettings{
		UseOperatingHours: true,
		OperatingDays:     []int{1, 2, 3, 4, 5},
		OperatingStart:    "09:00",
		OperatingEnd:      "18:00",
		OperatingTimezone: "Europe/Paris",
	})
	if err != nil {
		t.Fatalf("normalize operating hours: %v", err)
	}
	want := 45.0 * 365.0 / 7.0 / 12.0
	if diff := settings.MonthlyHours - want; diff > 0.001 || diff < -0.001 {
		t.Fatalf("monthly hours = %v, want %v", settings.MonthlyHours, want)
	}
}

func TestNormalizeSavingsSettingsRejectsBadScope(t *testing.T) {
	_, err := normalizeSavingsSettings(model.SavingsSettings{
		MonthlyHours: 730,
		Commitments: []model.Commitment{{
			Name:            "bad",
			Provider:        "aws",
			ScopeType:       "label",
			ScopeValue:      "team",
			DiscountPercent: 10,
			Enabled:         true,
		}},
	})
	if err == nil {
		t.Fatal("expected invalid label scope error")
	}
}
