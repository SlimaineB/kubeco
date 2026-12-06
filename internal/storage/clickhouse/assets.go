package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

// QueryNodes returns node-level cost and efficiency aggregated over a range.
// It uses pre-aggregated node assets unless exclusions require raw samples.
func (s *Store) QueryNodes(ctx context.Context, from, to time.Time, clusters []string, exclusions model.ExclusionSettings) ([]model.NodeAsset, error) {
	var sb strings.Builder
	args := make([]any, 0, 8)
	if nodeExclusionsNeedRaw(exclusions) {
		sb.WriteString(`
			SELECT cluster, node, any(currency),
				sum(cpu_request_hours), sum(cpu_usage_hours), sum(ram_request_byte_hours), sum(ram_usage_byte_hours),
				sum(cpu_cost), sum(ram_cost), sum(gpu_cost), sum(pv_cost), sum(network_cost), sum(lb_cost),
				sum(shared_cost), sum(external_cost), sum(total_cost),
				toUInt32(uniqExact(pod)), max(window_end)
			FROM cost_samples FINAL
			WHERE window_start >= ? AND window_start < ? AND node != ''`)
	} else {
		sb.WriteString(`
			SELECT cluster, node, any(currency),
				sum(cpu_request_hours), sum(cpu_usage_hours), sum(ram_request_byte_hours), sum(ram_usage_byte_hours),
				sum(cpu_cost), sum(ram_cost), sum(gpu_cost), sum(pv_cost), sum(network_cost), sum(lb_cost),
				sum(shared_cost), sum(external_cost), sum(total_cost),
				max(pod_count), max(window_end)
			FROM node_assets FINAL
			WHERE window_start >= ? AND window_start < ?`)
	}
	args = append(args, from.UTC(), to.UTC())
	appendClusterFilter(&sb, &args, clusters)
	if nodeExclusionsNeedRaw(exclusions) {
		appendExclusionClauses(&sb, &args, exclusions, true, map[string]bool{"cluster": true, "namespace": true, "workload": true, "pod": true, "node": true})
	} else {
		appendExclusionClauses(&sb, &args, exclusions, false, map[string]bool{"cluster": true, "node": true})
	}
	sb.WriteString(" GROUP BY cluster, node ORDER BY sum(total_cost) DESC")

	rows, err := s.conn.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("query node assets: %w", err)
	}
	defer rows.Close()

	out := make([]model.NodeAsset, 0, 64)
	for rows.Next() {
		var a model.NodeAsset
		var podCount uint32
		if err := rows.Scan(
			&a.Cluster, &a.Node, &a.Currency,
			&a.CPURequestHours, &a.CPUUsageHours, &a.RAMRequestByteHours, &a.RAMUsageByteHours,
			&a.CPUCost, &a.RAMCost, &a.GPUCost, &a.PVCost, &a.NetworkCost, &a.LoadBalancerCost,
			&a.SharedCost, &a.ExternalCost, &a.TotalCost,
			&podCount, &a.WindowEnd,
		); err != nil {
			return nil, fmt.Errorf("scan node asset: %w", err)
		}
		a.PodCount = int(podCount)
		a.WindowEnd = a.WindowEnd.UTC()
		a.CPUEfficiency, a.RAMEfficiency, _ = model.ComputeEfficiency(
			a.CPUUsageHours, a.CPURequestHours, a.RAMUsageByteHours, a.RAMRequestByteHours, a.CPUCost, a.RAMCost)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate node assets: %w", err)
	}
	return out, nil
}

func nodeExclusionsNeedRaw(settings model.ExclusionSettings) bool {
	for _, rule := range settings.Rules {
		if rule.Field == "namespace" || rule.Field == "workload" || rule.Field == "pod" || strings.HasPrefix(rule.Field, "label:") {
			return true
		}
	}
	return false
}
