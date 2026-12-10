package api

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/krr"
	"github.com/slim/kubeco/internal/model"
)

type krrWorkloadView struct {
	Type                    string  `json:"type"`
	Cluster                 string  `json:"cluster"`
	Namespace               string  `json:"namespace"`
	Workload                string  `json:"workload"`
	WorkloadKind            string  `json:"workloadKind,omitempty"`
	CurrentCPUCores         float64 `json:"currentCpuCores"`
	UsageCPUCores           float64 `json:"usageCpuCores"`
	OpenCostTargetCPUCores  float64 `json:"openCostTargetCpuCores"`
	CurrentRAMBytes         float64 `json:"currentRamBytes"`
	UsageRAMBytes           float64 `json:"usageRamBytes"`
	OpenCostTargetRAMBytes  float64 `json:"openCostTargetRamBytes"`
	OpenCostMonthlySavings  float64 `json:"openCostMonthlySavings"`
	KRRCPUCores             float64 `json:"krrCpuCores"`
	KRRCPUAvailable         bool    `json:"krrCpuAvailable"`
	KRRRAMBytes             float64 `json:"krrRamBytes"`
	KRRRAMAvailable         bool    `json:"krrRamAvailable"`
	KRROOMKilled            bool    `json:"krrOomKilled"`
	KRROOMContainers        int     `json:"krrOomContainers"`
	KRRCPUMonthlySavings    float64 `json:"krrCpuMonthlySavings"`
	KRRRAMMonthlySavings    float64 `json:"krrRamMonthlySavings"`
	KRRMonthlySavings       float64 `json:"krrMonthlySavings"`
	KRRCPUIncrease          bool    `json:"krrCpuIncrease"`
	KRRRAMIncrease          bool    `json:"krrRamIncrease"`
	KRRPods                 int     `json:"krrPods"`
	KRRContainers           int     `json:"krrContainers"`
	KRRCPUPoints            float64 `json:"krrCpuPoints"`
	KRRRAMPoints            float64 `json:"krrRamPoints"`
	PotentialMonthlySavings float64 `json:"potentialMonthlySavings"`
	WindowCost              float64 `json:"windowCost"`
	CPUEfficiency           float64 `json:"cpuEfficiency"`
	RAMEfficiency           float64 `json:"ramEfficiency"`
	Match                   string  `json:"match"`
	CostAvailable           bool    `json:"costAvailable"`
}

type krrSummary struct {
	Workloads    int `json:"workloads"`
	KRRCovered   int `json:"krrCovered"`
	Agree        int `json:"agree"`
	KRRLower     int `json:"krrLower"`
	OpenCostLow  int `json:"openCostLower"`
	Mixed        int `json:"mixed"`
	Missing      int `json:"missing"`
	KRRUnmatched int `json:"krrUnmatched"`
	OOMKilled    int `json:"oomKilled"`
}

type krrResponse struct {
	From                   time.Time           `json:"from"`
	To                     time.Time           `json:"to"`
	WindowHours            float64             `json:"windowHours"`
	CoverageHours          float64             `json:"coverageHours"`
	Step                   string              `json:"step"`
	Currency               string              `json:"currency"`
	CPUPercentile          float64             `json:"cpuPercentile"`
	MemoryBufferPercent    float64             `json:"memoryBufferPercent"`
	PointsRequired         int                 `json:"pointsRequired"`
	OOMBumpUpRatio         float64             `json:"oomBumpUpRatio"`
	OOMMinBumpUpBytes      float64             `json:"oomMinBumpUpBytes"`
	OpenCostMonthlySavings float64             `json:"openCostMonthlySavings"`
	KRRMonthlySavings      float64             `json:"krrMonthlySavings"`
	TotalMonthlySavings    float64             `json:"totalMonthlySavings"`
	Summary                krrSummary          `json:"summary"`
	Series                 *krr.WorkloadSeries `json:"series,omitempty"`
	Recommendations        []krrWorkloadView   `json:"recommendations"`
	Warnings               []string            `json:"warnings"`
}

type krrRecKey struct {
	cluster   string
	namespace string
	workload  string
	kind      string
}

