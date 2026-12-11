package api

import (
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/storage/clickhouse"
	volusage "github.com/slim/kubeco/internal/volumes"
)

type efficiencyRow struct {
	Groups              map[string]string `json:"groups"`
	TotalCost           float64           `json:"totalCost"`
	WasteCost           float64           `json:"wasteCost"`
	CPUCost             float64           `json:"cpuCost"`
	RAMCost             float64           `json:"ramCost"`
	CPURequestHours     float64           `json:"cpuRequestHours"`
	CPUUsageHours       float64           `json:"cpuUsageHours"`
	RAMRequestByteHours float64           `json:"ramRequestByteHours"`
	RAMUsageByteHours   float64           `json:"ramUsageByteHours"`
	CurrentCPUCores     float64           `json:"currentCpuCores"`
	UsageCPUCores       float64           `json:"usageCpuCores"`
	TargetCPUCores      float64           `json:"targetCpuCores"`
	CurrentRAMBytes     float64           `json:"currentRamBytes"`
	UsageRAMBytes       float64           `json:"usageRamBytes"`
	TargetRAMBytes      float64           `json:"targetRamBytes"`
	CPUEfficiency       float64           `json:"cpuEfficiency"`
	RAMEfficiency       float64           `json:"ramEfficiency"`
	TotalEfficiency     float64           `json:"totalEfficiency"`
	CoverageHours       float64           `json:"coverageHours"`
}

type efficiencyResponse struct {
	From                 time.Time       `json:"from"`
	To                   time.Time       `json:"to"`
	WindowHours          float64         `json:"windowHours"`
	CoverageHours        float64         `json:"coverageHours"`
	Currency             string          `json:"currency"`
	TotalCost            float64         `json:"totalCost"`
	WorkloadCost         float64         `json:"workloadCost"`
	TotalSpend           float64         `json:"totalSpend"`
	TotalWaste           float64         `json:"totalWaste"`
	WorkloadWaste        float64         `json:"workloadWaste"`
	NonStorageWaste      float64         `json:"nonStorageWaste"`
	IdleCost             float64         `json:"idleCost"`
	UnallocatedCost      float64         `json:"unallocatedCost"`
	SharedCost           float64         `json:"sharedCost"`
	ExternalCost         float64         `json:"externalCost"`
	CPUEfficiency        float64         `json:"cpuEfficiency"`
	RAMEfficiency        float64         `json:"ramEfficiency"`
	WorkloadEfficiency   float64         `json:"workloadEfficiency"`
	OverallEfficiency    float64         `json:"overallEfficiency"`
	TotalEfficiency      float64         `json:"totalEfficiency"`
	PVWasteCost          float64         `json:"pvWasteCost"`
	PVWasteCount         int             `json:"pvWasteCount"`
	PVWasteCapacityBytes float64         `json:"pvWasteCapacityBytes"`
	PVWasteMonthlyCost   float64         `json:"pvWasteMonthlyCost"`
	PVWaste              []model.PVWaste `json:"pvWaste"`
	PVWasteLimit         int             `json:"pvWasteLimit"`
	PVWasteOffset        int             `json:"pvWasteOffset"`
	PVWasteSort          string          `json:"pvWasteSort"`
	PVWasteOrder         string          `json:"pvWasteOrder"`
	Rows                 []efficiencyRow `json:"rows"`
	TotalRows            int             `json:"totalRows"`
	Limit                int             `json:"limit"`
	Offset               int             `json:"offset"`
	Sort                 string          `json:"sort"`
	Order                string          `json:"order"`
}

