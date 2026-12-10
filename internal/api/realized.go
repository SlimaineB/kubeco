package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

type realizedContainer struct {
	Name            string  `json:"name"`
	CPURequest      float64 `json:"cpuRequest"`
	RAMRequestBytes float64 `json:"ramRequestBytes"`
}

type realizedPrice struct {
	CPU float64
	RAM float64
}

type realizedScaleSnapshot struct {
	Replicas        int32    `json:"replicas"`
	CPURequest      *float64 `json:"cpuRequest"`
	RAMRequestBytes *float64 `json:"ramRequestBytes"`
}

type realizedRightsizeSnapshot struct {
	Replicas   int32               `json:"replicas"`
	Containers []realizedContainer `json:"containers"`
}

type realizedSavingsItem struct {
	ID              string    `json:"id"`
	Timestamp       time.Time `json:"timestamp"`
	Actor           string    `json:"actor"`
	Provider        string    `json:"provider"`
	Action          string    `json:"action"`
	Cluster         string    `json:"cluster"`
	Namespace       string    `json:"namespace"`
	Kind            string    `json:"kind"`
	Workload        string    `json:"workload"`
	Status          string    `json:"status"`
	Message         string    `json:"message"`
	CPUSavedCores   float64   `json:"cpuSavedCores"`
	RAMSavedBytes   float64   `json:"ramSavedBytes"`
	MonthlySavings  float64   `json:"monthlySavings"`
	RealizedSavings float64   `json:"realizedSavings"`
	IntervalHours   float64   `json:"intervalHours"`
	Estimated       bool      `json:"estimated"`
	Reason          string    `json:"reason,omitempty"`
}

type realizedSavingsResponse struct {
	From                 time.Time             `json:"from"`
	To                   time.Time             `json:"to"`
	Currency             string                `json:"currency"`
	MonthlyHours         float64               `json:"monthlyHours"`
	CPUPricePerCoreHour  float64               `json:"cpuPricePerCoreHour"`
	RAMPricePerByteHour  float64               `json:"ramPricePerByteHour"`
	TotalMonthlySavings  float64               `json:"totalMonthlySavings"`
	TotalRealizedSavings float64               `json:"totalRealizedSavings"`
	EstimatedActions     int                   `json:"estimatedActions"`
	UnestimatedActions   int                   `json:"unestimatedActions"`
	Items                []realizedSavingsItem `json:"items"`
}

type priceAccumulator struct {
	cpuCost  float64
	cpuHours float64
	ramCost  float64
	ramHours float64
}

func (a *priceAccumulator) add(row model.CostBucket) {
	a.cpuCost += row.CPUCost
	a.cpuHours += row.CPURequestHours
	a.ramCost += row.RAMCost
	a.ramHours += row.RAMRequestByteHours
}

func (a priceAccumulator) price() realizedPrice {
	out := realizedPrice{}
	if a.cpuHours > 0 {
		out.CPU = a.cpuCost / a.cpuHours
	}
	if a.ramHours > 0 {
		out.RAM = a.ramCost / a.ramHours
	}
	return out
}

func realizedPrices(rows []model.CostBucket) (map[string]realizedPrice, realizedPrice) {
	perCluster := make(map[string]*priceAccumulator)
	global := &priceAccumulator{}
	for _, row := range rows {
		global.add(row)
		cluster := strings.TrimSpace(row.Groups["cluster"])
		if cluster == "" {
			cluster = "unknown"
		}
		if perCluster[cluster] == nil {
			perCluster[cluster] = &priceAccumulator{}
		}
		perCluster[cluster].add(row)
	}
	prices := make(map[string]realizedPrice, len(perCluster))
	for cluster, acc := range perCluster {
		prices[cluster] = acc.price()
	}
	return prices, global.price()
}

func containerRequests(containers []realizedContainer) (cpu, ram float64) {
	for _, container := range containers {
		cpu += container.CPURequest
		ram += container.RAMRequestBytes
	}
	return cpu, ram
}

