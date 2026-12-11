package model

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// CostSample is one normalized allocation window scraped from OpenCost.
type CostSample struct {
	Cluster             string            `json:"cluster"`
	Namespace           string            `json:"namespace"`
	Workload            string            `json:"workload"`
	WorkloadKind        string            `json:"workloadKind"`
	Pod                 string            `json:"pod"`
	Container           string            `json:"container"`
	Node                string            `json:"node"`
	Labels              map[string]string `json:"labels"`
	WindowStart         time.Time         `json:"windowStart"`
	WindowEnd           time.Time         `json:"windowEnd"`
	Currency            string            `json:"currency"`
	CPUHours            float64           `json:"cpuHours"`
	RAMByteHours        float64           `json:"ramByteHours"`
	GPUHours            float64           `json:"gpuHours"`
	PVByteHours         float64           `json:"pvByteHours"`
	CPURequestHours     float64           `json:"cpuRequestHours"`
	CPUUsageHours       float64           `json:"cpuUsageHours"`
	RAMRequestByteHours float64           `json:"ramRequestByteHours"`
	RAMUsageByteHours   float64           `json:"ramUsageByteHours"`
	CPUEfficiency       float64           `json:"cpuEfficiency"`
	RAMEfficiency       float64           `json:"ramEfficiency"`
	TotalEfficiency     float64           `json:"totalEfficiency"`
	IsIdle              bool              `json:"isIdle"`
	CPUCost             float64           `json:"cpuCost"`
	RAMCost             float64           `json:"ramCost"`
	GPUCost             float64           `json:"gpuCost"`
	PVCost              float64           `json:"pvCost"`
	NetworkCost         float64           `json:"networkCost"`
	LoadBalancerCost    float64           `json:"loadBalancerCost"`
	SharedCost          float64           `json:"sharedCost"`
	ExternalCost        float64           `json:"externalCost"`
	TotalCost           float64           `json:"totalCost"`
}

// CostQuery describes an aggregation request against stored samples.
type CostQuery struct {
	Clusters          []string
	Namespaces        []string
	Workloads         []string
	Pods              []string
	Nodes             []string
	Labels            map[string]string
	ExcludeClusters   []string
	ExcludeNamespaces []string
	ExcludeWorkloads  []string
	ExcludePods       []string
	ExcludeNodes      []string
	ExcludeLabels     map[string][]string
	From              time.Time
	To                time.Time
	Step              time.Duration
	GroupBy           []string
	ExcludeSystem     bool
}

// LabelRollup is one label key/value aggregate for a workload window. It lets
// dashboards group or filter by a single pod label without reading raw samples.
type LabelRollup struct {
	CostSample
	LabelKey   string
	LabelValue string
	PodCount   int
}

// LabelKeyInfo describes a pod label key discovered for the selected range.
type LabelKeyInfo struct {
	Key  string  `json:"key"`
	Pods uint64  `json:"pods"`
	Cost float64 `json:"cost"`
}

// LabelValueInfo describes one value for a given pod label key.
type LabelValueInfo struct {
	Value string  `json:"value"`
	Pods  uint64  `json:"pods"`
	Cost  float64 `json:"cost"`
}

// CostBucket is one aggregated time bucket with an optional grouping key set.
type CostBucket struct {
	Bucket              time.Time         `json:"bucket"`
	Groups              map[string]string `json:"groups"`
	CPUCost             float64           `json:"cpuCost"`
	RAMCost             float64           `json:"ramCost"`
	GPUCost             float64           `json:"gpuCost"`
	PVCost              float64           `json:"pvCost"`
	NetworkCost         float64           `json:"networkCost"`
	LoadBalancerCost    float64           `json:"loadBalancerCost"`
	SharedCost          float64           `json:"sharedCost"`
	ExternalCost        float64           `json:"externalCost"`
	TotalCost           float64           `json:"totalCost"`
	CPUCoreHours        float64           `json:"cpuCoreHours"`
	RAMByteHours        float64           `json:"ramByteHours"`
	GPUHours            float64           `json:"gpuHours"`
	CPURequestHours     float64           `json:"cpuRequestHours"`
	CPUUsageHours       float64           `json:"cpuUsageHours"`
	RAMRequestByteHours float64           `json:"ramRequestByteHours"`
	RAMUsageByteHours   float64           `json:"ramUsageByteHours"`
	CPUEfficiency       float64           `json:"cpuEfficiency"`
	RAMEfficiency       float64           `json:"ramEfficiency"`
	TotalEfficiency     float64           `json:"totalEfficiency"`
	CoverageHours       float64           `json:"coverageHours"`
}