func (s *Server) handleEfficiency(w http.ResponseWriter, r *http.Request) {
	q, err := s.costQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	q.ExcludeSystem = true
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "efficiency query failed", err)
		return
	}
	rows = mergeCostRows(rows)
	windowHours := q.To.Sub(q.From).Hours()
	if windowHours <= 0 {
		windowHours = 1
	}
	coverageHours := maxCoverageHours(rows, windowHours)
	idle, err := s.namespaceCost(r, q, "__idle__")
	if err != nil {
		writeError(w, http.StatusBadGateway, "idle query failed", err)
		return
	}
	unallocated, err := s.namespaceCost(r, q, "__unallocated__")
	if err != nil {
		writeError(w, http.StatusBadGateway, "unallocated query failed", err)
		return
	}
	savingsSettings, err := s.store.GetSavingsSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings settings query failed", err)
		return
	}
	monthlyHours := savingsSettings.EffectiveMonthlyHours()
	monthlyFactor := monthlyHours / coverageHours
	pvPage := parsePageValues(r.URL.Query(), "pv", "monthlyCost", "desc", []string{
		"claimName", "namespace", "pv", "cluster", "storageClass", "capacityBytes", "cost", "monthlyCost",
	}, 25)
	pvWaste, err := s.store.QueryPVWaste(r.Context(), q, clickhouse.PVWasteOptions{
		Query:         r.URL.Query().Get("pvQ"),
		Limit:         pvPage.Limit,
		Offset:        pvPage.Offset,
		Sort:          pvPage.Sort,
		Order:         pvPage.Order,
		MonthlyHours:  monthlyHours,
		MonthlyFactor: monthlyFactor,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "pv waste query failed", err)
		return
	}
	pvWasteCost := pvWaste.TotalCost

	resp := efficiencyResponse{
		From:                 q.From,
		To:                   q.To,
		WindowHours:          windowHours,
		CoverageHours:        coverageHours,
		Currency:             s.cfg.Currency,
		IdleCost:             idle,
		UnallocatedCost:      unallocated,
		PVWasteCost:          pvWasteCost,
		PVWasteCount:         pvWaste.TotalRows,
		PVWasteCapacityBytes: pvWaste.TotalCapacityBytes,
		PVWasteMonthlyCost:   pvWaste.TotalMonthlyCost,
		PVWaste:              pvWaste.Rows,
		PVWasteLimit:         pvPage.Limit,
		PVWasteOffset:        pvPage.Offset,
		PVWasteSort:          pvPage.Sort,
		PVWasteOrder:         pvPage.Order,
		Rows:                 make([]efficiencyRow, 0, len(rows)),
	}
	var cpuReq, cpuUse, ramReq, ramUse, cpuCost, ramCost, rowWaste float64
	for _, row := range rows {
		if isSystemGroup(row.Groups) {
			continue
		}
		resp.TotalCost += row.TotalCost
		resp.SharedCost += row.SharedCost
		resp.ExternalCost += row.ExternalCost
		cpuReq += row.CPURequestHours
		cpuUse += row.CPUUsageHours
		ramReq += row.RAMRequestByteHours
		ramUse += row.RAMUsageByteHours
		cpuCost += row.CPUCost
		ramCost += row.RAMCost
		waste := wasteFor(row)
		rowWaste += waste
		rowHours := effectiveHours(row, windowHours)
		cpuReqCores := row.CPURequestHours / rowHours
		cpuUseCores := row.CPUUsageHours / rowHours
		ramReqBytes := row.RAMRequestByteHours / rowHours
		ramUseBytes := row.RAMUsageByteHours / rowHours
		headroom := 1 + savingsSettings.TargetHeadroomPercent/100
		resp.Rows = append(resp.Rows, efficiencyRow{
			Groups:              row.Groups,
			TotalCost:           row.TotalCost,
			WasteCost:           waste,
			CPUCost:             row.CPUCost,
			RAMCost:             row.RAMCost,
			CPURequestHours:     row.CPURequestHours,
			CPUUsageHours:       row.CPUUsageHours,
			RAMRequestByteHours: row.RAMRequestByteHours,
			RAMUsageByteHours:   row.RAMUsageByteHours,
			CurrentCPUCores:     cpuReqCores,
			UsageCPUCores:       cpuUseCores,
			TargetCPUCores:      cpuUseCores * headroom,
			CurrentRAMBytes:     ramReqBytes,
			UsageRAMBytes:       ramUseBytes,
			TargetRAMBytes:      ramUseBytes * headroom,
			CPUEfficiency:       row.CPUEfficiency,
			RAMEfficiency:       row.RAMEfficiency,
			TotalEfficiency:     row.TotalEfficiency,
			CoverageHours:       rowHours,
		})
	}
	workloadCPU, workloadRAM, workloadEfficiency := model.ComputeEfficiency(cpuUse, cpuReq, ramUse, ramReq, cpuCost, ramCost)
	resp.WorkloadCost = resp.TotalCost
	resp.TotalSpend = resp.TotalCost + idle + unallocated
	resp.CPUEfficiency = workloadCPU
	resp.RAMEfficiency = workloadRAM
	resp.WorkloadEfficiency = workloadEfficiency
	resp.WorkloadWaste = math.Max(0, (1-resp.CPUEfficiency)*cpuCost+(1-resp.RAMEfficiency)*ramCost)
	resp.NonStorageWaste = resp.WorkloadWaste + idle + unallocated
	resp.TotalWaste = resp.NonStorageWaste + pvWasteCost
	resp.TotalEfficiency = resp.WorkloadEfficiency
	resp.OverallEfficiency = computeOverallEfficiency(resp.TotalSpend, resp.NonStorageWaste)
	if rowWaste > 0 && resp.WorkloadWaste > 0 && math.Abs(rowWaste-resp.WorkloadWaste) > 0.0000001 {
		scale := resp.WorkloadWaste / rowWaste
		for i := range resp.Rows {
			resp.Rows[i].WasteCost *= scale
		}
	}
	page := parsePage(r, "wasteCost", "desc", []string{
		"name", "totalCost", "wasteCost", "cpuCost", "ramCost",
		"cpuEfficiency", "ramEfficiency", "totalEfficiency",
		"cpuRequestHours", "cpuUsageHours", "ramRequestHours", "ramUsageHours",
	}, 25)
	sortEfficiencyRows(resp.Rows, page.Sort, page.Order)
	resp.TotalRows = len(resp.Rows)
	start, end := page.bounds(resp.TotalRows)
	resp.Rows = resp.Rows[start:end]
	resp.Limit, resp.Offset, resp.Sort, resp.Order = page.Limit, page.Offset, page.Sort, page.Order
	writeJSON(w, http.StatusOK, resp)
}

