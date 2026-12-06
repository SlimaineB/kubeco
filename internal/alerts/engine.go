package alerts

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/storage/clickhouse"
)

// Engine evaluates budget thresholds and persists alerts, with a per-budget
// cooldown to avoid spamming the alerts table every interval.
type Engine struct {
	cfg    config.AlertsConfig
	store  *clickhouse.Store
	logger *slog.Logger

	mu        sync.Mutex
	lastFired map[string]time.Time
	now       func() time.Time
}

func New(cfg config.AlertsConfig, store *clickhouse.Store, logger *slog.Logger) *Engine {
	return &Engine{
		cfg:       cfg,
		store:     store,
		logger:    logger,
		lastFired: make(map[string]time.Time),
		now:       time.Now,
	}
}

func (e *Engine) Run(ctx context.Context) error {
	ticker := time.NewTicker(e.cfg.EvalInterval.Std())
	defer ticker.Stop()
	if err := e.Evaluate(ctx); err != nil {
		e.logger.Error("alert evaluation failed", "err", err)
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := e.Evaluate(ctx); err != nil {
				e.logger.Error("alert evaluation failed", "err", err)
			}
		}
	}
}

func (e *Engine) Evaluate(ctx context.Context) error {
	budgets, err := e.store.ListBudgets(ctx)
	if err != nil {
		return err
	}
	now := e.now().UTC()
	cooldown := e.cfg.Cooldown.Std()
	warnRatio := e.cfg.WarnRatio
	if warnRatio <= 0 || warnRatio > 1 {
		warnRatio = 0.8
	}
	for _, b := range budgets {
		if b.Amount <= 0 {
			continue
		}
		from, to := periodRange(b.Period, now)
		spent, err := e.store.SpendForBudget(ctx, b.ScopeType, b.ScopeValue, from, to)
		if err != nil {
			e.logger.Error("budget spend query failed", "budget", b.ID, "err", err)
			continue
		}
		ratio := spent / b.Amount
		severity := ""
		switch {
		case ratio >= 1:
			severity = "critical"
		case ratio >= warnRatio:
			severity = "warning"
		}
		if severity == "" {
			continue
		}
		if !e.allow(b.ID, now, cooldown) {
			continue
		}
		alert := model.Alert{
			ID:         uuid.NewString(),
			BudgetID:   b.ID,
			Name:       b.Name,
			ScopeType:  b.ScopeType,
			ScopeValue: b.ScopeValue,
			Spent:      spent,
			Amount:     b.Amount,
			Severity:   severity,
			Message: fmt.Sprintf("%s budget %q at %.0f%% (%.2f / %.2f %s over %s)",
				severity, b.Name, ratio*100, spent, b.Amount, b.Currency, b.Period),
			FiredAt: now,
		}
		if err := e.store.InsertAlert(ctx, alert); err != nil {
			e.logger.Error("insert alert failed", "budget", b.ID, "err", err)
			continue
		}
		e.markFired(b.ID, now)
		e.logger.Warn("budget alert fired",
			"budget", b.Name,
			"severity", severity,
			"spent", spent,
			"amount", b.Amount,
			"period", b.Period,
		)
	}
	return nil
}

func (e *Engine) allow(id string, now time.Time, cooldown time.Duration) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if last, ok := e.lastFired[id]; ok && cooldown > 0 && now.Sub(last) < cooldown {
		return false
	}
	return true
}

func (e *Engine) markFired(id string, now time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.lastFired[id] = now
}

func periodRange(period string, now time.Time) (time.Time, time.Time) {
	switch period {
	case "daily":
		return time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC), now
	case "monthly":
		return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC), now
	default:
		return now.AddDate(0, 0, -30), now
	}
}
