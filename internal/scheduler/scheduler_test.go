package scheduler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/slim/kubeco/internal/argocd"
	"github.com/slim/kubeco/internal/model"
)

type fakeStore struct {
	schedules []model.WorkloadSchedule
}

func (f fakeStore) GetWorkloadSchedules(context.Context) ([]model.WorkloadSchedule, error) {
	return f.schedules, nil
}

type fakeResolver struct {
	replicas int32
	patches  []int32
}

func (f *fakeResolver) Resolve(context.Context, string, string, string, string) (*argocd.Resolved, error) {
	return &argocd.Resolved{App: "app", Kind: "Deployment", Name: "web"}, nil
}

func (f *fakeResolver) Workload(context.Context, *argocd.Resolved) (argocd.Workload, string, error) {
	var workload argocd.Workload
	workload.Spec.Replicas = &f.replicas
	return workload, "", nil
}

func (f *fakeResolver) Patch(_ context.Context, _ *argocd.Resolved, _ string, patch string) error {
	var body struct {
		Spec struct {
			Replicas int32 `json:"replicas"`
		} `json:"spec"`
	}
	if err := json.Unmarshal([]byte(patch), &body); err != nil {
		return err
	}
	f.replicas = body.Spec.Replicas
	f.patches = append(f.patches, body.Spec.Replicas)
	return nil
}

func TestReconcileScalesDownAndUp(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	schedule := model.DefaultWorkloadSchedule()
	schedule.ID = "sched-1"
	schedule.Cluster = "k3s"
	schedule.Namespace = "apps"
	schedule.Workload = "web"
	schedule.Kind = "Deployment"
	schedule.Replicas = 2
	schedule.OperatingDays = []int{1, 2, 3, 4, 5}
	schedule.OperatingStart = "09:00"
	schedule.OperatingEnd = "18:00"
	schedule.OperatingTimezone = "Europe/Paris"

	resolver := &fakeResolver{replicas: 2}
	s := New(fakeStore{schedules: []model.WorkloadSchedule{schedule}}, resolver, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Minute)

	mondayNoon := time.Date(2026, 12, 7, 12, 0, 0, 0, paris)
	s.Reconcile(context.Background(), mondayNoon)
	if len(resolver.patches) != 0 {
		t.Fatalf("expected no patch inside hours, got %v", resolver.patches)
	}

	saturday := time.Date(2026, 12, 12, 12, 0, 0, 0, paris)
	s.Reconcile(context.Background(), saturday)
	if len(resolver.patches) != 1 || resolver.patches[0] != 0 {
		t.Fatalf("expected scale down, got %v", resolver.patches)
	}

	s.Reconcile(context.Background(), mondayNoon)
	if len(resolver.patches) != 2 || resolver.patches[1] != 2 {
		t.Fatalf("expected scale up, got %v", resolver.patches)
	}
}

func TestReconcileIgnoresDisabled(t *testing.T) {
	schedule := model.DefaultWorkloadSchedule()
	schedule.Enabled = false
	resolver := &fakeResolver{replicas: 2}
	s := New(fakeStore{schedules: []model.WorkloadSchedule{schedule}}, resolver, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Minute)
	s.Reconcile(context.Background(), time.Now())
	if len(resolver.patches) != 0 {
		t.Fatalf("expected no patches, got %v", resolver.patches)
	}
}