func rightsizeDeltas(beforeJSON, afterJSON string) (cpuSaved, ramSaved float64, reason string) {
	var before, after realizedRightsizeSnapshot
	beforeErr := json.Unmarshal([]byte(beforeJSON), &before)
	afterErr := json.Unmarshal([]byte(afterJSON), &after)
	if beforeErr == nil && afterErr == nil && (before.Containers != nil || after.Containers != nil) {
		beforeReplicas := before.Replicas
		if beforeReplicas <= 0 {
			beforeReplicas = 1
		}
		afterReplicas := after.Replicas
		if afterReplicas <= 0 {
			afterReplicas = 1
		}
		beforeCPU, beforeRAM := containerRequests(before.Containers)
		afterCPU, afterRAM := containerRequests(after.Containers)
		return beforeCPU*float64(beforeReplicas) - afterCPU*float64(afterReplicas),
			beforeRAM*float64(beforeReplicas) - afterRAM*float64(afterReplicas), ""
	}

	var legacyBefore, legacyAfter []realizedContainer
	if err := json.Unmarshal([]byte(beforeJSON), &legacyBefore); err != nil {
		return 0, 0, "before state is not readable"
	}
	if err := json.Unmarshal([]byte(afterJSON), &legacyAfter); err != nil {
		return 0, 0, "after state is not readable"
	}
	beforeCPU, beforeRAM := containerRequests(legacyBefore)
	afterCPU, afterRAM := containerRequests(legacyAfter)
	return beforeCPU - afterCPU, beforeRAM - afterRAM, ""
}

func scaleDeltas(beforeJSON, afterJSON string) (cpuSaved, ramSaved float64, reason string) {
	var before, after realizedScaleSnapshot
	if err := json.Unmarshal([]byte(beforeJSON), &before); err != nil {
		return 0, 0, "before scale state is not readable"
	}
	if err := json.Unmarshal([]byte(afterJSON), &after); err != nil {
		return 0, 0, "after scale state is not readable"
	}
	if before.CPURequest == nil || before.RAMRequestBytes == nil || after.CPURequest == nil || after.RAMRequestBytes == nil {
		return 0, 0, "scale snapshot has no request totals"
	}
	return *before.CPURequest - *after.CPURequest, *before.RAMRequestBytes - *after.RAMRequestBytes, ""
}

func auditKey(audit model.ActionAudit) string {
	return strings.Join([]string{audit.Cluster, audit.Namespace, audit.Kind, audit.Workload}, "|")
}

func computeRealizedSavings(audits []model.ActionAudit, prices map[string]realizedPrice, global realizedPrice, monthlyHours float64, to time.Time) []realizedSavingsItem {
	ordered := append([]model.ActionAudit(nil), audits...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Timestamp.Before(ordered[j].Timestamp) })
	nextSuccess := make(map[string]time.Time)
	latest := make(map[string]time.Time)
	for i := len(ordered) - 1; i >= 0; i-- {
		audit := ordered[i]
		if audit.Status != "success" && audit.Status != "warning" {
			continue
		}
		key := auditKey(audit)
		if next, ok := latest[key]; ok {
			nextSuccess[audit.ID] = next
		}
		latest[key] = audit.Timestamp
	}

	items := make([]realizedSavingsItem, 0, len(audits))
	for _, audit := range audits {
		item := realizedSavingsItem{
			ID:        audit.ID,
			Timestamp: audit.Timestamp,
			Actor:     audit.Actor,
			Provider:  audit.Provider,
			Action:    audit.Action,
			Cluster:   audit.Cluster,
			Namespace: audit.Namespace,
			Kind:      audit.Kind,
			Workload:  audit.Workload,
			Status:    audit.Status,
			Message:   audit.Message,
		}
		if audit.Status != "success" && audit.Status != "warning" {
			item.Reason = "action did not succeed"
			items = append(items, item)
			continue
		}
		var cpuSaved, ramSaved float64
		var reason string
		switch audit.Action {
		case "rightsize":
			cpuSaved, ramSaved, reason = rightsizeDeltas(audit.Before, audit.After)
		case "scale", "schedule":
			cpuSaved, ramSaved, reason = scaleDeltas(audit.Before, audit.After)
		default:
			reason = "action type is not estimated"
		}
		if reason != "" {
			item.Reason = reason
			items = append(items, item)
			continue
		}
		price, ok := prices[audit.Cluster]
		if !ok {
			price = global
		}
		if price.CPU == 0 && price.RAM == 0 {
			item.Reason = "no CPU/RAM pricing available"
			items = append(items, item)
			continue
		}
		item.CPUSavedCores = round(cpuSaved, 3)
		item.RAMSavedBytes = round(ramSaved, 0)
		item.MonthlySavings = round(cpuSaved*price.CPU*monthlyHours+ramSaved*price.RAM*monthlyHours, 2)
		end := to
		if next, ok := nextSuccess[audit.ID]; ok && next.Before(end) {
			end = next
		}
		hours := end.Sub(audit.Timestamp).Hours()
		if hours < 0 {
			hours = 0
		}
		item.IntervalHours = round(hours, 2)
		if monthlyHours > 0 {
			item.RealizedSavings = round(item.MonthlySavings*hours/monthlyHours, 2)
		}
		item.Estimated = true
		items = append(items, item)
	}
	return items
}

