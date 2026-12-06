package clickhouse

import (
	"context"
	"fmt"

	"github.com/slim/kubeco/internal/model"
)

func (s *Store) InsertAlert(ctx context.Context, a model.Alert) error {
	err := s.conn.Exec(ctx, `INSERT INTO alerts (
		id, budget_id, name, scope_type, scope_value, spent, amount, severity, message, fired_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.BudgetID, a.Name, a.ScopeType, a.ScopeValue, a.Spent, a.Amount, a.Severity, a.Message, a.FiredAt,
	)
	if err != nil {
		return fmt.Errorf("insert alert: %w", err)
	}
	return nil
}

func (s *Store) ListAlerts(ctx context.Context, limit int) ([]model.Alert, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	rows, err := s.conn.Query(ctx, fmt.Sprintf(`
		SELECT id, budget_id, name, scope_type, scope_value, spent, amount, severity, message, fired_at
		FROM alerts
		ORDER BY fired_at DESC
		LIMIT %d`, limit))
	if err != nil {
		return nil, fmt.Errorf("query alerts: %w", err)
	}
	defer rows.Close()
	out := make([]model.Alert, 0, limit)
	for rows.Next() {
		var a model.Alert
		if err := rows.Scan(&a.ID, &a.BudgetID, &a.Name, &a.ScopeType, &a.ScopeValue, &a.Spent, &a.Amount, &a.Severity, &a.Message, &a.FiredAt); err != nil {
			return nil, fmt.Errorf("scan alert: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
