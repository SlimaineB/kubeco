package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/slim/kubeco/internal/model"
)

type costsResponse struct {
	From     time.Time          `json:"from"`
	To       time.Time          `json:"to"`
	Step     string             `json:"step"`
	GroupBy  []string           `json:"groupBy"`
	Currency string             `json:"currency"`
	Rows     []model.CostBucket `json:"rows"`
}

func (s *Server) handleCosts(w http.ResponseWriter, r *http.Request) {
	q, err := s.costQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "cost query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, costsResponse{
		From:     q.From,
		To:       q.To,
		Step:     q.Step.String(),
		GroupBy:  q.GroupBy,
		Currency: s.cfg.Currency,
		Rows:     rows,
	})
}

type summaryResponse struct {
	From         time.Time          `json:"from"`
	To           time.Time          `json:"to"`
	GroupBy      []string           `json:"groupBy"`
	Currency     string             `json:"currency"`
	TotalCost    float64            `json:"totalCost"`
	TotalCPU     float64            `json:"totalCpu"`
	TotalRAM     float64            `json:"totalRam"`
	TotalPV      float64            `json:"totalPv"`
	TotalNetwork float64            `json:"totalNetwork"`
	Rows         []model.CostBucket `json:"rows"`
	TotalRows    int                `json:"totalRows"`
	Limit        int                `json:"limit"`
	Offset       int                `json:"offset"`
	Sort         string             `json:"sort"`
	Order        string             `json:"order"`
}

func (s *Server) handleSummary(w http.ResponseWriter, r *http.Request) {
	q, err := s.costQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid query", err)
		return
	}
	rows, err := s.store.QueryCosts(r.Context(), q)
	if err != nil {
		writeError(w, http.StatusBadGateway, "cost query failed", err)
		return
	}
	merged := make(map[string]model.CostBucket, len(rows))
	var total, totalCPU, totalRAM, totalPV, totalNetwork float64
	for _, row := range rows {
		key := groupKey(row.Groups)
		acc, ok := merged[key]
		if !ok {
			acc = model.CostBucket{Groups: row.Groups}
		}
		acc = acc.Add(row)
		merged[key] = acc
		total += row.TotalCost
		totalCPU += row.CPUCost
		totalRAM += row.RAMCost
		totalPV += row.PVCost
		totalNetwork += row.NetworkCost + row.LoadBalancerCost
	}
	out := make([]model.CostBucket, 0, len(merged))
	for _, row := range merged {
		row.Bucket = time.Time{}
		out = append(out, row)
	}
	page := parsePage(r, "totalCost", "desc", []string{
		"name", "totalCost", "cpuCost", "ramCost", "pvCost", "networkCost",
	}, 25)
	sortCostBuckets(out, page.Sort, page.Order)
	totalRows := len(out)
	start, end := page.bounds(totalRows)
	writeJSON(w, http.StatusOK, summaryResponse{
		From:         q.From,
		To:           q.To,
		GroupBy:      q.GroupBy,
		Currency:     s.cfg.Currency,
		TotalCost:    total,
		TotalCPU:     totalCPU,
		TotalRAM:     totalRAM,
		TotalPV:      totalPV,
		TotalNetwork: totalNetwork,
		Rows:         out[start:end],
		TotalRows:    totalRows,
		Limit:        page.Limit,
		Offset:       page.Offset,
		Sort:         page.Sort,
		Order:        page.Order,
	})
}

func mergeCostRows(rows []model.CostBucket) []model.CostBucket {
	merged := make(map[string]model.CostBucket, len(rows))
	for _, row := range rows {
		key := groupKey(row.Groups)
		acc, ok := merged[key]
		if !ok {
			acc = model.CostBucket{Groups: row.Groups}
		}
		acc = acc.Add(row)
		merged[key] = acc
	}
	out := make([]model.CostBucket, 0, len(merged))
	for _, row := range merged {
		row.Bucket = time.Time{}
		row.CPUEfficiency, row.RAMEfficiency, row.TotalEfficiency = model.ComputeEfficiency(
			row.CPUUsageHours, row.CPURequestHours,
			row.RAMUsageByteHours, row.RAMRequestByteHours,
			row.CPUCost, row.RAMCost,
		)
		out = append(out, row)
	}
	return out
}

