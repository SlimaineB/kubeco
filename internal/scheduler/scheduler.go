package scheduler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/slim/kubeco/internal/delivery"
	"github.com/slim/kubeco/internal/model"
)

type Store interface {
	GetWorkloadSchedules(ctx context.Context) ([]model.WorkloadSchedule, error)
	InsertActionAudit(ctx context.Context, audit model.ActionAudit) error
}

type Delivery interface {
	Enabled() bool
	Resolve(ctx context.Context, cluster, namespace, workload, kind string) (*delivery.Workload, error)
	Patch(ctx context.Context, workload *delivery.Workload, patchType, patch string) error
}

type Scheduler struct {
	store    Store
	delivery Delivery
	logger   *slog.Logger
	interval time.Duration
}

func New(store Store, deliverySvc Delivery, logger *slog.Logger, interval time.Duration) *Scheduler {
	if interval <= 0 {
		interval = time.Minute
	}
	return &Scheduler{store: store, delivery: deliverySvc, logger: logger, interval: interval}
}

func (s *Scheduler) Run(ctx context.Context) error {
	if s == nil || s.delivery == nil {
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
	return s != nil && s.delivery != nil && s.delivery.Enabled()
}

func (s *Scheduler) apply(ctx context.Context, schedule model.WorkloadSchedule, desired int32) error {
	item, err := s.delivery.Resolve(ctx, schedule.Cluster, schedule.Namespace, schedule.Workload, schedule.Kind)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}
	if !scalable(item.Kind) {
		return fmt.Errorf("%s is not scalable", item.Kind)
	}
	current := int32(1)
	if item.Current != nil && item.Current.Replicas != nil {
		current = *item.Current.Replicas
	}
	if current == desired {
		return nil
	}
	patch, _ := json.Marshal(map[string]any{"spec": map[string]any{"replicas": desired}})
	if err := s.delivery.Patch(ctx, item, "merge", string(patch)); err != nil {
		s.recordAudit(ctx, schedule, item, "error", err.Error(), current, desired)
		return fmt.Errorf("patch: %w", err)
	}
	s.recordAudit(ctx, schedule, item, "success", fmt.Sprintf("scaled to %d replica(s)", desired), current, desired)
	s.logger.Info("workload schedule applied",
		"schedule", schedule.ID, "provider", item.Provider, "app", item.Application, "cluster", item.Cluster,
		"namespace", item.Namespace, "workload", item.Name,
		"previous_replicas", current, "replicas", desired)
	return nil
}

func scaleAuditSnapshot(current *delivery.Current, replicas int32) string {
	cpu, ram := current.RequestTotals()
	data, _ := json.Marshal(map[string]any{
		"replicas":        replicas,
		"cpuRequest":      cpu * float64(replicas),
		"ramRequestBytes": ram * float64(replicas),
	})
	return string(data)
}

func (s *Scheduler) recordAudit(ctx context.Context, schedule model.WorkloadSchedule, item *delivery.Workload, status, message string, before, after int32) {
	audit := model.ActionAudit{
		ID:        uuid.NewString(),
		Timestamp: time.Now().UTC(),
		Actor:     "scheduler",
		Provider:  item.Provider,
		Action:    "scale",
		Cluster:   item.Cluster,
		Namespace: item.Namespace,
		Kind:      item.Kind,
		Workload:  item.Name,
		Status:    status,
		Message:   message,
		Before:    scaleAuditSnapshot(item.Current, before),
		After:     scaleAuditSnapshot(item.Current, after),
	}
	if err := s.store.InsertActionAudit(ctx, audit); err != nil {
		s.logger.Warn("workload schedule audit failed", "schedule", schedule.ID, "err", err)
	}
}

func scalable(kind string) bool {
	return kind == "Deployment" || kind == "StatefulSet" || kind == "Rollout"
}