func (s *Server) actionEconomics(ctx context.Context, cluster string) *actionEconomics {
	if s.store == nil {
		return nil
	}
	settings, err := s.store.GetSavingsSettings(ctx)
	if err != nil {
		return nil
	}
	now := time.Now().UTC()
	rows, err := s.store.QueryCosts(ctx, model.CostQuery{
		Clusters:      []string{cluster},
		From:          now.AddDate(0, 0, -30),
		To:            now,
		Step:          30 * 24 * time.Hour,
		GroupBy:       []string{"cluster"},
		ExcludeSystem: true,
	})
	if err != nil {
		return nil
	}
	prices, global := realizedPrices(rows)
	price, ok := prices[cluster]
	if !ok {
		price = global
	}
	if price.CPU <= 0 && price.RAM <= 0 {
		return nil
	}
	return &actionEconomics{
		Currency:            s.cfg.Currency,
		MonthlyHours:        settings.EffectiveMonthlyHours(),
		CPUPricePerCoreHour: price.CPU,
		RAMPricePerByteHour: price.RAM,
	}
}

func (s *Server) handleRealizedSavings(w http.ResponseWriter, r *http.Request) {
	q, err := s.costQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	q.GroupBy = []string{"cluster"}
	q.ExcludeSystem = true
	q.Step = q.To.Sub(q.From)
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "realized savings query failed", err)
		return
	}
	settings, err := s.store.GetSavingsSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "savings settings query failed", err)
		return
	}
	auditQuery := model.ActionAuditQuery{
		Cluster:   firstValue(q.Clusters),
		Namespace: firstValue(q.Namespaces),
		Workload:  firstValue(q.Workloads),
		From:      q.From,
		To:        q.To,
		Limit:     1000,
	}
	audits, err := s.store.ListActionAudits(r.Context(), auditQuery)
	if err != nil {
		writeError(w, http.StatusBadGateway, "action history query failed", err)
		return
	}
	prices, global := realizedPrices(rows)
	items := computeRealizedSavings(audits, prices, global, settings.EffectiveMonthlyHours(), q.To)

	resp := realizedSavingsResponse{
		From:                q.From,
		To:                  q.To,
		Currency:            s.cfg.Currency,
		MonthlyHours:        settings.EffectiveMonthlyHours(),
		CPUPricePerCoreHour: global.CPU,
		RAMPricePerByteHour: global.RAM,
		Items:               items,
	}
	for _, item := range items {
		if item.Estimated {
			resp.EstimatedActions++
			resp.TotalMonthlySavings += item.MonthlySavings
			resp.TotalRealizedSavings += item.RealizedSavings
		} else {
			resp.UnestimatedActions++
		}
	}
	resp.TotalMonthlySavings = round(resp.TotalMonthlySavings, 2)
	resp.TotalRealizedSavings = round(resp.TotalRealizedSavings, 2)
	writeJSON(w, http.StatusOK, resp)
}

func firstValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
