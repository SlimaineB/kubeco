package api

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/slim/kubeco/internal/delivery"
	"github.com/slim/kubeco/internal/model"
)

func TestBuildRightsizeTargetsScalesContainersProportionally(t *testing.T) {
	current := &delivery.Current{Containers: []delivery.Container{
		{Name: "app", CPURequest: 0.5, RAMRequestBytes: 256 * 1024 * 1024, CPULimit: 1, RAMLimitBytes: 512 * 1024 * 1024},
		{Name: "sidecar", CPURequest: 0.1, RAMRequestBytes: 64 * 1024 * 1024},
	}}
	targets, applied, err := buildRightsizeTargets(current, 0.3, 160*1024*1024)
	if err != nil {
		t.Fatalf("build targets: %v", err)
	}
	if len(applied) != 2 {
		t.Fatalf("unexpected applied containers: %+v", applied)
	}
	if applied[0].CPURequest != 0.25 || applied[0].RAMRequestBytes != 128*1024*1024 {
		t.Fatalf("unexpected app targets: %+v", applied[0])
	}
	if applied[1].CPURequest != 0.05 || applied[1].RAMRequestBytes != 32*1024*1024 {
		t.Fatalf("unexpected sidecar targets: %+v", applied[1])
	}
	patch, err := buildRightsizePatch(current, targets)
	if err != nil {
		t.Fatalf("build patch: %v", err)
	}
	var ops []map[string]any
	if err := json.Unmarshal([]byte(patch), &ops); err != nil {
		t.Fatalf("decode patch: %v", err)
	}
	if len(ops) != 4 || ops[0]["op"] != "add" || ops[0]["path"] != "/spec/template/spec/containers/0/resources/requests/cpu" {
		t.Fatalf("unexpected patch ops: %+v", ops)
	}
}

func TestBuildRightsizeTargetsRejectsLimitOverflow(t *testing.T) {
	current := &delivery.Current{Containers: []delivery.Container{{
		Name: "app", CPURequest: 0.5, RAMRequestBytes: 256 * 1024 * 1024, CPULimit: 0.6, RAMLimitBytes: 512 * 1024 * 1024,
	}}}
	if _, _, err := buildRightsizeTargets(current, 1, 256*1024*1024); err == nil {
		t.Fatal("expected limit overflow error")
	}
}

func TestActionPreviewWithoutArgo(t *testing.T) {
	s := &Server{}
	resp := s.actionPreview(t.Context(), "k3s", "web", "web", "")
	if resp.Available || resp.Reason == "" {
		t.Fatalf("expected unavailable preview, got %+v", resp)
	}
}

func TestNormalizeWorkloadSchedule(t *testing.T) {
	schedule, err := normalizeWorkloadSchedule(model.WorkloadSchedule{
		Cluster:           "k3s",
		Namespace:         "apps",
		Workload:          "web",
		Kind:              "Deployment",
		Replicas:          2,
		Enabled:           true,
		OperatingDays:     []int{5, 1, 1},
		OperatingStart:    "08:30",
		OperatingEnd:      "19:00",
		OperatingTimezone: "Europe/Paris",
	})
	if err != nil {
		t.Fatalf("normalize schedule: %v", err)
	}
	if schedule.ID == "" || schedule.Name != "apps/web" {
		t.Fatalf("unexpected schedule identity: %+v", schedule)
	}
	if len(schedule.OperatingDays) != 2 || schedule.OperatingDays[0] != 1 || schedule.OperatingDays[1] != 5 {
		t.Fatalf("unexpected operating days: %v", schedule.OperatingDays)
	}
	view := buildScheduleView(schedule, time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC))
	if !view.Managed || !view.Active || view.DesiredReplicas != 2 || view.NextChange == "" {
		t.Fatalf("unexpected schedule view: %+v", view)
	}
}
