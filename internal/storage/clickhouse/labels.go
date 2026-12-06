package clickhouse

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/model"
)

// LabelKeys returns the pod label keys discovered over a time range. It
// prefers pre-aggregated label rollups and falls back to raw samples for
// windows ingested before label rollups existed.
func (s *Store) LabelKeys(ctx context.Context, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelKeyInfo, error) {
	if exclusionsNeedRaw(opts.Exclusions) {
		return s.labelKeysSamples(ctx, from, to, clusters, opts)
	}
	out, err := s.labelKeysRollups(ctx, from, to, clusters, opts)
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	return s.labelKeysSamples(ctx, from, to, clusters, opts)
}

func (s *Store) labelKeysRollups(ctx context.Context, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelKeyInfo, error) {
	opts = opts.normalize()
	var sb strings.Builder
	args := []any{from.UTC(), to.UTC()}
	sb.WriteString(`
		SELECT label_key AS key, sum(pod_count) AS pods, sum(total_cost) AS cost
		FROM label_rollups FINAL
		WHERE window_start >= ? AND window_start < ?`)
	appendClusterFilter(&sb, &args, clusters)
	appendExclusionClauses(&sb, &args, opts.Exclusions, false, map[string]bool{"cluster": true, "namespace": true, "workload": true})
	if opts.Query != "" {
		sb.WriteString(" AND positionCaseInsensitiveUTF8(label_key, ?) > 0")
		args = append(args, opts.Query)
	}
	sb.WriteString(" GROUP BY key")
	sb.WriteString(listOrder(opts.Sort, opts.Order, "key"))
	sb.WriteString(" LIMIT ? OFFSET ?")
	args = append(args, opts.Limit, opts.Offset)
	return s.scanLabelKeys(ctx, sb.String(), args)
}

func (s *Store) labelKeysSamples(ctx context.Context, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelKeyInfo, error) {
	opts = opts.normalize()
	var sb strings.Builder
	args := []any{from.UTC(), to.UTC()}
	sb.WriteString(`
		SELECT arrayJoin(mapKeys(labels)) AS key, uniqExact(pod) AS pods, sum(total_cost) AS cost
		FROM cost_samples FINAL
		WHERE window_start >= ? AND window_start < ?`)
	appendClusterFilter(&sb, &args, clusters)
	appendExclusionClauses(&sb, &args, opts.Exclusions, true, map[string]bool{"cluster": true, "namespace": true, "workload": true, "pod": true, "node": true})
	if opts.Query != "" {
		sb.WriteString(" AND positionCaseInsensitiveUTF8(key, ?) > 0")
		args = append(args, opts.Query)
	}
	sb.WriteString(" GROUP BY key")
	sb.WriteString(listOrder(opts.Sort, opts.Order, "key"))
	sb.WriteString(" LIMIT ? OFFSET ?")
	args = append(args, opts.Limit, opts.Offset)
	return s.scanLabelKeys(ctx, sb.String(), args)
}

func (s *Store) scanLabelKeys(ctx context.Context, query string, args []any) ([]model.LabelKeyInfo, error) {
	rows, err := s.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query label keys: %w", err)
	}
	defer rows.Close()
	out := make([]model.LabelKeyInfo, 0, 32)
	for rows.Next() {
		var info model.LabelKeyInfo
		if err := rows.Scan(&info.Key, &info.Pods, &info.Cost); err != nil {
			return nil, fmt.Errorf("scan label key: %w", err)
		}
		if info.Key == "" {
			continue
		}
		out = append(out, info)
	}
	return out, rows.Err()
}

// LabelValues returns values for a label key, ordered by cost by default.
func (s *Store) LabelValues(ctx context.Context, key string, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelValueInfo, error) {
	if !labelKeyRe.MatchString(key) {
		return nil, fmt.Errorf("invalid label key %q", key)
	}
	if exclusionsNeedRaw(opts.Exclusions) {
		return s.labelValuesSamples(ctx, key, from, to, clusters, opts)
	}
	out, err := s.labelValuesRollups(ctx, key, from, to, clusters, opts)
	if err != nil {
		return nil, err
	}
	if len(out) > 0 {
		return out, nil
	}
	return s.labelValuesSamples(ctx, key, from, to, clusters, opts)
}

func (s *Store) labelValuesRollups(ctx context.Context, key string, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelValueInfo, error) {
	opts = opts.normalize()
	var sb strings.Builder
	args := []any{key, from.UTC(), to.UTC()}
	sb.WriteString(`
		SELECT label_value AS value, sum(pod_count) AS pods, sum(total_cost) AS cost
		FROM label_rollups FINAL
		WHERE label_key = ? AND window_start >= ? AND window_start < ?`)
	appendClusterFilter(&sb, &args, clusters)
	appendExclusionClauses(&sb, &args, opts.Exclusions, false, map[string]bool{"cluster": true, "namespace": true, "workload": true})
	if opts.Query != "" {
		sb.WriteString(" AND positionCaseInsensitiveUTF8(label_value, ?) > 0")
		args = append(args, opts.Query)
	}
	sb.WriteString(" GROUP BY value")
	sb.WriteString(listOrder(opts.Sort, opts.Order, "value"))
	sb.WriteString(" LIMIT ? OFFSET ?")
	args = append(args, opts.Limit, opts.Offset)
	return s.scanLabelValues(ctx, sb.String(), args)
}

func (s *Store) labelValuesSamples(ctx context.Context, key string, from, to time.Time, clusters []string, opts ValueListOptions) ([]model.LabelValueInfo, error) {
	opts = opts.normalize()
	var sb strings.Builder
	args := []any{key, from.UTC(), to.UTC(), key}
	sb.WriteString(`
		SELECT labels[?] AS value, uniqExact(pod) AS pods, sum(total_cost) AS cost
		FROM cost_samples FINAL
		WHERE window_start >= ? AND window_start < ? AND labels[?] != ''`)
	appendClusterFilter(&sb, &args, clusters)
	appendExclusionClauses(&sb, &args, opts.Exclusions, true, map[string]bool{"cluster": true, "namespace": true, "workload": true, "pod": true, "node": true})
	if opts.Query != "" {
		sb.WriteString(" AND positionCaseInsensitiveUTF8(value, ?) > 0")
		args = append(args, opts.Query)
	}
	sb.WriteString(" GROUP BY value")
	sb.WriteString(listOrder(opts.Sort, opts.Order, "value"))
	sb.WriteString(" LIMIT ? OFFSET ?")
	args = append(args, opts.Limit, opts.Offset)
	return s.scanLabelValues(ctx, sb.String(), args)
}

func (s *Store) scanLabelValues(ctx context.Context, query string, args []any) ([]model.LabelValueInfo, error) {
	rows, err := s.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("query label values: %w", err)
	}
	defer rows.Close()
	out := make([]model.LabelValueInfo, 0, 32)
	for rows.Next() {
		var info model.LabelValueInfo
		if err := rows.Scan(&info.Value, &info.Pods, &info.Cost); err != nil {
			return nil, fmt.Errorf("scan label value: %w", err)
		}
		out = append(out, info)
	}
	return out, rows.Err()
}

func appendClusterFilter(sb *strings.Builder, args *[]any, clusters []string) {
	if len(clusters) == 0 {
		return
	}
	sb.WriteString(" AND cluster IN (")
	sb.WriteString(placeholders(len(clusters)))
	sb.WriteString(")")
	for _, c := range clusters {
		*args = append(*args, c)
	}
}
