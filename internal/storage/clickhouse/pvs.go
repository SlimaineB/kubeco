package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

// QueryPVs returns persistent volumes aggregated over a range. Each row is one
// PV with its claim metadata and the namespaces/workloads that used it.
func (s *Store) QueryPVs(ctx context.Context, from, to time.Time, clusters []string, exclusions model.ExclusionSettings) ([]model.PVAsset, error) {
	var sb strings.Builder
	args := make([]any, 0, 8)
	sb.WriteString(`
		SELECT cluster, pv, claim_name, claim_namespace, storage_class,
			arrayStringConcat(arrayFilter(x -> x != '', groupUniqArray(namespace)), ', '),
			arrayStringConcat(arrayFilter(x -> x != '', groupUniqArray(workload)), ', '),
			toUInt32(uniqExact(pod)),
			sum(byte_hours), sum(cost), max(capacity_bytes), max(window_end), any(currency)
		FROM pv_assets FINAL
		WHERE window_start >= ? AND window_start < ?`)
	args = append(args, from.UTC(), to.UTC())
	appendClusterFilter(&sb, &args, clusters)
	appendExclusionClauses(&sb, &args, exclusions, true, map[string]bool{
		"cluster": true, "namespace": true, "workload": true, "pod": true, "node": true,
	})
	sb.WriteString(" GROUP BY cluster, pv, claim_name, claim_namespace, storage_class")
	sb.WriteString(" ORDER BY sum(cost) DESC")

	rows, err := s.conn.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("query pv assets: %w", err)
	}
	defer rows.Close()

	out := make([]model.PVAsset, 0, 32)
	for rows.Next() {
		var a model.PVAsset
		var podCount uint32
		if err := rows.Scan(
			&a.Cluster, &a.PV, &a.ClaimName, &a.ClaimNamespace, &a.StorageClass,
			&a.Namespace, &a.Workload, &podCount,
			&a.ByteHours, &a.Cost, &a.CapacityBytes, &a.WindowEnd, &a.Currency,
		); err != nil {
			return nil, fmt.Errorf("scan pv asset: %w", err)
		}
		a.PodCount = int(podCount)
		a.WindowEnd = a.WindowEnd.UTC()
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pv assets: %w", err)
	}
	return out, nil
}