func effectiveHours(row model.CostBucket, fallback float64) float64 {
	hours := row.CoverageHours
	if hours <= 0 {
		hours = fallback
	}
	if fallback > 0 && hours > fallback {
		hours = fallback
	}
	if hours <= 0 {
		hours = 1
	}
	return hours
}

func maxCoverageHours(rows []model.CostBucket, fallback float64) float64 {
	var max float64
	for _, row := range rows {
		if hours := effectiveHours(row, fallback); hours > max {
			max = hours
		}
	}
	if max <= 0 {
		return fallback
	}
	return max
}

func (s *Server) namespaceCost(r *http.Request, q model.CostQuery, namespace string) (float64, error) {
	sub := q
	sub.Namespaces = []string{namespace}
	sub.GroupBy = nil
	sub.ExcludeSystem = false
	rows, err := s.store.QueryCosts(r.Context(), sub)
	if err != nil {
		return 0, err
	}
	var total float64
	for _, row := range rows {
		total += row.TotalCost
	}
	return total, nil
}

type nodesResponse struct {
	From      time.Time         `json:"from"`
	To        time.Time         `json:"to"`
	Currency  string            `json:"currency"`
	Nodes     []model.NodeAsset `json:"nodes"`
	TotalCost float64           `json:"totalCost"`
	TotalPods int               `json:"totalPods"`
	TotalRows int               `json:"totalRows"`
	Limit     int               `json:"limit"`
	Offset    int               `json:"offset"`
	Sort      string            `json:"sort"`
	Order     string            `json:"order"`
}

func (s *Server) handleNodes(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	from, to, err := parseRange(p, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid range", err)
		return
	}
	settings, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion query failed", err)
		return
	}
	nodes, err := s.store.QueryNodes(r.Context(), from, to, splitList(p["cluster"]), settings)
	if err != nil {
		writeError(w, http.StatusBadGateway, "node query failed", err)
		return
	}
	page := parsePage(r, "totalCost", "desc", []string{
		"name", "cluster", "podCount", "totalCost", "cpuCost", "ramCost",
		"cpuEfficiency", "ramEfficiency",
	}, 25)
	sortNodeAssets(nodes, page.Sort, page.Order)
	var totalCost float64
	var totalPods int
	for _, node := range nodes {
		totalCost += node.TotalCost
		totalPods += node.PodCount
	}
	totalRows := len(nodes)
	start, end := page.bounds(totalRows)
	writeJSON(w, http.StatusOK, nodesResponse{
		From:      from,
		To:        to,
		Currency:  s.cfg.Currency,
		Nodes:     nodes[start:end],
		TotalCost: totalCost,
		TotalPods: totalPods,
		TotalRows: totalRows,
		Limit:     page.Limit,
		Offset:    page.Offset,
		Sort:      page.Sort,
		Order:     page.Order,
	})
}

