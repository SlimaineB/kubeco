package clickhouse

import (
	"context"
	"fmt"
	"strings"

	"github.com/slim/kubeco/internal/model"
)

func (s *Store) InsertActionAudit(ctx context.Context, a model.ActionAudit) error {
	err := s.conn.Exec(ctx, `INSERT INTO action_audit (
		id, timestamp, actor, provider, action, cluster, namespace, kind, workload, status, message, before, after
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Timestamp, a.Actor, a.Provider, a.Action, a.Cluster, a.Namespace, a.Kind, a.Workload, a.Status, a.Message, a.Before, a.After,
	)
	if err != nil {
		return fmt.Errorf("insert action audit: %w", err)
	}
	return nil
}

func (s *Store) ListActionAudits(ctx context.Context, query model.ActionAuditQuery) ([]model.ActionAudit, error) {
	limit := query.Limit
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	var where []string
	var args []any
	if query.Cluster != "" {
		where = append(where, "cluster = ?")
		args = append(args, query.Cluster)
	}
	if query.Namespace != "" {
		where = append(where, "namespace = ?")
		args = append(args, query.Namespace)
	}
	if query.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, query.Kind)
	}
	if query.Workload != "" {
		where = append(where, "workload = ?")
		args = append(args, query.Workload)
	}
	if !query.From.IsZero() {
		where = append(where, "timestamp >= ?")
		args = append(args, query.From.UTC())
	}
	if !query.To.IsZero() {
		where = append(where, "timestamp < ?")
		args = append(args, query.To.UTC())
	}
	stmt := `
		SELECT id, timestamp, actor, provider, action, cluster, namespace, kind, workload, status, message, before, after
		FROM action_audit`
	if len(where) > 0 {
		stmt += " WHERE " + strings.Join(where, " AND ")
	}
	stmt += fmt.Sprintf(" ORDER BY timestamp DESC LIMIT %d", limit)
	rows, err := s.conn.Query(ctx, stmt, args...)
	if err != nil {
		return nil, fmt.Errorf("query action audit: %w", err)
	}
	defer rows.Close()
	out := make([]model.ActionAudit, 0, limit)
	for rows.Next() {
		var a model.ActionAudit
		if err := rows.Scan(&a.ID, &a.Timestamp, &a.Actor, &a.Provider, &a.Action, &a.Cluster, &a.Namespace, &a.Kind, &a.Workload, &a.Status, &a.Message, &a.Before, &a.After); err != nil {
			return nil, fmt.Errorf("scan action audit: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