func (s *Server) handleClusters(w http.ResponseWriter, r *http.Request) {
	clusters, err := s.store.Clusters(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "cluster query failed", err)
		return
	}
	settings, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "exclusion query failed", err)
		return
	}
	excluded := make(map[string]bool)
	for _, cluster := range exclusionValues(settings, "cluster") {
		excluded[cluster] = true
	}
	if len(excluded) > 0 {
		filtered := clusters[:0]
		for _, cluster := range clusters {
			if !excluded[cluster.Cluster] {
				filtered = append(filtered, cluster)
			}
		}
		clusters = filtered
	}
	writeJSON(w, http.StatusOK, map[string]any{"clusters": clusters})
}

type budgetRequest struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	ScopeType  string  `json:"scopeType"`
	ScopeValue string  `json:"scopeValue"`
	Amount     float64 `json:"amount"`
	Currency   string  `json:"currency"`
	Period     string  `json:"period"`
	WarnRatio  float64 `json:"warnRatio"`
}

func (s *Server) handleListBudgets(w http.ResponseWriter, r *http.Request) {
	budgets, err := s.store.ListBudgets(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, "budget query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"budgets": budgets})
}

func (s *Server) handleCreateBudget(w http.ResponseWriter, r *http.Request) {
	var req budgetRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body", err)
		return
	}
	b, err := validateBudget(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid budget", err)
		return
	}
	now := time.Now().UTC()
	if req.ID != "" {
		b.ID = req.ID
		if existing, ok, err := s.store.GetBudget(r.Context(), req.ID); err == nil && ok {
			b.CreatedAt = existing.CreatedAt
		}
	} else {
		b.ID = uuid.NewString()
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = now
	}
	b.UpdatedAt = now
	if err := s.store.UpsertBudget(r.Context(), b); err != nil {
		writeError(w, http.StatusBadGateway, "budget write failed", err)
		return
	}
	writeJSON(w, http.StatusCreated, b)
}

