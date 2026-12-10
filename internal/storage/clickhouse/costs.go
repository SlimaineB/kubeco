package clickhouse

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

var labelKeyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)

const insertSamplesSQL = `INSERT INTO cost_samples (
	cluster, namespace, workload, workload_kind, pod, container, node, labels,
	currency, window_start, window_end, cpu_hours, ram_byte_hours, gpu_hours, pv_byte_hours,
	cpu_request_hours, cpu_usage_hours, ram_request_byte_hours, ram_usage_byte_hours,
	cpu_efficiency, ram_efficiency, total_efficiency, is_idle,
	cpu_cost, ram_cost, gpu_cost, pv_cost, network_cost, lb_cost, shared_cost, external_cost, total_cost
)`

const insertRollupsSQL = `INSERT INTO cost_rollups (
	cluster, namespace, workload, workload_kind, currency, window_start, window_end,
	cpu_hours, ram_byte_hours, gpu_hours, pv_byte_hours,
	cpu_request_hours, cpu_usage_hours, ram_request_byte_hours, ram_usage_byte_hours,
	cpu_efficiency, ram_efficiency, total_efficiency, is_idle,
	cpu_cost, ram_cost, gpu_cost, pv_cost, network_cost, lb_cost, shared_cost, external_cost, total_cost
)`

const insertNodeAssetsSQL = `INSERT INTO node_assets (
	cluster, node, currency, window_start, window_end, pod_count,
	cpu_request_hours, cpu_usage_hours, ram_request_byte_hours, ram_usage_byte_hours,
	cpu_efficiency, ram_efficiency,
	cpu_cost, ram_cost, gpu_cost, pv_cost, network_cost, lb_cost, shared_cost, external_cost, total_cost
)`

const insertPVAssetsSQL = `INSERT INTO pv_assets (
	cluster, pv, claim_name, claim_namespace, storage_class,
	namespace, workload, workload_kind, pod, node, labels, provider_id, currency,
	window_start, window_end, byte_hours, capacity_bytes, cost
)`

const insertPVWasteSQL = `INSERT INTO pv_waste (
	cluster, namespace, claim_name, pv, storage_class, currency,
	window_start, window_end, capacity_bytes, price_per_gb_hour, cost
)`

const insertLabelRollupsSQL = `INSERT INTO label_rollups (
	cluster, namespace, workload, workload_kind, label_key, label_value, currency,
	window_start, window_end, pod_count,
	cpu_hours, ram_byte_hours, gpu_hours, pv_byte_hours,
	cpu_request_hours, cpu_usage_hours, ram_request_byte_hours, ram_usage_byte_hours,
	cpu_efficiency, ram_efficiency, total_efficiency, is_idle,
	cpu_cost, ram_cost, gpu_cost, pv_cost, network_cost, lb_cost, shared_cost, external_cost, total_cost
)`