func (b CostBucket) Add(o CostBucket) CostBucket {
	b.CPUCost += o.CPUCost
	b.RAMCost += o.RAMCost
	b.GPUCost += o.GPUCost
	b.PVCost += o.PVCost
	b.NetworkCost += o.NetworkCost
	b.LoadBalancerCost += o.LoadBalancerCost
	b.SharedCost += o.SharedCost
	b.ExternalCost += o.ExternalCost
	b.TotalCost += o.TotalCost
	b.CPUCoreHours += o.CPUCoreHours
	b.RAMByteHours += o.RAMByteHours
	b.GPUHours += o.GPUHours
	b.CPURequestHours += o.CPURequestHours
	b.CPUUsageHours += o.CPUUsageHours
	b.RAMRequestByteHours += o.RAMRequestByteHours
	b.RAMUsageByteHours += o.RAMUsageByteHours
	b.CoverageHours += o.CoverageHours
	return b
}

// ComputeEfficiency derives CPU, RAM and cost-weighted total efficiency from
// request/usage/cost aggregates. All ratios are clamped to [0, 1].
func ComputeEfficiency(cpuUsage, cpuRequest, ramUsage, ramRequest, cpuCost, ramCost float64) (float64, float64, float64) {
	cpu := ratio(cpuUsage, cpuRequest)
	ram := ratio(ramUsage, ramRequest)
	totalWeight := cpuCost + ramCost
	total := 0.0
	if totalWeight > 0 {
		total = (cpuCost*cpu + ramCost*ram) / totalWeight
	} else {
		total = ratio(cpuUsage*1e6+ramUsage, cpuRequest*1e6+ramRequest)
	}
	return cpu, ram, clamp01(total)
}

