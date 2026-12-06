package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

// ValueListOptions controls server-side search, sorting and pagination for
// distinct filter values. Query is matched case-insensitively.
type ValueListOptions struct {
	Query      string
	Limit      int
	Offset     int
	Sort       string
	Order      string
	Exclusions model.ExclusionSettings
}

func (o ValueListOptions) normalize() ValueListOptions {
	if o.Limit <= 0 || o.Limit > 200 {
		o.Limit = 20
	}
	if o.Offset < 0 {
		o.Offset = 0
	}
	if o.Sort != "name" && o.Sort != "pods" {
		o.Sort = "cost"
	}
	if o.Order != "asc" && o.Order != "desc" {
		o.Order = "desc"
	}
	return o
}

func listOrder(sort, order, nameCol string) string {
	col := "cost"
	switch sort {
	case "name":
		col = nameCol
	case "pods":
		col = "pods"
	}
	dir := "DESC"
	if order == "asc" {
		dir = "ASC"
	}
	return " ORDER BY " + col + " " + dir + ", " + nameCol + " ASC"
}

func filterField(field string) (table, column string, ok bool) {
	switch field {
	case "namespace":
		return "cost_rollups", "namespace", true
	case "workload":
		return "cost_rollups", "workload", true
	case "pod":
		return "cost_samples", "pod", true
	case "node":
		return "node_assets", "node", true
	case "cluster":
		return "cost_rollups", "cluster", true
	default:
		return "", "", false
	}
}

// FilterValues searches distinct values for a filterable allocation field.
func (s *Store) FilterValues(ctx context.Context, field string, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelValueInfo, error) {
	table, column, ok := filterField(field)
	if !ok {
		return nil, fmt.Errorf("unsupported filter field %q", field)
	}
	opts = opts.normalize()

	var sb strings.Builder
	args := []any{from.UTC(), to.UTC()}
	sb.WriteString("SELECT ")
	sb.WriteString(column)
	sb.WriteString(" AS value, ")
	if column == "pod" {
		sb.WriteString("uniqExact(pod) AS pods")
	} else {
		sb.WriteString("toUInt64(0) AS pods")
	}
	sb.WriteString(", sum(total_cost) AS cost FROM ")
	sb.WriteString(table)
	sb.WriteString(" FINAL WHERE window_start >= ? AND window_start < ? AND ")
	sb.WriteString(column)
	sb.WriteString(" != ''")
	if field == "namespace" || field == "workload" {
		sb.WriteString(" AND namespace NOT IN ('__idle__', '__unallocated__')")
	}
	appendClusterFilter(&sb, &args, clusters)
	switch table {
	case "cost_rollups":
		appendExclusionClauses(&sb, &args, opts.Exclusions, false, map[string]bool{"cluster": true, "namespace": true, "workload": true})
	case "cost_samples":
		appendExclusionClauses(&sb, &args, opts.Exclusions, true, map[string]bool{"cluster": true, "namespace": true, "workload": true, "pod": true, "node": true})
	case "node_assets":
		appendExclusionClauses(&sb, &args, opts.Exclusions, false, map[string]bool{"cluster": true, "node": true})
	}
	if opts.Query != "" {
		sb.WriteString(" AND positionCaseInsensitiveUTF8(")
		sb.WriteString(column)
		sb.WriteString(", ?) > 0")
		args = append(args, opts.Query)
	}
	sb.WriteString(" GROUP BY value")
	sb.WriteString(listOrder(opts.Sort, opts.Order, "value"))
	sb.WriteString(" LIMIT ? OFFSET ?")
	args = append(args, opts.Limit, opts.Offset)
	return s.scanLabelValues(ctx, sb.String(), args)
}