type pvsResponse struct {
	From               time.Time       `json:"from"`
	To                 time.Time       `json:"to"`
	Currency           string          `json:"currency"`
	PVs                []model.PVAsset `json:"pvs"`
	TotalCost          float64         `json:"totalCost"`
	TotalCapacityBytes float64         `json:"totalCapacityBytes"`
	TotalByteHours     float64         `json:"totalByteHours"`
	TotalUsedBytes     float64         `json:"totalUsedBytes"`
	TotalUsageCapacity float64         `json:"totalUsageCapacityBytes"`
	UsageVolumes       int             `json:"usageVolumes"`
	UsageWarnings      []string        `json:"usageWarnings"`
	TotalRows          int             `json:"totalRows"`
	Limit              int             `json:"limit"`
	Offset             int             `json:"offset"`
	Sort               string          `json:"sort"`
	Order              string          `json:"order"`
}

func (s *Server) handlePVs(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	from, to, err := parseRange(p, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid range", err)
		return
	}
	settings, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion query failed", err)
		return
	}
	volumes, err := s.store.QueryPVs(r.Context(), from, to, splitList(p["cluster"]), settings)
	if err != nil {
		writeError(w, http.StatusBadGateway, "pv query failed", err)
		return
	}
	usage := map[volusage.Key]volusage.Usage(nil)
	usageWarnings := []string{}
	usageVolumes := 0
	var totalUsed, totalUsageCapacity float64
	if len(volumes) > 0 {
		usage, usageWarnings = s.volumeUsage(r.Context(), splitList(p["cluster"]))
		if len(usage) > 0 {
			usageVolumes, totalUsed, totalUsageCapacity = enrichPVUsage(volumes, usage)
		}
	}
	page := parsePage(r, "cost", "desc", []string{
		"name", "claimName", "namespace", "cluster", "storageClass",
		"podCount", "capacityBytes", "usedBytes", "usageRatio", "byteHours", "cost",
	}, 25)
	sortPVAssets(volumes, page.Sort, page.Order)
	var totalCost, totalCapacity, totalByteHours float64
	for _, volume := range volumes {
		totalCost += volume.Cost
		totalCapacity += volume.CapacityBytes
		totalByteHours += volume.ByteHours
	}
	totalRows := len(volumes)
	start, end := page.bounds(totalRows)
	writeJSON(w, http.StatusOK, pvsResponse{
		From:               from,
		To:                 to,
		Currency:           s.cfg.Currency,
		PVs:                volumes[start:end],
		TotalCost:          totalCost,
		TotalCapacityBytes: totalCapacity,
		TotalByteHours:     totalByteHours,
		TotalUsedBytes:     totalUsed,
		TotalUsageCapacity: totalUsageCapacity,
		UsageVolumes:       usageVolumes,
		UsageWarnings:      usageWarnings,
		TotalRows:          totalRows,
		Limit:              page.Limit,
		Offset:             page.Offset,
		Sort:               page.Sort,
		Order:              page.Order,
	})
}

type recommendation struct {
	Type            string  `json:"type"`
	Cluster         string  `json:"cluster"`
	Namespace       string  `json:"namespace"`
	Workload        string  `json:"workload"`
	WorkloadKind    string  `json:"workloadKind,omitempty"`
	CurrentCPUCores float64 `json:"currentCpuCores"`
	UsageCPUCores   float64 `json:"usageCpuCores"`
	TargetCPUCores  float64 `json:"targetCpuCores"`
	CurrentRAMBytes float64 `json:"currentRamBytes"`
	UsageRAMBytes   float64 `json:"usageRamBytes"`
	TargetRAMBytes  float64 `json:"targetRamBytes"`
	CPUEfficiency   float64 `json:"cpuEfficiency"`
	RAMEfficiency   float64 `json:"ramEfficiency"`
	WindowCost      float64 `json:"windowCost"`
	MonthlySavings  float64 `json:"monthlySavings"`
}