func (s *Server) handleKRR(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	now := time.Now().UTC()
	from, to, err := parseRange(p, now)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	cpuPercentile := floatParam(p, "cpu_percentile", krr.DefaultCPUPercentile, 1, 100)
	memoryBuffer := floatParam(p, "memory_buffer", krr.DefaultMemoryBufferPercent, 0, 1000)
	pointsRequired := intParam(p, "points_required", krr.DefaultPointsRequired, 1, 100000)
	oomRatio := floatParam(p, "oom_bump_up_ratio", krr.DefaultOOMBumpUpRatio, 1, 100)
	oomMinBump := floatParam(p, "oom_min_bump_up", krr.DefaultOOMMinBumpUpBytes, 0, 1<<50)
	step := time.Duration(0)
	if raw := strings.TrimSpace(p.Get("step")); raw != "" && raw != "auto" {
		parsed, err := parseWindow(raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid step", err)
			return
		}
		step = parsed
	}

	clusterFilter := splitList(p["cluster"])
	namespaceFilter := strings.TrimSpace(p.Get("namespace"))
	workloadFilter := strings.TrimSpace(p.Get("workload"))
	kindFilter := strings.ToLower(strings.TrimSpace(p.Get("kind")))
	matchesScope := func(namespace, workload, kind string) bool {
		if namespaceFilter != "" && namespace != namespaceFilter {
			return false
		}
		if workloadFilter != "" && workload != workloadFilter {
			return false
		}
		if kindFilter != "" && strings.ToLower(kind) != kindFilter {
			return false
		}
		return true
	}
	settings, err := s.store.GetSavingsSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings settings query failed", err)
		return
	}
	q := model.CostQuery{
		Clusters:      clusterFilter,
		From:          from,
		To:            to,
		GroupBy:       []string{"cluster", "namespace", "workload", "workload_kind"},
		ExcludeSystem: true,
	}
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "cost query failed", err)
		return
	}
	rows = mergeCostRows(rows)
	windowHours := to.Sub(from).Hours()
	if windowHours <= 0 {
		windowHours = 1
	}
	coverageHours := maxCoverageHours(rows, windowHours)
	monthlyHours := settings.EffectiveMonthlyHours()

	computations := computeSavingsRows(rows, settings, windowHours, monthlyHours)
	resp := krrResponse{
		From:                from,
		To:                  to,
		WindowHours:         windowHours,
		CoverageHours:       coverageHours,
		Step:                krr.DefaultStep(to.Sub(from)).String(),
		Currency:            s.cfg.Currency,
		CPUPercentile:       cpuPercentile,
		MemoryBufferPercent: memoryBuffer,
		PointsRequired:      pointsRequired,
		OOMBumpUpRatio:      oomRatio,
		OOMMinBumpUpBytes:   oomMinBump,
		Recommendations:     make([]krrWorkloadView, 0, len(computations)),
		Warnings:            []string{},
	}
	if step > 0 {
		resp.Step = step.String()
	}

	lanes := s.krrClusters(clusterFilter)
	if len(lanes) == 0 && len(clusterFilter) == 0 {
		resp.Warnings = append(resp.Warnings, "no cluster has prometheus_url configured; KRR cross-check is unavailable")
	}
	for _, name := range clusterFilter {
		lane, ok := s.clusterLane(name)
		if !ok {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("cluster %q is not configured in collector.clusters", name))
			continue
		}
		if strings.TrimSpace(lane.PrometheusURL) == "" {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("cluster %q has no prometheus_url configured", name))
		}
	}

	type laneRun struct {
		lane      config.ClusterConfig
		check     krr.Check
		series    *krr.WorkloadSeries
		seriesErr error
		err       error
	}
	runs := make([]laneRun, 0, len(lanes))
	seenLane := make(map[string]bool)
	for _, lane := range lanes {
		if seenLane[lane.ID()] {
			continue
		}
		seenLane[lane.ID()] = true
		runs = append(runs, laneRun{lane: lane})
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range runs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			lane := runs[i].lane
			headers := make(map[string]string, len(lane.PrometheusHeaders)+1)
			for key, value := range lane.PrometheusHeaders {
				headers[key] = value
			}
			if lane.PrometheusTenant != "" {
				if _, ok := headers["X-Scope-OrgID"]; !ok {
					headers["X-Scope-OrgID"] = lane.PrometheusTenant
				}
			}
			client, err := krr.NewPrometheusClient(lane.PrometheusURL, lane.PrometheusToken, headers, lane.Timeout.Std())
			if err != nil {
				runs[i].err = err
				return
			}
			engine := krr.NewEngine(client, lane.ID(), lane.PrometheusClusterLabel)
			options := krr.Options{
				From:                from,
				To:                  to,
				CPUPercentile:       cpuPercentile,
				MemoryBufferPercent: memoryBuffer,
				PointsRequired:      pointsRequired,
				Step:                step,
				OOMBumpUpRatio:      oomRatio,
				OOMMinBumpUpBytes:   oomMinBump,
			}
			runs[i].check, runs[i].err = engine.Run(r.Context(), options)
			if runs[i].err == nil && workloadFilter != "" {
				series, seriesErr := engine.Series(r.Context(), options, namespaceFilter, workloadFilter, kindFilter)
				if seriesErr != nil {
					runs[i].seriesErr = seriesErr
				} else {
					runs[i].series = &series
				}
			}
		}(i)
	}
	wg.Wait()

	krrByKey := make(map[krrRecKey]krr.Recommendation)
	krrLoose := make(map[krrRecKey]krr.Recommendation)
	costLoose := make(map[krrRecKey]bool)
	for _, run := range runs {
		lane := run.lane
		if run.err != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("%s: %v", lane.ID(), run.err))
			continue
		}
		if run.series != nil && resp.Series == nil {
			resp.Series = run.series
		}
		if run.seriesErr != nil {
			resp.Warnings = append(resp.Warnings, fmt.Sprintf("%s: series: %v", lane.ID(), run.seriesErr))
		}
		resp.Step = run.check.Step
		resp.Warnings = append(resp.Warnings, prefixWarnings(lane.ID(), run.check.Warnings)...)
		for _, rec := range run.check.Recommendations {
			if !matchesScope(rec.Namespace, rec.Workload, rec.WorkloadKind) {
				continue
			}
			key := krrRecKey{cluster: lane.ID(), namespace: rec.Namespace, workload: rec.Workload, kind: rec.WorkloadKind}
			krrByKey[key] = rec
			loose := krrRecKey{cluster: lane.ID(), namespace: rec.Namespace, workload: rec.Workload}
			if _, ok := krrLoose[loose]; !ok {
				krrLoose[loose] = rec
			}
		}
	}

	for _, comp := range computations {
		rec := comp.Recommendation
		if !matchesScope(rec.Namespace, rec.Workload, rec.WorkloadKind) {
			continue
		}
		rowKey := krrRecKey{cluster: rec.Cluster, namespace: rec.Namespace, workload: rec.Workload, kind: rec.WorkloadKind}
		loose := krrRecKey{cluster: rec.Cluster, namespace: rec.Namespace, workload: rec.Workload}
		costLoose[loose] = true
		krrRec, ok := krrByKey[rowKey]
		if !ok {
			krrRec, ok = krrLoose[loose]
		}
		if !ok && comp.MonthlySavingsRaw < settings.MinMonthlySavings {
			continue
		}
		view := krrWorkloadView{
			Type:                    rec.Type,
			Cluster:                 rec.Cluster,
			Namespace:               rec.Namespace,
			Workload:                rec.Workload,
			WorkloadKind:            rec.WorkloadKind,
			CurrentCPUCores:         rec.CurrentCPUCores,
			UsageCPUCores:           rec.UsageCPUCores,
			OpenCostTargetCPUCores:  rec.TargetCPUCores,
			CurrentRAMBytes:         rec.CurrentRAMBytes,
			UsageRAMBytes:           rec.UsageRAMBytes,
			OpenCostTargetRAMBytes:  rec.TargetRAMBytes,
			OpenCostMonthlySavings:  rec.MonthlySavings,
			WindowCost:              rec.WindowCost,
			CPUEfficiency:           rec.CPUEfficiency,
			RAMEfficiency:           rec.RAMEfficiency,
			CostAvailable:           true,
			Match:                   "missing",
			PotentialMonthlySavings: rec.MonthlySavings,
		}
		resp.OpenCostMonthlySavings += rec.MonthlySavings
		if ok {
			view.KRRCPUCores = krrRec.CPUCores
			view.KRRCPUAvailable = krrRec.CPUValid
			view.KRRRAMBytes = krrRec.RAMBytes
			view.KRRRAMAvailable = krrRec.RAMValid
			view.KRROOMKilled = krrRec.OOMKilled
			view.KRROOMContainers = krrRec.OOMContainers
			view.KRRPods = krrRec.Pods
			view.KRRContainers = krrRec.Containers
			view.KRRCPUPoints = krrRec.CPUPoints
			view.KRRRAMPoints = krrRec.RAMPoints
			if krrRec.CPUValid {
				if krrRec.CPUCores > comp.CurrentCPUCores {
					view.KRRCPUIncrease = true
				} else {
					krrSavings := (comp.CurrentCPUCores - krrRec.CPUCores) * comp.Hours * comp.CPUPricePerCoreHour * comp.MonthlyFactor
					if krrSavings > 0 {
						view.KRRCPUMonthlySavings = round(krrSavings, 2)
					}
				}
			}
			if krrRec.RAMValid {
				if krrRec.RAMBytes > comp.CurrentRAMBytes {
					view.KRRRAMIncrease = true
				} else {
					krrSavings := (comp.CurrentRAMBytes - krrRec.RAMBytes) * comp.Hours * comp.RAMPricePerByteHour * comp.MonthlyFactor
					if krrSavings > 0 {
						view.KRRRAMMonthlySavings = round(krrSavings, 2)
					}
				}
			}
			view.KRRMonthlySavings = round(view.KRRCPUMonthlySavings+view.KRRRAMMonthlySavings, 2)
			view.Match = compareTargets(view, comp)
			view.PotentialMonthlySavings = math.Max(view.OpenCostMonthlySavings, view.KRRMonthlySavings)
		}
		resp.KRRMonthlySavings += view.KRRMonthlySavings
		resp.TotalMonthlySavings += view.PotentialMonthlySavings
		resp.Recommendations = append(resp.Recommendations, view)
	}

	unmatched := 0
	for key := range krrByKey {
		loose := krrRecKey{cluster: key.cluster, namespace: key.namespace, workload: key.workload}
		if !costLoose[loose] {
			unmatched++
		}
	}
	for _, view := range resp.Recommendations {
		resp.Summary.Workloads++
		if view.Match == "missing" {
			resp.Summary.Missing++
			continue
		}
		resp.Summary.KRRCovered++
		switch view.Match {
		case "agree":
			resp.Summary.Agree++
		case "krr-lower":
			resp.Summary.KRRLower++
		case "opencost-lower":
			resp.Summary.OpenCostLow++
		case "mixed":
			resp.Summary.Mixed++
		}
		if view.KRROOMKilled {
			resp.Summary.OOMKilled++
		}
	}
	resp.Summary.KRRUnmatched = unmatched
	if unmatched > 0 {
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("%d KRR recommendations had no matching cost row; check workload owner labels or the selected window", unmatched))
	}
	if resp.Summary.OOMKilled > 0 {
		resp.Warnings = append(resp.Warnings, fmt.Sprintf("%d workloads had OOMKilled containers; RAM targets include VPA-style OOM bumps (ratio %.2f, min %.0f bytes)", resp.Summary.OOMKilled, oomRatio, oomMinBump))
	}
	sort.Slice(resp.Recommendations, func(i, j int) bool {
		a, b := resp.Recommendations[i], resp.Recommendations[j]
		if a.PotentialMonthlySavings != b.PotentialMonthlySavings {
			return a.PotentialMonthlySavings > b.PotentialMonthlySavings
		}
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Workload < b.Workload
	})
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) clusterLane(name string) (config.ClusterConfig, bool) {
	for _, lane := range s.clusters {
		if lane.Name == name || lane.ClusterID == name || lane.ID() == name {
			return lane, true
		}
	}
	return config.ClusterConfig{}, false
}

