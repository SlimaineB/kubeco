package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/model"
)

type Store interface {
	GetWorkloadSchedules(ctx context.Context) ([]model.WorkloadSchedule, error)
}

type Resolver interface {
	Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*argocd.Resolved, error)
	Workload(ctx context.Context, item *argocd.Resolved) (argocd.Workload, string, error)
	Patch(ctx context.Context, item *argocd.Resolved, patchType, patch string) error
}

type Scheduler struct {
	store    Store
	resolver Resolver
	logger   *slog.Logger
	interval time.Duration
}

func New(store Store, resolver Resolver, logger *slog.Logger, interval time.Duration) *Scheduler {
	if interval <= 0 {
		interval = time.Minute
	}
	return &Scheduler{store: store, resolver: resolver, logger: logger, interval: interval}
}

func (s *Scheduler) Run(ctx context.Context) error {
	if s == nil || s.resolver == nil {
		return nil
	}
	s.Reconcile(ctx, time.Now())
	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			s.Reconcile(ctx, now)
		}
	}
}

func (s *Scheduler) Reconcile(ctx context.Context, now time.Time) {
	if !s.enabled() {
		return
	}
	schedules, err := s.store.GetWorkloadSchedules(ctx)
	if err != nil {
		s.logger.Warn("workload schedules query failed", "err", err)
		return
	}
	for _, schedule := range schedules {
		if !schedule.Enabled {
			continue
		}
		desired, managed := schedule.DesiredReplicasAt(now)
		if !managed {
			continue
		}
		if err := s.apply(ctx, schedule, desired); err != nil {
			s.logger.Warn("workload schedule failed",
				"schedule", schedule.ID, "cluster", schedule.Cluster, "namespace", schedule.Namespace,
				"workload", schedule.Workload, "desired_replicas", desired, "err", err)
		}
	}
}

func (s *Scheduler) enabled() bool {
	if s == nil || s.resolver == nil {
		return false
	}
	if provider, ok := s.resolver.(interface{ Enabled() bool }); ok {
		return provider.Enabled()
	}
	return true
}

func (s *Scheduler) apply(ctx context.Context, schedule model.WorkloadSchedule, desired int32) error {
	resolved, err := s.resolver.Resolve(ctx, schedule.Cluster, schedule.Namespace, schedule.Workload, schedule.Kind)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	if !scalable(resolved.Kind) {
		return fmt.Errorf("%s is not scalable", resolved.Kind)
	}
	live, _, err := s.resolver.Workload(ctx, resolved)
	if err != nil {
		return fmt.Errorf("load workload: %w", err)
	}
	current := int32(1)
	if live.Spec.Replicas != nil {
		current = *live.Spec.Replicas
	}
	if current == desired {
		return nil
	}
	patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"replicas": desired}})
	if err := s.resolver.Patch(ctx, resolved, "merge", string(patch)); err != nil {
		return fmt.Errorf("patch: %w", err)
	}
	s.logger.Info("workload schedule applied",
		"schedule", schedule.ID, "app", resolved.App, "cluster", schedule.Cluster,
		"namespace", schedule.Namespace, "workload", schedule.Workload,
		"previous_replicas", current, "replicas", desired)
	return nil
}

func scalable(kind string) bool {
	return kind == "Deployment" || kind == "StatefulSet" || kind == "Rollout"
}
