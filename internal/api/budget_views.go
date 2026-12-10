package api

import (
	"context"
	"fmt"
	"time"

	"github.com/slim/kubeco/internal/model"
)

type budgetView struct {
	model.Budget
	Spent          float64   `json:"spent"`
	Remaining      float64   `json:"remaining"`
	Ratio          float64   `json:"ratio"`
	Projected      float64   `json:"projected"`
	ProjectedRatio float64   `json:"projectedRatio"`
	ElapsedRatio   float64   `json:"elapsedRatio"`
	PeriodStart    time.Time `json:"periodStart"`
	PeriodEnd      time.Time `json:"periodEnd"`
	Status         string    `json:"status"`
}

func (s *Server) budgetViews(ctx context.Context, budgets []model.Budget, now time.Time) ([]budgetView, error) {
	views := make([]budgetView, 0, len(budgets))
	for _, budget := range budgets {
		start, end := model.BudgetPeriod(budget.Period, now)
		spent, err := s.store.SpendForBudget(ctx, budget.ScopeType, budget.ScopeValue, start, now)
		if err != nil {
			return nil, fmt.Errorf("budget %q spend: %w", budget.Name, err)
		}
		view := budgetView{
			Budget:      budget,
			Spent:       spent,
			Remaining:   budget.Amount - spent,
			PeriodStart: start,
			PeriodEnd:   end,
		}
		if budget.Amount > 0 {
			view.Ratio = spent / budget.Amount
		}
		elapsed := 0.0
		if end.After(start) {
			elapsed = now.Sub(start).Seconds() / end.Sub(start).Seconds()
			if elapsed < 0 {
				elapsed = 0
			}
			if elapsed > 1 {
				elapsed = 1
			}
		}
		view.ElapsedRatio = elapsed
		view.Projected = spent
		if budget.Period != "rolling30d" && elapsed > 0.02 && elapsed < 1 {
			view.Projected = spent / elapsed
		}
		if budget.Amount > 0 {
			view.ProjectedRatio = view.Projected / budget.Amount
		}
		warnRatio := budget.WarnRatio
		if warnRatio <= 0 || warnRatio > 1 {
			warnRatio = 0.8
		}
		switch {
		case view.Ratio >= 1:
			view.Status = "critical"
		case view.Ratio >= warnRatio:
			view.Status = "warning"
		default:
			view.Status = "ok"
		}
		views = append(views, view)
	}
	return views, nil
}
