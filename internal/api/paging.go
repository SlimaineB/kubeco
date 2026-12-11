package api

import (
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/slim/kubeco/internal/model"
)

type pageParams struct {
	Limit  int
	Offset int
	Sort   string
	Order  string
}

func parsePage(r *http.Request, defSort, defOrder string, allowedSorts []string, defLimit int) pageParams {
	return parsePageValues(r.URL.Query(), "", defSort, defOrder, allowedSorts, defLimit)
}

func parsePageValues(q url.Values, prefix, defSort, defOrder string, allowedSorts []string, defLimit int) pageParams {
	p := pageParams{Limit: defLimit, Sort: defSort, Order: defOrder}
	key := func(name string) string {
		if prefix == "" {
			return name
		}
		return prefix + strings.ToUpper(name[:1]) + name[1:]
	}
	if raw := q.Get(key("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			p.Limit = n
		}
	}
	if raw := q.Get(key("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			p.Offset = n
		}
	}
	if raw := q.Get(key("sort")); raw != "" {
		for _, allowed := range allowedSorts {
			if raw == allowed {
				p.Sort = raw
				break
			}
		}
	}
	if raw := q.Get(key("order")); raw == "asc" || raw == "desc" {
		p.Order = raw
	}
	return p
}

func (p pageParams) bounds(total int) (int, int) {
	start := p.Offset
	if start > total {
		start = total
	}
	end := start + p.Limit
	if end > total {
		end = total
	}
	return start, end
}

func lessFloat(a, b float64, order string) bool {
	if order == "asc" {
		return a < b
	}
	return a > b
}

func lessString(a, b, order string) bool {
	if order == "asc" {
		return a < b
	}
	return a > b
}

func sortCostBuckets(rows []model.CostBucket, key, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch key {
		case "name":
			return lessString(groupKey(a.Groups), groupKey(b.Groups), order)
		case "cpuCost":
			return lessFloat(a.CPUCost, b.CPUCost, order)
		case "ramCost":
			return lessFloat(a.RAMCost, b.RAMCost, order)
		case "pvCost":
			return lessFloat(a.PVCost, b.PVCost, order)
		case "networkCost":
			return lessFloat(a.NetworkCost+a.LoadBalancerCost, b.NetworkCost+b.LoadBalancerCost, order)
		default:
			return lessFloat(a.TotalCost, b.TotalCost, order)
		}
	})
}

func sortEfficiencyRows(rows []efficiencyRow, key, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch key {
		case "name":
			return lessString(groupKey(a.Groups), groupKey(b.Groups), order)
		case "totalCost":
			return lessFloat(a.TotalCost, b.TotalCost, order)
		case "cpuCost":
			return lessFloat(a.CPUCost, b.CPUCost, order)
		case "ramCost":
			return lessFloat(a.RAMCost, b.RAMCost, order)
		case "cpuEfficiency":
			return lessFloat(a.CPUEfficiency, b.CPUEfficiency, order)
		case "ramEfficiency":
			return lessFloat(a.RAMEfficiency, b.RAMEfficiency, order)
		case "totalEfficiency":
			return lessFloat(a.TotalEfficiency, b.TotalEfficiency, order)
		case "cpuRequestHours":
			return lessFloat(a.CPURequestHours, b.CPURequestHours, order)
		case "cpuUsageHours":
			return lessFloat(a.CPUUsageHours, b.CPUUsageHours, order)
		case "ramRequestHours":
			return lessFloat(a.RAMRequestByteHours, b.RAMRequestByteHours, order)
		case "ramUsageHours":
			return lessFloat(a.RAMUsageByteHours, b.RAMUsageByteHours, order)
		default:
			return lessFloat(a.WasteCost, b.WasteCost, order)
		}
	})
}

func sortEcoRows(rows []ecoRow, key, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch key {
		case "name":
			return lessString(groupKey(a.Groups), groupKey(b.Groups), order)
		case "totalCost":
			return lessFloat(a.TotalCost, b.TotalCost, order)
		case "cpuUsageHours":
			return lessFloat(a.CPUUsageHours, b.CPUUsageHours, order)
		case "ramGbHours":
			return lessFloat(a.RAMGBHours, b.RAMGBHours, order)
		case "energyKwh":
			return lessFloat(a.EnergyKWh, b.EnergyKWh, order)
		case "waterLiters":
			return lessFloat(a.WaterLiters, b.WaterLiters, order)
		case "treeYears":
			return lessFloat(a.TreeYears, b.TreeYears, order)
		default:
			return lessFloat(a.CarbonKg, b.CarbonKg, order)
		}
	})
}

func sortRecommendations(rows []recommendation, key, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch key {
		case "name":
			return lessString(a.Namespace+"/"+a.Workload, b.Namespace+"/"+b.Workload, order)
		case "windowCost":
			return lessFloat(a.WindowCost, b.WindowCost, order)
		case "currentCpuCores":
			return lessFloat(a.CurrentCPUCores, b.CurrentCPUCores, order)
		case "usageCpuCores":
			return lessFloat(a.UsageCPUCores, b.UsageCPUCores, order)
		case "currentRamBytes":
			return lessFloat(a.CurrentRAMBytes, b.CurrentRAMBytes, order)
		case "usageRamBytes":
			return lessFloat(a.UsageRAMBytes, b.UsageRAMBytes, order)
		default:
			return lessFloat(a.MonthlySavings, b.MonthlySavings, order)
		}
	})
}

func sortPVAssets(rows []model.PVAsset, key, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch key {
		case "name":
			return lessString(a.PV, b.PV, order)
		case "claimName":
			return lessString(a.ClaimName, b.ClaimName, order)
		case "namespace":
			return lessString(a.Namespace, b.Namespace, order)
		case "cluster":
			return lessString(a.Cluster, b.Cluster, order)
		case "storageClass":
			return lessString(a.StorageClass, b.StorageClass, order)
		case "podCount":
			return lessFloat(float64(a.PodCount), float64(b.PodCount), order)
		case "capacityBytes":
			return lessFloat(a.CapacityBytes, b.CapacityBytes, order)
		case "usedBytes":
			return lessFloat(a.UsedBytes, b.UsedBytes, order)
		case "usageRatio":
			return lessFloat(a.UsageRatio, b.UsageRatio, order)
		case "byteHours":
			return lessFloat(a.ByteHours, b.ByteHours, order)
		default:
			return lessFloat(a.Cost, b.Cost, order)
		}
	})
}

func sortNodeAssets(rows []model.NodeAsset, key, order string) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch key {
		case "name":
			return lessString(a.Node, b.Node, order)
		case "cluster":
			return lessString(a.Cluster, b.Cluster, order)
		case "podCount":
			return lessFloat(float64(a.PodCount), float64(b.PodCount), order)
		case "cpuCost":
			return lessFloat(a.CPUCost, b.CPUCost, order)
		case "ramCost":
			return lessFloat(a.RAMCost, b.RAMCost, order)
		case "cpuEfficiency":
			return lessFloat(a.CPUEfficiency, b.CPUEfficiency, order)
		case "ramEfficiency":
			return lessFloat(a.RAMEfficiency, b.RAMEfficiency, order)
		default:
			return lessFloat(a.TotalCost, b.TotalCost, order)
		}
	})
}