func (s *Store) InsertSamples(ctx context.Context, samples []model.CostSample) error {
	if len(samples) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, insertSamplesSQL)
	if err != nil {
		return fmt.Errorf("prepare sample batch: %w", err)
	}
	for _, sm := range samples {
		labels := sm.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		if err := batch.Append(
			sm.Cluster, sm.Namespace, sm.Workload, sm.WorkloadKind, sm.Pod, sm.Container, sm.Node, labels,
			sm.Currency, sm.WindowStart, sm.WindowEnd, sm.CPUHours, sm.RAMByteHours, sm.GPUHours, sm.PVByteHours,
			sm.CPURequestHours, sm.CPUUsageHours, sm.RAMRequestByteHours, sm.RAMUsageByteHours,
			sm.CPUEfficiency, sm.RAMEfficiency, sm.TotalEfficiency, sm.IsIdle,
			sm.CPUCost, sm.RAMCost, sm.GPUCost, sm.PVCost, sm.NetworkCost, sm.LoadBalancerCost, sm.SharedCost, sm.ExternalCost, sm.TotalCost,
		); err != nil {
			return fmt.Errorf("append sample: %w", err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send sample batch: %w", err)
	}
	return nil
}

func (s *Store) InsertRollups(ctx context.Context, rows []model.CostSample) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, insertRollupsSQL)
	if err != nil {
		return fmt.Errorf("prepare rollup batch: %w", err)
	}
	for _, r := range rows {
		if err := batch.Append(
			r.Cluster, r.Namespace, r.Workload, r.WorkloadKind, r.Currency, r.WindowStart, r.WindowEnd,
			r.CPUHours, r.RAMByteHours, r.GPUHours, r.PVByteHours,
			r.CPURequestHours, r.CPUUsageHours, r.RAMRequestByteHours, r.RAMUsageByteHours,
			r.CPUEfficiency, r.RAMEfficiency, r.TotalEfficiency, r.IsIdle,
			r.CPUCost, r.RAMCost, r.GPUCost, r.PVCost, r.NetworkCost, r.LoadBalancerCost, r.SharedCost, r.ExternalCost, r.TotalCost,
		); err != nil {
			return fmt.Errorf("append rollup: %w", err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send rollup batch: %w", err)
	}
	return nil
}

func (s *Store) InsertNodeAssets(ctx context.Context, rows []model.NodeAsset) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, insertNodeAssetsSQL)
	if err != nil {
		return fmt.Errorf("prepare node asset batch: %w", err)
	}
	for _, r := range rows {
		if err := batch.Append(
			r.Cluster, r.Node, r.Currency, r.WindowStart, r.WindowEnd, uint32(r.PodCount),
			r.CPURequestHours, r.CPUUsageHours, r.RAMRequestByteHours, r.RAMUsageByteHours,
			r.CPUEfficiency, r.RAMEfficiency,
			r.CPUCost, r.RAMCost, r.GPUCost, r.PVCost, r.NetworkCost, r.LoadBalancerCost, r.SharedCost, r.ExternalCost, r.TotalCost,
		); err != nil {
			return fmt.Errorf("append node asset: %w", err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send node asset batch: %w", err)
	}
	return nil
}

func (s *Store) InsertPVAssets(ctx context.Context, rows []model.PVAsset) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, insertPVAssetsSQL)
	if err != nil {
		return fmt.Errorf("prepare pv asset batch: %w", err)
	}
	for _, r := range rows {
		labels := r.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		if err := batch.Append(
			r.Cluster, r.PV, r.ClaimName, r.ClaimNamespace, r.StorageClass,
			r.Namespace, r.Workload, r.WorkloadKind, r.Pod, r.Node, labels, r.ProviderID, r.Currency,
			r.WindowStart, r.WindowEnd, r.ByteHours, r.CapacityBytes, r.Cost,
		); err != nil {
			return fmt.Errorf("append pv asset: %w", err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send pv asset batch: %w", err)
	}
	return nil
}

func (s *Store) InsertPVWaste(ctx context.Context, rows []model.PVWaste) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, insertPVWasteSQL)
	if err != nil {
		return fmt.Errorf("prepare pv waste batch: %w", err)
	}
	for _, r := range rows {
		if err := batch.Append(
			r.Cluster, r.Namespace, r.ClaimName, r.PV, r.StorageClass, r.Currency,
			r.WindowStart, r.WindowEnd, r.CapacityBytes, r.PricePerGBHour, r.Cost,
		); err != nil {
			return fmt.Errorf("append pv waste: %w", err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send pv waste batch: %w", err)
	}
	return nil
}

func (s *Store) InsertLabelRollups(ctx context.Context, rows []model.LabelRollup) error {
	if len(rows) == 0 {
		return nil
	}
	batch, err := s.conn.PrepareBatch(ctx, insertLabelRollupsSQL)
	if err != nil {
		return fmt.Errorf("prepare label rollup batch: %w", err)
	}
	for _, r := range rows {
		if err := batch.Append(
			r.Cluster, r.Namespace, r.Workload, r.WorkloadKind, r.LabelKey, r.LabelValue, r.Currency,
			r.WindowStart, r.WindowEnd, uint32(r.PodCount),
			r.CPUHours, r.RAMByteHours, r.GPUHours, r.PVByteHours,
			r.CPURequestHours, r.CPUUsageHours, r.RAMRequestByteHours, r.RAMUsageByteHours,
			r.CPUEfficiency, r.RAMEfficiency, r.TotalEfficiency, r.IsIdle,
			r.CPUCost, r.RAMCost, r.GPUCost, r.PVCost, r.NetworkCost, r.LoadBalancerCost, r.SharedCost, r.ExternalCost, r.TotalCost,
		); err != nil {
			return fmt.Errorf("append label rollup: %w", err)
		}
	}
	if err := batch.Send(); err != nil {
		return fmt.Errorf("send label rollup batch: %w", err)
	}
	return nil
}

// queryPlan picks the cheapest table that can answer a query. Pod, container,
// node and multi-label queries still require raw samples; single-label queries
// are served from the pre-aggregated label_rollups table.
type queryPlan struct {
	table      string
	labelKey   string
	labelValue string
}

func planQuery(q model.CostQuery) (queryPlan, error) {
	raw := queryPlan{table: "cost_samples"}
	if len(q.ExcludeLabels) > 0 {
		return raw, nil
	}
	labelGroups := make([]string, 0, 2)
	for _, g := range q.GroupBy {
		g = strings.TrimSpace(g)
		switch {
		case g == "pod", g == "container", g == "node":
			return raw, nil
		case strings.HasPrefix(g, "label:"):
			key := strings.TrimPrefix(g, "label:")
			if !labelKeyRe.MatchString(key) {
				return queryPlan{}, fmt.Errorf("invalid label group %q", g)
			}
			labelGroups = append(labelGroups, key)
		}
	}
	if len(q.Pods) > 0 || len(q.Nodes) > 0 || len(labelGroups) > 1 || len(q.Labels) > 1 {
		return raw, nil
	}

	plan := queryPlan{table: "cost_rollups"}
	if len(labelGroups) == 1 {
		plan.table = "label_rollups"
		plan.labelKey = labelGroups[0]
	}
	if len(q.Labels) == 1 {
		for key, value := range q.Labels {
			if !labelKeyRe.MatchString(key) {
				return queryPlan{}, fmt.Errorf("invalid label filter %q", key)
			}
			if plan.table == "label_rollups" && plan.labelKey != key {
				return raw, nil
			}
			plan.table = "label_rollups"
			plan.labelKey = key
			plan.labelValue = value
		}
	}
	return plan, nil
}

func (s *Store) QueryCosts(ctx context.Context, q model.CostQuery) ([]model.CostBucket, error) {
	if q.From.IsZero() || q.To.IsZero() {
		return nil, fmt.Errorf("query range is required")
	}
	if !q.To.After(q.From) {
		return nil, fmt.Errorf("invalid time range")
	}
	step := q.Step
	if step <= 0 {
		step = time.Hour
	}
	stepSeconds := int64(step / time.Second)
	if stepSeconds <= 0 {
		stepSeconds = 3600
	}

	plan, err := planQuery(q)
	if err != nil {
		return nil, err
	}

	groupExprs, groupKeys, err := buildGroups(q.GroupBy, plan)
	if err != nil {
		return nil, err
	}

	var sb strings.Builder
	args := make([]any, 0, 16)
	sb.WriteString("SELECT toStartOfInterval(window_start, INTERVAL ")
	sb.WriteString(strconv.FormatInt(stepSeconds, 10))
	sb.WriteString(" SECOND) AS bucket")
	for i, expr := range groupExprs {
		sb.WriteString(", ")
		sb.WriteString(expr)
		sb.WriteString(" AS g")
		sb.WriteString(strconv.Itoa(i))
	}
	sb.WriteString(`, sum(cpu_cost), sum(ram_cost), sum(gpu_cost), sum(pv_cost),
		sum(network_cost), sum(lb_cost), sum(shared_cost), sum(external_cost), sum(total_cost),
		sum(cpu_hours), sum(ram_byte_hours), sum(gpu_hours),
		sum(cpu_request_hours), sum(cpu_usage_hours), sum(ram_request_byte_hours), sum(ram_usage_byte_hours),
		toFloat64(dateDiff('second', min(window_start), max(window_end))) / 3600
		FROM `)
	sb.WriteString(plan.table)
	sb.WriteString(` FINAL
		WHERE window_start >= ? AND window_start < ?`)
	args = append(args, q.From.UTC(), q.To.UTC())
	if q.ExcludeSystem {
		sb.WriteString(" AND namespace NOT IN ('__idle__', '__unallocated__')")
	}

	if len(q.Clusters) > 0 {
		sb.WriteString(" AND cluster IN (")
		sb.WriteString(placeholders(len(q.Clusters)))
		sb.WriteString(")")
		for _, v := range q.Clusters {
			args = append(args, v)
		}
	}
	if len(q.Namespaces) > 0 {
		sb.WriteString(" AND namespace IN (")
		sb.WriteString(placeholders(len(q.Namespaces)))
		sb.WriteString(")")
		for _, v := range q.Namespaces {
			args = append(args, v)
		}
	}
	if len(q.Workloads) > 0 {
		sb.WriteString(" AND workload IN (")
		sb.WriteString(placeholders(len(q.Workloads)))
		sb.WriteString(")")
		for _, v := range q.Workloads {
			args = append(args, v)
		}
	}
	if len(q.Pods) > 0 {
		sb.WriteString(" AND pod IN (")
		sb.WriteString(placeholders(len(q.Pods)))
		sb.WriteString(")")
		for _, v := range q.Pods {
			args = append(args, v)
		}
	}
	if len(q.Nodes) > 0 {
		sb.WriteString(" AND node IN (")
		sb.WriteString(placeholders(len(q.Nodes)))
		sb.WriteString(")")
		for _, v := range q.Nodes {
			args = append(args, v)
		}
	}
	appendExcludeFilter(&sb, &args, "cluster", q.ExcludeClusters)
	appendExcludeFilter(&sb, &args, "namespace", q.ExcludeNamespaces)
	appendExcludeFilter(&sb, &args, "workload", q.ExcludeWorkloads)
	appendExcludeFilter(&sb, &args, "pod", q.ExcludePods)
	appendExcludeFilter(&sb, &args, "node", q.ExcludeNodes)
	for _, key := range sortedExclusionKeys(q.ExcludeLabels) {
		values := q.ExcludeLabels[key]
		if len(values) == 0 {
			continue
		}
		if !labelKeyRe.MatchString(key) {
			return nil, fmt.Errorf("invalid label exclusion %q", key)
		}
		sb.WriteString(" AND labels[?] NOT IN (")
		sb.WriteString(placeholders(len(values)))
		sb.WriteString(")")
		args = append(args, key)
		for _, v := range values {
			args = append(args, v)
		}
	}
	if plan.table == "label_rollups" {
		sb.WriteString(" AND label_key = ?")
		args = append(args, plan.labelKey)
		if len(q.Labels) == 1 {
			sb.WriteString(" AND label_value = ?")
			args = append(args, plan.labelValue)
		}
	} else {
		for _, key := range sortedKeys(q.Labels) {
			if !labelKeyRe.MatchString(key) {
				return nil, fmt.Errorf("invalid label filter %q", key)
			}
			sb.WriteString(" AND labels[?] = ?")
			args = append(args, key, q.Labels[key])
		}
	}

	sb.WriteString(" GROUP BY bucket")
	for i := range groupExprs {
		sb.WriteString(", g")
		sb.WriteString(strconv.Itoa(i))
	}
	sb.WriteString(" ORDER BY bucket")
	for i := range groupExprs {
		sb.WriteString(", g")
		sb.WriteString(strconv.Itoa(i))
	}

	rows, err := s.conn.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("query costs: %w", err)
	}
	defer rows.Close()

	out := make([]model.CostBucket, 0, 64)
	for rows.Next() {
		var (
			bucket                                                            time.Time
			cpu, ram, gpu, pv, network, lb, shared, external                  float64
			total, cpuHours, ramByteHours, gpuHours                           float64
			cpuReqHours, cpuUseHours, ramReqHours, ramUseHours, coverageHours float64
		)
		groupValues := make([]string, len(groupExprs))
		dest := make([]any, 0, 2+len(groupValues)+16)
		dest = append(dest, &bucket)
		for i := range groupValues {
			dest = append(dest, &groupValues[i])
		}
		dest = append(dest, &cpu, &ram, &gpu, &pv, &network, &lb, &shared, &external, &total, &cpuHours, &ramByteHours, &gpuHours, &cpuReqHours, &cpuUseHours, &ramReqHours, &ramUseHours, &coverageHours)
		if err := rows.Scan(dest...); err != nil {
			return nil, fmt.Errorf("scan cost row: %w", err)
		}
		groups := make(map[string]string, len(groupKeys))
		for i, key := range groupKeys {
			groups[key] = groupValues[i]
		}
		cpuEff, ramEff, totalEff := model.ComputeEfficiency(cpuUseHours, cpuReqHours, ramUseHours, ramReqHours, cpu, ram)
		out = append(out, model.CostBucket{
			Bucket:              bucket.UTC(),
			Groups:              groups,
			CPUCost:             cpu,
			RAMCost:             ram,
			GPUCost:             gpu,
			PVCost:              pv,
			NetworkCost:         network,
			LoadBalancerCost:    lb,
			SharedCost:          shared,
			ExternalCost:        external,
			TotalCost:           total,
			CPUCoreHours:        cpuHours,
			RAMByteHours:        ramByteHours,
			GPUHours:            gpuHours,
			CPURequestHours:     cpuReqHours,
			CPUUsageHours:       cpuUseHours,
			RAMRequestByteHours: ramReqHours,
			RAMUsageByteHours:   ramUseHours,
			CPUEfficiency:       cpuEff,
			RAMEfficiency:       ramEff,
			TotalEfficiency:     totalEff,
			CoverageHours:       coverageHours,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate cost rows: %w", err)
	}
	return out, nil
}

func (s *Store) Clusters(ctx context.Context) ([]model.ClusterInfo, error) {
	rows, err := s.conn.Query(ctx, `
		SELECT cluster, max(window_end) AS last_seen, sum(total_cost) AS total_cost
		FROM cost_rollups FINAL
		GROUP BY cluster
		ORDER BY cluster`)
	if err != nil {
		return nil, fmt.Errorf("query clusters: %w", err)
	}
	defer rows.Close()
	out := make([]model.ClusterInfo, 0, 8)
	for rows.Next() {
		var c model.ClusterInfo
		if err := rows.Scan(&c.Cluster, &c.LastSeen, &c.TotalCost); err != nil {
			return nil, fmt.Errorf("scan cluster: %w", err)
		}
		c.LastSeen = c.LastSeen.UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

// SpendForBudget sums total_cost for the given scope over [from, to).
func (s *Store) SpendForBudget(ctx context.Context, scopeType, scopeValue string, from, to time.Time) (float64, error) {
	table := "cost_rollups"
	var where string
	var args []any
	if scopeType == "label" {
		key, value, ok := strings.Cut(scopeValue, "=")
		if !ok || !labelKeyRe.MatchString(key) {
			return 0, fmt.Errorf("invalid label scope %q (want key=value)", scopeValue)
		}
		table = "label_rollups"
		where = " AND label_key = ? AND label_value = ?"
		args = []any{key, value}
	} else {
		var err error
		where, args, err = scopeWhere(scopeType, scopeValue)
		if err != nil {
			return 0, err
		}
	}
	query := "SELECT sum(total_cost) FROM " + table + " FINAL WHERE window_start >= ? AND window_start < ?" + where
	args = append([]any{from.UTC(), to.UTC()}, args...)
	var total float64
	if err := s.conn.QueryRow(ctx, query, args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("query spend: %w", err)
	}
	return total, nil
}

func scopeWhere(scopeType, scopeValue string) (string, []any, error) {
	switch scopeType {
	case "", "global":
		return "", nil, nil
	case "cluster":
		return " AND cluster = ?", []any{scopeValue}, nil
	case "namespace":
		return " AND namespace = ?", []any{scopeValue}, nil
	case "workload":
		return " AND workload = ?", []any{scopeValue}, nil
	case "label":
		key, value, ok := strings.Cut(scopeValue, "=")
		if !ok || !labelKeyRe.MatchString(key) {
			return "", nil, fmt.Errorf("invalid label scope %q (want key=value)", scopeValue)
		}
		return " AND labels[?] = ?", []any{key, value}, nil
	default:
		return "", nil, fmt.Errorf("invalid scope type %q", scopeType)
	}
}

func buildGroups(groupBy []string, plan queryPlan) ([]string, []string, error) {
	exprs := make([]string, 0, len(groupBy))
	keys := make([]string, 0, len(groupBy))
	seen := make(map[string]struct{}, len(groupBy))
	for _, raw := range groupBy {
		key := strings.TrimSpace(raw)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		expr, err := groupExpression(key, plan)
		if err != nil {
			return nil, nil, err
		}
		exprs = append(exprs, expr)
		keys = append(keys, key)
	}
	return exprs, keys, nil
}

func groupExpression(key string, plan queryPlan) (string, error) {
	if label, ok := strings.CutPrefix(key, "label:"); ok {
		if !labelKeyRe.MatchString(label) {
			return "", fmt.Errorf("invalid label group %q", key)
		}
		if plan.table == "label_rollups" {
			return "label_value", nil
		}
		return "labels['" + label + "']", nil
	}
	switch key {
	case "cluster", "namespace", "workload", "workload_kind", "workloadKind", "node", "pod", "container":
		if key == "workloadKind" {
			return "workload_kind", nil
		}
		return key, nil
	default:
		return "", fmt.Errorf("unsupported group by %q", key)
	}
}

func appendExcludeFilter(sb *strings.Builder, args *[]any, column string, values []string) {
	if len(values) == 0 {
		return
	}
	sb.WriteString(" AND ")
	sb.WriteString(column)
	sb.WriteString(" NOT IN (")
	sb.WriteString(placeholders(len(values)))
	sb.WriteString(")")
	for _, v := range values {
		*args = append(*args, v)
	}
}

func placeholders(n int) string {
	if n <= 0 {
		return ""
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

func sortedExclusionKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