type commitmentView struct {
	Name            string  `json:"name"`
	Provider        string  `json:"provider"`
	ScopeType       string  `json:"scopeType"`
	ScopeValue      string  `json:"scopeValue"`
	DiscountPercent float64 `json:"discountPercent"`
	StartDate       string  `json:"startDate,omitempty"`
	EndDate         string  `json:"endDate,omitempty"`
	Active          bool    `json:"active"`
}

type savingsResponse struct {
	From                  time.Time        `json:"from"`
	To                    time.Time        `json:"to"`
	Currency              string           `json:"currency"`
	WindowHours           float64          `json:"windowHours"`
	CoverageHours         float64          `json:"coverageHours"`
	TotalCost             float64          `json:"totalCost"`
	IdleCost              float64          `json:"idleCost"`
	IdleMonthlySavings    float64          `json:"idleMonthlySavings"`
	PVWasteMonthlySavings float64          `json:"pvWasteMonthlySavings"`
	PVWaste               []model.PVWaste  `json:"pvWaste"`
	Commitments           []commitmentView `json:"commitments"`
	TotalMonthlySavings   float64          `json:"totalMonthlySavings"`
	Recommendations       []recommendation `json:"recommendations"`
	TotalRows             int              `json:"totalRows"`
	Limit                 int              `json:"limit"`
	Offset                int              `json:"offset"`
	Sort                  string           `json:"sort"`
	Order                 string           `json:"order"`
}

func pvWasteMonthly(row model.PVWaste, monthlyFactor, monthlyHours float64) float64 {
	if row.PricePerGBHour > 0 {
		return row.CapacityBytes / (1024 * 1024 * 1024) * row.PricePerGBHour * monthlyHours
	}
	return row.Cost * monthlyFactor
}

type savingsComputation struct {
	Recommendation      recommendation
	MonthlySavingsRaw   float64
	CurrentCPUCores     float64
	CurrentRAMBytes     float64
	OpenCostTargetCPU   float64
	OpenCostTargetRAM   float64
	CPUPricePerCoreHour float64
	RAMPricePerByteHour float64
	Hours               float64
	MonthlyFactor       float64
}

