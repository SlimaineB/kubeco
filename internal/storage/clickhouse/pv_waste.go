package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/slim/kubeco/internal/model"
)

// PVWasteOptions controls server-side search, sorting and pagination for
// unmounted persistent volume claims. Limit <= 0 disables pagination.
type PVWasteOptions struct {
	Query         string
	Limit         int
	Offset        int
	Sort          string
	Order         string
	MonthlyHours  float64
	MonthlyFactor float64
}

type PVWasteResult struct {
	Rows               []model.PVWaste
	TotalRows          int
	TotalCapacityBytes float64
	TotalCost          float64
	TotalMonthlyCost   float64
}

func (o PVWasteOptions) normalize() PVWasteOptions {
	if o.Limit < 0 {
		o.Limit = 0
	}
	if o.Limit > 500 {
		o.Limit = 500
	}
	if o.Offset < 0 {
		o.Offset = 0
	}
	switch o.Sort {
	case "claimName", "namespace", "pv", "cluster", "storageClass", "capacityBytes", "cost", "monthlyCost":
	default:
		o.Sort = "monthlyCost"
	}
	if o.Order != "asc" && o.Order != "desc" {
		o.Order = "desc"
	}
	if o.MonthlyHours <= 0 {
		o.MonthlyHours = 730
	}
	if o.MonthlyFactor <= 0 {
		o.MonthlyFactor = 1
	}
	return o
}

func pvWasteWhere(q model.CostQuery, search string) (string, []any) {
	var sb strings.Builder
	args := make([]any, 0, 8)
	sb.WriteString(" WHERE window_start >= ? AND window_start < ?")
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
	if search != "" {
		sb.WriteString(" AND (positionCaseInsensitiveUTF8(cluster, ?) > 0")
		sb.WriteString(" OR positionCaseInsensitiveUTF8(namespace, ?) > 0")
		sb.WriteString(" OR positionCaseInsensitiveUTF8(claim_name, ?) > 0")
		sb.WriteString(" OR positionCaseInsensitiveUTF8(pv, ?) > 0")
		sb.WriteString(" OR positionCaseInsensitiveUTF8(storage_class, ?) > 0)")
		for i := 0; i < 5; i++ {
			args = append(args, search)
		}
	}
	return sb.String(), args
}

func pvWasteMonthlyExpr() string {
	return "if(any(price_per_gb_hour) > 0, toFloat64(max(capacity_bytes)) / 1073741824.0 * any(price_per_gb_hour) * ?, sum(cost) * ?)"
}

func pvWasteOrder(sort, order string) string {
	col := "monthly_cost"
	switch sort {
	case "claimName":
		col = "claim_name"
	case "namespace":
		col = "namespace"
	case "pv":
		col = "pv"
	case "cluster":
		col = "cluster"
	case "storageClass":
		col = "storage_class"
	case "capacityBytes":
		col = "capacity_bytes"
	case "cost":
		col = "cost"
	}
	dir := "DESC"
	if order == "asc" {
		dir = "ASC"
	}
	return " ORDER BY " + col + " " + dir + ", namespace ASC, claim_name ASC, pv ASC"
}

// QueryPVWaste returns unmounted persistent volume claims aggregated over the
// query range. Capacity is the latest reported claim size, cost is summed.
func (s *Store) QueryPVWaste(ctx context.Context, q model.CostQuery, opts PVWasteOptions) (PVWasteResult, error) {
	opts = opts.normalize()
	where, whereArgs := pvWasteWhere(q, strings.TrimSpace(opts.Query))
	result := PVWasteResult{Rows: make([]model.PVWaste, 0, 16)}

	var summary strings.Builder
	summaryArgs := []any{opts.MonthlyHours, opts.MonthlyFactor}
	summary.WriteString("SELECT count(), sum(pv_capacity), sum(window_cost), sum(monthly_cost) FROM (")
	summary.WriteString("SELECT max(capacity_bytes) AS pv_capacity, sum(cost) AS window_cost, ")
	summary.WriteString(pvWasteMonthlyExpr())
	summary.WriteString(" AS monthly_cost FROM pv_waste FINAL")
	summary.WriteString(where)
	summary.WriteString(" GROUP BY cluster, namespace, claim_name, pv, storage_class)")
	summaryArgs = append(summaryArgs, whereArgs...)
	var totalRows uint64
	if err := s.conn.QueryRow(ctx, summary.String(), summaryArgs...).Scan(
		&totalRows, &result.TotalCapacityBytes, &result.TotalCost, &result.TotalMonthlyCost,
	); err != nil {
		return result, fmt.Errorf("query pv waste totals: %w", err)
	}
	result.TotalRows = int(totalRows)

	var sb strings.Builder
	args := []any{opts.MonthlyHours, opts.MonthlyFactor}
	sb.WriteString("SELECT cluster, namespace, claim_name, pv, storage_class, ")
	sb.WriteString("max(capacity_bytes), any(price_per_gb_hour), sum(cost), max(window_end), any(currency), ")
	sb.WriteString(pvWasteMonthlyExpr())
	sb.WriteString(" AS monthly_cost FROM pv_waste FINAL")
	sb.WriteString(where)
	sb.WriteString(" GROUP BY cluster, namespace, claim_name, pv, storage_class")
	sb.WriteString(pvWasteOrder(opts.Sort, opts.Order))
	args = append(args, whereArgs...)
	if opts.Limit > 0 {
		sb.WriteString(" LIMIT ? OFFSET ?")
		args = append(args, opts.Limit, opts.Offset)
	}

	rows, err := s.conn.Query(ctx, sb.String(), args...)
	if err != nil {
		return result, fmt.Errorf("query pv waste: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var row model.PVWaste
		var monthlyCost float64
		if err := rows.Scan(
			&row.Cluster, &row.Namespace, &row.ClaimName, &row.PV, &row.StorageClass,
			&row.CapacityBytes, &row.PricePerGBHour, &row.Cost, &row.WindowEnd, &row.Currency,
			&monthlyCost,
		); err != nil {
			return result, fmt.Errorf("scan pv waste: %w", err)
		}
		row.WindowEnd = row.WindowEnd.UTC()
		row.MonthlyCost = monthlyCost
		result.Rows = append(result.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return result, fmt.Errorf("iterate pv waste: %w", err)
	}
	return result, nil
}