func (s *Server) handleDeleteBudget(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing budget id", nil)
		return
	}
	if err := s.store.DeleteBudget(r.Context(), id); err != nil {
		writeError(w, http.StatusBadGateway, "budget delete failed", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	limit := 100
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	alerts, err := s.store.ListAlerts(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusBadGateway, "alert query failed", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
}

func validateBudget(req budgetRequest) (model.Budget, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return model.Budget{}, fmt.Errorf("name is required")
	}
	if req.Amount <= 0 {
		return model.Budget{}, fmt.Errorf("amount must be positive")
	}
	scopeType := strings.TrimSpace(req.ScopeType)
	if scopeType == "" {
		scopeType = "global"
	}
	switch scopeType {
	case "global":
	case "cluster", "namespace", "workload":
		if strings.TrimSpace(req.ScopeValue) == "" {
			return model.Budget{}, fmt.Errorf("scopeValue is required for scope %q", scopeType)
		}
	case "label":
		key, value, ok := strings.Cut(req.ScopeValue, "=")
		if !ok || strings.TrimSpace(key) == "" || value == "" {
			return model.Budget{}, fmt.Errorf("label scope must be key=value")
		}
	default:
		return model.Budget{}, fmt.Errorf("unsupported scopeType %q", scopeType)
	}
	period := strings.TrimSpace(req.Period)
	if period == "" {
		period = "monthly"
	}
	switch period {
	case "daily", "monthly", "rolling30d":
	default:
		return model.Budget{}, fmt.Errorf("unsupported period %q", period)
	}
	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if currency == "" {
		currency = "USD"
	}
	warn := req.WarnRatio
	if warn <= 0 || warn > 1 {
		warn = 0.8
	}
	return model.Budget{
		Name:       name,
		ScopeType:  scopeType,
		ScopeValue: strings.TrimSpace(req.ScopeValue),
		Amount:     req.Amount,
		Currency:   currency,
		Period:     period,
		WarnRatio:  warn,
	}, nil
}

func (s *Server) costQuery(r *http.Request) (model.CostQuery, error) {
	q, err := parseCostQuery(r)
	if err != nil {
		return q, err
	}
	settings, err := s.store.GetExclusionSettings(r.Context())
	if err != nil {
		return q, fmt.Errorf("load exclusions: %w", err)
	}
	applyExclusions(&q, settings)
	return q, nil
}

func parseCostQuery(r *http.Request) (model.CostQuery, error) {
	p := r.URL.Query()
	now := time.Now().UTC()
	from, to, err := parseRange(p, now)
	if err != nil {
		return model.CostQuery{}, err
	}
	step, err := parseStep(p.Get("step"), to.Sub(from))
	if err != nil {
		return model.CostQuery{}, err
	}
	groupBy := splitList(p["groupBy"])
	if len(groupBy) == 0 {
		groupBy = []string{"namespace"}
	}
	labels := map[string]string{}
	for _, raw := range splitList(p["label"]) {
		key, value, ok := strings.Cut(raw, "=")
		if !ok || key == "" {
			return model.CostQuery{}, fmt.Errorf("invalid label filter %q (want key=value)", raw)
		}
		labels[key] = value
	}
	return model.CostQuery{
		Clusters:   splitList(p["cluster"]),
		Namespaces: splitList(p["namespace"]),
		Workloads:  splitList(p["workload"]),
		Pods:       splitList(p["pod"]),
		Nodes:      splitList(p["node"]),
		Labels:     labels,
		From:       from,
		To:         to,
		Step:       step,
		GroupBy:    groupBy,
	}, nil
}

func parseRange(p url.Values, now time.Time) (time.Time, time.Time, error) {
	var from, to time.Time
	if raw := strings.TrimSpace(p.Get("from")); raw != "" {
		t, err := parseTimeParam(raw)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid from: %w", err)
		}
		from = t
	}
	if raw := strings.TrimSpace(p.Get("to")); raw != "" {
		t, err := parseTimeParam(raw)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid to: %w", err)
		}
		to = t
	}
	if to.IsZero() {
		to = now
	}
	if from.IsZero() {
		window := strings.TrimSpace(p.Get("window"))
		if window == "" {
			window = "24h"
		}
		d, err := parseWindow(window)
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("invalid window: %w", err)
		}
		from = to.Add(-d)
	}
	if !to.After(from) {
		return time.Time{}, time.Time{}, fmt.Errorf("to must be after from")
	}
	return from, to, nil
}

func parseTimeParam(raw string) (time.Time, error) {
	layouts := []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	if unix, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(unix, 0).UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unrecognized time %q", raw)
}

func parseWindow(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, fmt.Errorf("empty duration")
	}
	switch {
	case strings.HasSuffix(raw, "d"):
		n, err := strconv.ParseFloat(strings.TrimSuffix(raw, "d"), 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid day duration %q", raw)
		}
		return time.Duration(n * 24 * float64(time.Hour)), nil
	case strings.HasSuffix(raw, "w"):
		n, err := strconv.ParseFloat(strings.TrimSuffix(raw, "w"), 64)
		if err != nil || n <= 0 {
			return 0, fmt.Errorf("invalid week duration %q", raw)
		}
		return time.Duration(n * 7 * 24 * float64(time.Hour)), nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, fmt.Errorf("duration must be positive")
	}
	return d, nil
}

func parseStep(raw string, span time.Duration) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "auto" {
		return autoStep(span), nil
	}
	step, err := parseWindow(raw)
	if err != nil {
		return 0, err
	}
	if step < time.Minute {
		step = time.Minute
	}
	return step, nil
}

func autoStep(span time.Duration) time.Duration {
	switch {
	case span <= 2*time.Hour:
		return 5 * time.Minute
	case span <= 48*time.Hour:
		return time.Hour
	case span <= 14*24*time.Hour:
		return 6 * time.Hour
	default:
		return 24 * time.Hour
	}
}

func splitList(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if _, ok := seen[part]; ok {
				continue
			}
			seen[part] = struct{}{}
			out = append(out, part)
		}
	}
	return out
}

func groupKey(groups map[string]string) string {
	if len(groups) == 0 {
		return "total"
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(groups[k])
		b.WriteByte('\x00')
	}
	return b.String()
}