func computeSavingsRows(rows []model.CostBucket, settings model.SavingsSettings, windowHours, monthlyHours float64) []savingsComputation {
	out := make([]savingsComputation, 0, len(rows))
	for _, row := range rows {
		if isSystemGroup(row.Groups) {
			continue
		}
		rowHours := effectiveHours(row, windowHours)
		rowMonthlyFactor := monthlyHours / rowHours
		cpuReqCores := row.CPURequestHours / rowHours
		cpuUseCores := row.CPUUsageHours / rowHours
		ramReqBytes := row.RAMRequestByteHours / rowHours
		ramUseBytes := row.RAMUsageByteHours / rowHours

		var savings float64
		kind := "rightsize"
		if cpuReqCores > 0 && cpuUseCores < settings.AbandonedCPUThresholdCores && ramUseBytes < settings.AbandonedRAMThresholdBytes {
			savings = row.TotalCost
			kind = "abandoned"
		} else {
			cpuPrice := 0.0
			if row.CPURequestHours > 0 {
				cpuPrice = row.CPUCost / row.CPURequestHours
			}
			ramPrice := 0.0
			if row.RAMRequestByteHours > 0 {
				ramPrice = row.RAMCost / row.RAMRequestByteHours
			}
			headroom := 1 + settings.TargetHeadroomPercent/100
			deadband := 1 + settings.DeadbandPercent/100
			targetCPU := cpuUseCores * headroom
			targetRAM := ramUseBytes * headroom
			if cpuReqCores > targetCPU*deadband {
				savings += (cpuReqCores - targetCPU) * rowHours * cpuPrice
			}
			if ramReqBytes > targetRAM*deadband {
				savings += (ramReqBytes - targetRAM) * rowHours * ramPrice
			}
		}
		monthlySavings := savings * rowMonthlyFactor
		cpuPrice := 0.0
		if row.CPURequestHours > 0 {
			cpuPrice = row.CPUCost / row.CPURequestHours
		}
		ramPrice := 0.0
		if row.RAMRequestByteHours > 0 {
			ramPrice = row.RAMCost / row.RAMRequestByteHours
		}
		headroom := 1 + settings.TargetHeadroomPercent/100
		rec := recommendation{
			Type:            kind,
			Cluster:         row.Groups["cluster"],
			Namespace:       row.Groups["namespace"],
			Workload:        row.Groups["workload"],
			WorkloadKind:    row.Groups["workload_kind"],
			CurrentCPUCores: round(cpuReqCores, 3),
			UsageCPUCores:   round(cpuUseCores, 3),
			TargetCPUCores:  round(math.Max(cpuUseCores*headroom, 0), 3),
			CurrentRAMBytes: round(ramReqBytes, 0),
			UsageRAMBytes:   round(ramUseBytes, 0),
			TargetRAMBytes:  round(math.Max(ramUseBytes*headroom, 0), 0),
			CPUEfficiency:   row.CPUEfficiency,
			RAMEfficiency:   row.RAMEfficiency,
			WindowCost:      round(row.TotalCost, 2),
			MonthlySavings:  round(monthlySavings, 2),
		}
		out = append(out, savingsComputation{
			Recommendation:      rec,
			MonthlySavingsRaw:   monthlySavings,
			CurrentCPUCores:     cpuReqCores,
			CurrentRAMBytes:     ramReqBytes,
			OpenCostTargetCPU:   math.Max(cpuUseCores*headroom, 0),
			OpenCostTargetRAM:   math.Max(ramUseBytes*headroom, 0),
			CPUPricePerCoreHour: cpuPrice,
			RAMPricePerByteHour: ramPrice,
			Hours:               rowHours,
			MonthlyFactor:       rowMonthlyFactor,
		})
	}
	return out
}

