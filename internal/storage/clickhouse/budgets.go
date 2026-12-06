package clickhouse

import (
	"context"
	"fmt"

	"github.com/slim/kubeco/internal/model"
)

func (s *Store) ListBudgets(ctx context.Context) ([]model.Budget, error) {
	rows, err := s.conn.Query(ctx, `
		SELECT id, name, scope_type, scope_value, amount, currency, period, warn_ratio, created_at, updated_at
		FROM budgets FINAL
		ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("query budgets: %w", err)
	}
	defer rows.Close()
	out := make([]model.Budget, 0, 16)
	for rows.Next() {
		var b model.Budget
		if err := rows.Scan(&b.ID, &b.Name, &b.ScopeType, &b.ScopeValue, &b.Amount, &b.Currency, &b.Period, &b.WarnRatio, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan budget: %w", err)
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *Store) GetBudget(ctx context.Context, id string) (model.Budget, bool, error) {
	rows, err := s.conn.Query(ctx, `
		SELECT id, name, scope_type, scope_value, amount, currency, period, warn_ratio, created_at, updated_at
		FROM budgets FINAL
		WHERE id = ?`, id)
	if err != nil {
		return model.Budget{}, false, fmt.Errorf("query budget: %w", err)
	}
	defer rows.Close()
	if !rows.Next() {
		return model.Budget{}, false, rows.Err()
	}
	var b model.Budget
	if err := rows.Scan(&b.ID, &b.Name, &b.ScopeType, &b.ScopeValue, &b.Amount, &b.Currency, &b.Period, &b.WarnRatio, &b.CreatedAt, &b.UpdatedAt); err != nil {
		return model.Budget{}, false, fmt.Errorf("scan budget: %w", err)
	}
	return b, true, rows.Err()
}

func (s *Store) UpsertBudget(ctx context.Context, b model.Budget) error {
	err := s.conn.Exec(ctx, `INSERT INTO budgets (
		id, name, scope_type, scope_value, amount, currency, period, warn_ratio, created_at, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		b.ID, b.Name, b.ScopeType, b.ScopeValue, b.Amount, b.Currency, b.Period, b.WarnRatio, b.CreatedAt, b.UpdatedAt,
	)
	if err != nil {
		return fmt.Errorf("upsert budget: %w", err)
	}
	return nil
}

func (s *Store) DeleteBudget(ctx context.Context, id string) error {
	if err := s.conn.Exec(ctx, "DELETE FROM budgets WHERE id = ?", id); err != nil {
		return fmt.Errorf("delete budget: %w", err)
	}
	return nil
}