func (s *Server) krrClusters(filter []string) []config.ClusterConfig {
	wanted := make(map[string]bool, len(filter))
	for _, name := range filter {
		wanted[name] = true
	}
	out := make([]config.ClusterConfig, 0, len(s.clusters))
	for _, lane := range s.clusters {
		if strings.TrimSpace(lane.PrometheusURL) == "" {
			continue
		}
		if len(wanted) > 0 && !wanted[lane.Name] && !wanted[lane.ClusterID] && !wanted[lane.ID()] {
			continue
		}
		out = append(out, lane)
	}
	return out
}

func compareTargets(view krrWorkloadView, comp savingsComputation) string {
	lower := false
	higher := false
	if view.KRRCPUAvailable {
		if view.KRRCPUCores < comp.OpenCostTargetCPU*0.95 {
			lower = true
		} else if view.KRRCPUCores > comp.OpenCostTargetCPU*1.05 {
			higher = true
		}
	}
	if view.KRRRAMAvailable {
		if view.KRRRAMBytes < comp.OpenCostTargetRAM*0.95 {
			lower = true
		} else if view.KRRRAMBytes > comp.OpenCostTargetRAM*1.05 {
			higher = true
		}
	}
	switch {
	case lower && higher:
		return "mixed"
	case lower:
		return "krr-lower"
	case higher:
		return "opencost-lower"
	default:
		return "agree"
	}
}

func prefixWarnings(cluster string, warnings []string) []string {
	out := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		out = append(out, cluster+": "+warning)
	}
	return out
}

func floatParam(p url.Values, key string, fallback, min, max float64) float64 {
	raw := strings.TrimSpace(p.Get(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil || value < min || value > max {
		return fallback
	}
	return value
}

func intParam(p url.Values, key string, fallback, min, max int) int {
	raw := strings.TrimSpace(p.Get(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		return fallback
	}
	return value
}