func (s *Server) handleSavings(w http.ResponseWriter, r *http.Request) {
	q, err := s.costQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	q.GroupBy = []string{"cluster", "namespace", "workload", "workload_kind"}
	q.ExcludeSystem = true
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings query failed", err)
		return
	}
	rows = mergeCostRows(rows)
	savingsSettings, err := s.store.GetSavingsSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings settings query failed", err)
		return
	}
	windowHours := q.To.Sub(q.From).Hours()
	if windowHours <= 0 {
		windowHours = 1
	}
	coverageHours := maxCoverageHours(rows, windowHours)
	monthlyHours := savingsSettings.EffectiveMonthlyHours()
	coverageMonthlyFactor := monthlyHours / coverageHours

	idleCost, err := s.namespaceCost(r, q, "__idle__")
	if err != nil {
		writeError(w, http.StatusBadGateway, "idle query failed", err)
		return
	}
	pvWasteResult, err := s.store.QueryPVWaste(r.Context(), q, clickhouse.PVWasteOptions{
		MonthlyHours:  monthlyHours,
		MonthlyFactor: coverageMonthlyFactor,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "pv waste query failed", err)
		return
	}
	pvWaste := pvWasteResult.Rows
	pvWasteMonthlySavings := pvWasteResult.TotalMonthlyCost
	commitments := make([]commitmentView, 0, len(savingsSettings.Commitments))
	for _, c := range savingsSettings.Commitments {
		commitments = append(commitments, commitmentView{
			Name: c.Name, Provider: c.Provider, ScopeType: c.ScopeType, ScopeValue: c.ScopeValue,
			DiscountPercent: c.DiscountPercent, StartDate: c.StartDate, EndDate: c.EndDate,
			Active: c.ActiveAt(q.To),
		})
	}

	resp := savingsResponse{
		From:                  q.From,
		To:                    q.To,
		Currency:              s.cfg.Currency,
		WindowHours:           windowHours,
		CoverageHours:         coverageHours,
		IdleCost:              idleCost,
		IdleMonthlySavings:    idleCost * coverageMonthlyFactor,
		PVWasteMonthlySavings: pvWasteMonthlySavings,
		PVWaste:               pvWaste,
		Commitments:           commitments,
		Recommendations:       make([]recommendation, 0, len(rows)),
	}
	for _, row := range rows {
		if isSystemGroup(row.Groups) {
			continue
		}
		resp.TotalCost += row.TotalCost
	}
	for _, computation := range computeSavingsRows(rows, savingsSettings, windowHours, monthlyHours) {
		if computation.MonthlySavingsRaw < savingsSettings.MinMonthlySavings {
			continue
		}
		resp.Recommendations = append(resp.Recommendations, computation.Recommendation)
	}
	page := parsePage(r, "monthlySavings", "desc", []string{
		"name", "monthlySavings", "windowCost", "currentCpuCores", "usageCpuCores",
		"currentRamBytes", "usageRamBytes",
	}, 25)
	sortRecommendations(resp.Recommendations, page.Sort, page.Order)
	resp.TotalRows = len(resp.Recommendations)
	for _, rec := range resp.Recommendations {
		resp.TotalMonthlySavings += rec.MonthlySavings
	}
	resp.TotalMonthlySavings += resp.PVWasteMonthlySavings
	start, end := page.bounds(resp.TotalRows)
	resp.Recommendations = resp.Recommendations[start:end]
	resp.Limit, resp.Offset, resp.Sort, resp.Order = page.Limit, page.Offset, page.Sort, page.Order
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleLabelKeys(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	from, to, err := parseRange(p, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid range", err)
		return
	}
	page := parsePage(r, "cost", "desc", []string{"name", "cost", "pods"}, 50)
	exclusions, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion query failed", err)
		return
	}
	keys, err := s.store.LabelKeys(r.Context(), from, to, splitList(p["cluster"]), clickhouse.ValueListOptions{
		Query: p.Get("q"), Limit: page.Limit, Offset: page.Offset, Sort: page.Sort, Order: page.Order,
		Exclusions: exclusions,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "label query failed", err)
		return
	}
	if p.Get("includeHidden") != "true" {
		settings, err := s.store.GetLabelSettings(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, "label settings query failed", err)
			return
		}
		keys = filterLabelKeys(keys, settings)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "keys": keys,
		"limit": page.Limit, "offset": page.Offset, "sort": page.Sort, "order": page.Order,
	})
}

func (s *Server) handleLabelValues(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	key := p.Get("key")
	if key == "" {
		writeError(w, http.StatusBadRequest, "invalid query", fmt.Errorf("key is required"))
		return
	}
	from, to, err := parseRange(p, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid range", err)
		return
	}
	page := parsePage(r, "cost", "desc", []string{"name", "cost", "pods"}, 20)
	exclusions, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion query failed", err)
		return
	}
	values, err := s.store.LabelValues(r.Context(), key, from, to, splitList(p["cluster"]), clickhouse.ValueListOptions{
		Query: p.Get("q"), Limit: page.Limit, Offset: page.Offset, Sort: page.Sort, Order: page.Order,
		Exclusions: exclusions,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, "label query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "key": key, "values": values,
		"limit": page.Limit, "offset": page.Offset, "sort": page.Sort, "order": page.Order,
	})
}

func (s *Server) handleFilterValues(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query()
	field := p.Get("field")
	if field == "" {
		writeError(w, http.StatusBadRequest, "invalid query", fmt.Errorf("field is required"))
		return
	}
	from, to, err := parseRange(p, time.Now().UTC())
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid range", err)
		return
	}
	page := parsePage(r, "cost", "desc", []string{"name", "cost", "pods"}, 20)
	exclusions, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion query failed", err)
		return
	}
	values, err := s.store.FilterValues(r.Context(), field, from, to, splitList(p["cluster"]), clickhouse.ValueListOptions{
		Query: p.Get("q"), Limit: page.Limit, Offset: page.Offset, Sort: page.Sort, Order: page.Order,
		Exclusions: exclusions,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "filter query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"from": from, "to": to, "field": field, "values": values,
		"limit": page.Limit, "offset": page.Offset, "sort": page.Sort, "order": page.Order,
	})
}