func ratio(usage, request float64) float64 {
	if request <= 0 {
		return 0
	}
	return clamp01(usage / request)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// NodeAsset is one node's aggregated cost and efficiency for a window.
type NodeAsset struct {
	Cluster             string    `json:"cluster"`
	Node                string    `json:"node"`
	Currency            string    `json:"currency"`
	WindowStart         time.Time `json:"windowStart"`
	WindowEnd           time.Time `json:"windowEnd"`
	PodCount            int       `json:"podCount"`
	CPURequestHours     float64   `json:"cpuRequestHours"`
	CPUUsageHours       float64   `json:"cpuUsageHours"`
	RAMRequestByteHours float64   `json:"ramRequestByteHours"`
	RAMUsageByteHours   float64   `json:"ramUsageByteHours"`
	CPUEfficiency       float64   `json:"cpuEfficiency"`
	RAMEfficiency       float64   `json:"ramEfficiency"`
	CPUCost             float64   `json:"cpuCost"`
	RAMCost             float64   `json:"ramCost"`
	GPUCost             float64   `json:"gpuCost"`
	PVCost              float64   `json:"pvCost"`
	NetworkCost         float64   `json:"networkCost"`
	LoadBalancerCost    float64   `json:"loadBalancerCost"`
	SharedCost          float64   `json:"sharedCost"`
	ExternalCost        float64   `json:"externalCost"`
	TotalCost           float64   `json:"totalCost"`
}

// PVAsset is one persistent volume aggregated over a range, enriched with the
// claim metadata exposed by OpenCost's assets API when available.
type PVAsset struct {
	Cluster        string            `json:"cluster"`
	PV             string            `json:"pv"`
	ClaimName      string            `json:"claimName"`
	ClaimNamespace string            `json:"claimNamespace"`
	StorageClass   string            `json:"storageClass"`
	Namespace      string            `json:"namespace"`
	Workload       string            `json:"workload"`
	WorkloadKind   string            `json:"workloadKind"`
	Pod            string            `json:"pod"`
	Node           string            `json:"node,omitempty"`
	Labels         map[string]string `json:"-"`
	ProviderID     string            `json:"providerId"`
	Currency       string            `json:"currency"`
	WindowStart    time.Time         `json:"windowStart"`
	WindowEnd      time.Time         `json:"windowEnd"`
	PodCount       int               `json:"podCount"`
	ByteHours      float64           `json:"byteHours"`
	CapacityBytes  float64           `json:"capacityBytes"`
	UsedBytes      float64           `json:"usedBytes"`
	AvailableBytes float64           `json:"availableBytes"`
	UsageRatio     float64           `json:"usageRatio"`
	UsageAvailable bool              `json:"usageAvailable"`
	Cost           float64           `json:"cost"`
}

// PVWaste is an unmounted persistent volume claim. OpenCost reports these as
// pod="unmounted-pvs" in pod_pvc_allocation and prices them via pv_hourly_cost.
type PVWaste struct {
	Cluster        string    `json:"cluster"`
	Namespace      string    `json:"namespace"`
	ClaimName      string    `json:"claimName"`
	PV             string    `json:"pv,omitempty"`
	StorageClass   string    `json:"storageClass"`
	CapacityBytes  float64   `json:"capacityBytes"`
	PricePerGBHour float64   `json:"-"`
	Currency       string    `json:"currency"`
	WindowStart    time.Time `json:"windowStart"`
	WindowEnd      time.Time `json:"windowEnd"`
	Cost           float64   `json:"cost"`
	MonthlyCost    float64   `json:"monthlyCost"`
}

type Budget struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	ScopeType  string    `json:"scopeType"`
	ScopeValue string    `json:"scopeValue"`
	Amount     float64   `json:"amount"`
	Currency   string    `json:"currency"`
	Period     string    `json:"period"`
	WarnRatio  float64   `json:"warnRatio"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type LabelAlias struct {
	Canonical string   `json:"canonical"`
	Sources   []string `json:"sources"`
}

type LabelSettings struct {
	Hidden  []string     `json:"hidden"`
	Aliases []LabelAlias `json:"aliases"`
}

type ExclusionRule struct {
	Field  string   `json:"field"`
	Values []string `json:"values"`
}

type ExclusionSettings struct {
	Rules []ExclusionRule `json:"rules"`
}

type Alert struct {
	ID         string    `json:"id"`
	BudgetID   string    `json:"budgetId"`
	Name       string    `json:"name"`
	ScopeType  string    `json:"scopeType"`
	ScopeValue string    `json:"scopeValue"`
	Spent      float64   `json:"spent"`
	Amount     float64   `json:"amount"`
	Severity   string    `json:"severity"`
	Message    string    `json:"message"`
	FiredAt    time.Time `json:"firedAt"`
}

type ClusterInfo struct {
	Cluster   string    `json:"cluster"`
	LastSeen  time.Time `json:"lastSeen"`
	TotalCost float64   `json:"totalCost"`
}

type Commitment struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Provider        string  `json:"provider"`
	ScopeType       string  `json:"scopeType"`
	ScopeValue      string  `json:"scopeValue"`
	DiscountPercent float64 `json:"discountPercent"`
	StartDate       string  `json:"startDate,omitempty"`
	EndDate         string  `json:"endDate,omitempty"`
	Enabled         bool    `json:"enabled"`
}

type SavingsSettings struct {
	TargetHeadroomPercent      float64      `json:"targetHeadroomPercent"`
	DeadbandPercent            float64      `json:"deadbandPercent"`
	AbandonedCPUThresholdCores float64      `json:"abandonedCpuThresholdCores"`
	AbandonedRAMThresholdBytes float64      `json:"abandonedRamThresholdBytes"`
	MonthlyHours               float64      `json:"monthlyHours"`
	MinMonthlySavings          float64      `json:"minMonthlySavings"`
	UseOperatingHours          bool         `json:"useOperatingHours"`
	OperatingDays              []int        `json:"operatingDays"`
	OperatingStart             string       `json:"operatingStart"`
	OperatingEnd               string       `json:"operatingEnd"`
	OperatingTimezone          string       `json:"operatingTimezone"`
	Commitments                []Commitment `json:"commitments"`
}

type ArgoSettings struct {
	Configured             bool              `json:"configured"`
	Enabled                bool              `json:"enabled"`
	URL                    string            `json:"url"`
	Token                  string            `json:"token,omitempty"`
	Insecure               bool              `json:"insecure"`
	TimeoutSeconds         int               `json:"timeoutSeconds"`
	RefreshIntervalSeconds int               `json:"refreshIntervalSeconds"`
	ClusterMap             map[string]string `json:"clusterMap"`
}

type WorkloadSchedule struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Cluster           string `json:"cluster"`
	Namespace         string `json:"namespace"`
	Workload          string `json:"workload"`
	Kind              string `json:"kind"`
	Enabled           bool   `json:"enabled"`
	Replicas          int32  `json:"replicas"`
	ScaleToZero       bool   `json:"scaleToZero"`
	OperatingDays     []int  `json:"operatingDays"`
	OperatingStart    string `json:"operatingStart"`
	OperatingEnd      string `json:"operatingEnd"`
	OperatingTimezone string `json:"operatingTimezone"`
}

func DefaultSavingsSettings() SavingsSettings {
	return SavingsSettings{
		TargetHeadroomPercent:      20,
		DeadbandPercent:            10,
		AbandonedCPUThresholdCores: 0.01,
		AbandonedRAMThresholdBytes: 1e6,
		MonthlyHours:               730,
		MinMonthlySavings:          0.01,
		OperatingDays:              DefaultOperatingDays(),
		OperatingStart:             "09:00",
		OperatingEnd:               "18:00",
		OperatingTimezone:          "UTC",
		Commitments:                []Commitment{},
	}
}

func DefaultOperatingDays() []int {
	return []int{1, 2, 3, 4, 5}
}

func DefaultWorkloadSchedule() WorkloadSchedule {
	return WorkloadSchedule{
		Enabled:           true,
		Replicas:          1,
		ScaleToZero:       true,
		OperatingDays:     DefaultOperatingDays(),
		OperatingStart:    "09:00",
		OperatingEnd:      "18:00",
		OperatingTimezone: "UTC",
	}
}

func NormalizeOperatingDays(days []int) []int {
	seen := map[int]bool{}
	out := []int{}
	for _, day := range days {
		if day < 1 || day > 7 || seen[day] {
			continue
		}
		seen[day] = true
		out = append(out, day)
	}
	sort.Ints(out)
	return out
}

func ParseClock(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "24:00" {
		return 24 * 60, nil
	}
	ts, err := time.Parse("15:04", raw)
	if err != nil {
		return 0, fmt.Errorf("invalid time %q (use HH:MM)", raw)
	}
	return ts.Hour()*60 + ts.Minute(), nil
}

func weeklyOperatingMinutes(days []int, start, end string) (int, error) {
	startMin, err := ParseClock(start)
	if err != nil {
		return 0, err
	}
	endMin, err := ParseClock(end)
	if err != nil {
		return 0, err
	}
	if startMin < 0 || startMin > 24*60 || endMin < 0 || endMin > 24*60 {
		return 0, fmt.Errorf("operating times must be between 00:00 and 24:00")
	}
	duration := endMin - startMin
	if duration <= 0 {
		duration += 24 * 60
	}
	normalized := NormalizeOperatingDays(days)
	if len(normalized) == 0 {
		return 0, fmt.Errorf("at least one operating day is required")
	}
	return len(normalized) * duration, nil
}

func WeeklyOperatingHours(days []int, start, end string) (float64, error) {
	minutes, err := weeklyOperatingMinutes(days, start, end)
	if err != nil {
		return 0, err
	}
	return float64(minutes) / 60, nil
}

func MonthlyHoursForSchedule(days []int, start, end string) (float64, error) {
	weekly, err := WeeklyOperatingHours(days, start, end)
	if err != nil {
		return 0, err
	}
	return weekly * 365.0 / 7.0 / 12.0, nil
}

func (s SavingsSettings) EffectiveMonthlyHours() float64 {
	if !s.UseOperatingHours {
		if s.MonthlyHours <= 0 {
			return 730
		}
		return s.MonthlyHours
	}
	hours, err := MonthlyHoursForSchedule(s.OperatingDays, s.OperatingStart, s.OperatingEnd)
	if err != nil || hours <= 0 {
		return s.MonthlyHours
	}
	return hours
}

func isoWeekday(day time.Weekday) int {
	if day == time.Sunday {
		return 7
	}
	return int(day)
}

func containsDay(days []int, day int) bool {
	for _, candidate := range days {
		if candidate == day {
			return true
		}
	}
	return false
}

func OperatingWindowActiveAt(days []int, start, end, timezone string, at time.Time) bool {
	loc, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil || loc == nil {
		loc = time.UTC
	}
	local := at.In(loc)
	startMin, err := ParseClock(start)
	if err != nil {
		return false
	}
	endMin, err := ParseClock(end)
	if err != nil {
		return false
	}
	if startMin == endMin {
		return containsDay(days, isoWeekday(local.Weekday()))
	}
	current := local.Hour()*60 + local.Minute()
	if endMin > startMin {
		return containsDay(days, isoWeekday(local.Weekday())) && current >= startMin && current < endMin
	}
	if current >= startMin {
		return containsDay(days, isoWeekday(local.Weekday()))
	}
	if current < endMin {
		previous := isoWeekday(local.AddDate(0, 0, -1).Weekday())
		return containsDay(days, previous)
	}
	return false
}

func NextOperatingChange(days []int, start, end, timezone string, at time.Time) (time.Time, bool) {
	loc, err := time.LoadLocation(strings.TrimSpace(timezone))
	if err != nil || loc == nil {
		loc = time.UTC
	}
	cursor := at.In(loc).Truncate(time.Minute)
	active := OperatingWindowActiveAt(days, start, end, timezone, cursor)
	for i := 1; i <= 8*24*60; i++ {
		next := cursor.Add(time.Duration(i) * time.Minute)
		if OperatingWindowActiveAt(days, start, end, timezone, next) != active {
			return next, true
		}
	}
	return time.Time{}, false
}

func (s SavingsSettings) OperatingAt(at time.Time) bool {
	return OperatingWindowActiveAt(s.OperatingDays, s.OperatingStart, s.OperatingEnd, s.OperatingTimezone, at)
}

func (w WorkloadSchedule) ActiveAt(at time.Time) bool {
	return OperatingWindowActiveAt(w.OperatingDays, w.OperatingStart, w.OperatingEnd, w.OperatingTimezone, at)
}

func (w WorkloadSchedule) NextChange(at time.Time) (time.Time, bool) {
	return NextOperatingChange(w.OperatingDays, w.OperatingStart, w.OperatingEnd, w.OperatingTimezone, at)
}

func (w WorkloadSchedule) DesiredReplicasAt(at time.Time) (int32, bool) {
	if !w.Enabled {
		return 0, false
	}
	if w.ActiveAt(at) {
		return w.Replicas, true
	}
	if w.ScaleToZero {
		return 0, true
	}
	return w.Replicas, true
}

func ParseCommitmentDate(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02T15:04:05Z"} {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts.UTC(), true
		}
	}
	return time.Time{}, false
}

func (c Commitment) ActiveAt(at time.Time) bool {
	if !c.Enabled {
		return false
	}
	if c.StartDate != "" {
		start, ok := ParseCommitmentDate(c.StartDate)
		if !ok || at.Before(start) {
			return false
		}
	}
	if c.EndDate != "" {
		end, ok := ParseCommitmentDate(c.EndDate)
		if !ok || !at.Before(end.AddDate(0, 0, 1)) {
			return false
		}
	}
	return true
}

func (c Commitment) Matches(cluster, namespace, workload, node string, labels map[string]string) bool {
	switch c.ScopeType {
	case "global":
		return true
	case "cluster":
		return c.ScopeValue == cluster
	case "namespace":
		return c.ScopeValue == namespace
	case "workload":
		return c.ScopeValue == workload
	case "node":
		return c.ScopeValue == node
	case "label":
		key, value, ok := strings.Cut(c.ScopeValue, "=")
		return ok && labels[key] == value
	default:
		return false
	}
}

func CommitmentDiscount(commitments []Commitment, at time.Time, cluster, namespace, workload, node string, labels map[string]string) float64 {
	for _, c := range commitments {
		if c.ActiveAt(at) && c.Matches(cluster, namespace, workload, node, labels) {
			return c.DiscountPercent
		}
	}
	return 0
}
