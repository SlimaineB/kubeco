package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/slim/kubeco/internal/model"
)

// QueryPVWaste returns unmounted persistent volume claims aggregated over the
// query range. Capacity is the latest reported claim size, cost is summed.
func (s *Store) QueryPVWaste(ctx context.Context, q model.CostQuery) ([]model.PVWaste, error) {
	var sb strings.Builder
	args := make([]any, 0, 8)
	sb.WriteString(`
		SELECT cluster, namespace, claim_name, pv, storage_class,
			max(capacity_bytes), any(price_per_gb_hour), sum(cost), max(window_end), any(currency)
		FROM pv_waste FINAL
		WHERE window_start >= ? AND window_start < ?`)
	args = append(args, q.From.UTC(), q.To.UTC())
	appendClusterFilter(&sb, &args, q.Clusters)
	if len(q.Namespaces) > 0 {
		sb.WriteString(" AND namespace IN (")
		sb.WriteString(placeholders(len(q.Namespaces)))
		sb.WriteString(")")
		for _, value := range q.Namespaces {
			args = append(args, value)
		}
	}
	appendExcludeFilter(&sb, &args, "cluster", q.ExcludeClusters)
	appendExcludeFilter(&sb, &args, "namespace", q.ExcludeNamespaces)
	sb.WriteString(" GROUP BY cluster, namespace, claim_name, pv, storage_class")
	sb.WriteString(" ORDER BY sum(cost) DESC")

	rows, err := s.conn.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("query pv waste: %w", err)
	}
	defer rows.Close()

	out := make([]model.PVWaste, 0, 16)
	for rows.Next() {
		var row model.PVWaste
		if err := rows.Scan(
			&row.Cluster, &row.Namespace, &row.ClaimName, &row.PV, &row.StorageClass,
			&row.CapacityBytes, &row.PricePerGBHour, &row.Cost, &row.WindowEnd, &row.Currency,
		); err != nil {
			return nil, fmt.Errorf("scan pv waste: %w", err)
		}
		row.WindowEnd = row.WindowEnd.UTC()
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate pv waste: %w", err)
	}
	return out, nil
}