type ecoRow struct {
	Groups        map[string]string `json:"groups"`
	TotalCost     float64           `json:"totalCost"`
	CPUUsageHours float64           `json:"cpuUsageHours"`
	RAMGBHours    float64           `json:"ramGbHours"`
	EnergyKWh     float64           `json:"energyKwh"`
	CarbonKg      float64           `json:"carbonKg"`
	WaterLiters   float64           `json:"waterLiters"`
	TreeYears     float64           `json:"treeYears"`
}

type ecoResponse struct {
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	Currency    string    `json:"currency"`
	TotalCost   float64   `json:"totalCost"`
	EnergyKWh   float64   `json:"energyKwh"`
	CarbonKg    float64   `json:"carbonKg"`
	WaterLiters float64   `json:"waterLiters"`
	TreeYears   float64   `json:"treeYears"`
	Rows        []ecoRow  `json:"rows"`
	TotalRows   int       `json:"totalRows"`
	Limit       int       `json:"limit"`
	Offset      int       `json:"offset"`
	Sort        string    `json:"sort"`
	Order       string    `json:"order"`
}

const (
	kwhPerCPUHour        = 0.03
	kwhPerGBHourRAM      = 0.005
	gridCarbonKgPerKWh   = 0.4
	waterLitersPerKWh    = 1.8
	co2KgAbsorbedPerTree = 21.0
)

func (s *Server) handleEco(w http.ResponseWriter, r *http.Request) {
	q, err := s.costQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	if span := q.To.Sub(q.From); span > 0 {
		q.Step = span
	}
	q.ExcludeSystem = true
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "eco query failed", err)
		return
	}
	rows = mergeCostRows(rows)

	resp := ecoResponse{
		From:     q.From,
		To:       q.To,
		Currency: s.cfg.Currency,
		Rows:     make([]ecoRow, 0, len(rows)),
	}
	for _, row := range rows {
		ramGBHours := row.RAMUsageByteHours / 1e9
		energy := row.CPUUsageHours*kwhPerCPUHour + ramGBHours*kwhPerGBHourRAM
		carbon := energy * gridCarbonKgPerKWh
		water := energy * waterLitersPerKWh
		trees := carbon / co2KgAbsorbedPerTree
		resp.TotalCost += row.TotalCost
		resp.EnergyKWh += energy
		resp.CarbonKg += carbon
		resp.WaterLiters += water
		resp.TreeYears += trees
		resp.Rows = append(resp.Rows, ecoRow{
			Groups:        row.Groups,
			TotalCost:     row.TotalCost,
			CPUUsageHours: row.CPUUsageHours,
			RAMGBHours:    ramGBHours,
			EnergyKWh:     energy,
			CarbonKg:      carbon,
			WaterLiters:   water,
			TreeYears:     trees,
		})
	}
	page := parsePage(r, "carbonKg", "desc", []string{
		"name", "totalCost", "cpuUsageHours", "ramGbHours", "energyKwh",
		"carbonKg", "waterLiters", "treeYears",
	}, 25)
	sortEcoRows(resp.Rows, page.Sort, page.Order)
	resp.TotalRows = len(resp.Rows)
	start, end := page.bounds(resp.TotalRows)
	resp.Rows = resp.Rows[start:end]
	resp.Limit, resp.Offset, resp.Sort, resp.Order = page.Limit, page.Offset, page.Sort, page.Order
	writeJSON(w, http.StatusOK, resp)
}

func wasteFor(row model.CostBucket) float64 {
	return math.Max(0, (1-row.CPUEfficiency)*row.CPUCost+(1-row.RAMEfficiency)*row.RAMCost)
}

func computeOverallEfficiency(totalSpend, nonStorageWaste float64) float64 {
	if totalSpend <= 0 {
		return 0
	}
	return math.Min(1, math.Max(0, (totalSpend-nonStorageWaste)/totalSpend))
}

func isSystemGroup(groups map[string]string) bool {
	for _, key := range []string{"namespace", "workload"} {
		switch groups[key] {
		case "__idle__", "__unallocated__":
			return true
		}
	}
	return false
}

func round(v float64, places int) float64 {
	if places < 0 {
		return v
	}
	pow := math.Pow10(places)
	return math.Round(v*pow) / pow
}
