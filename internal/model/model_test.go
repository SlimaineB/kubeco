package model

import (
	"testing"
	"time"
)

func TestCommitmentDiscount(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	commitments := []Commitment{
		{ScopeType: "cluster", ScopeValue: "other", DiscountPercent: 50, Enabled: true},
		{ScopeType: "label", ScopeValue: "team=platform", DiscountPercent: 30, StartDate: "2026-01-01", EndDate: "2026-01-31", Enabled: true},
	}
	if got := CommitmentDiscount(commitments, start, "prod", "api", "web", "node-a", map[string]string{"team": "platform"}); got != 30 {
		t.Fatalf("expected 30%% discount, got %v", got)
	}
	if got := CommitmentDiscount(commitments, start.AddDate(0, 1, 0), "prod", "api", "web", "node-a", map[string]string{"team": "platform"}); got != 0 {
		t.Fatalf("expected expired commitment to be ignored, got %v", got)
	}
	if got := CommitmentDiscount(commitments, start, "prod", "api", "web", "node-a", map[string]string{"team": "data"}); got != 0 {
		t.Fatalf("expected label mismatch to be ignored, got %v", got)
	}
}

func TestOperatingScheduleHours(t *testing.T) {
	hours, err := MonthlyHoursForSchedule([]int{1, 2, 3, 4, 5}, "09:00", "18:00")
	if err != nil {
		t.Fatalf("monthly hours: %v", err)
	}
	want := 45.0 * 365.0 / 7.0 / 12.0
	if diff := hours - want; diff > 0.001 || diff < -0.001 {
		t.Fatalf("monthly hours = %v, want %v", hours, want)
	}
	settings := DefaultSavingsSettings()
	settings.UseOperatingHours = true
	settings.OperatingDays = []int{1, 2, 3, 4, 5}
	settings.OperatingStart = "09:00"
	settings.OperatingEnd = "18:00"
	settings.MonthlyHours = 730
	if got := settings.EffectiveMonthlyHours(); got != hours {
		t.Fatalf("effective monthly hours = %v, want %v", got, hours)
	}
}

func TestOperatingWindowActiveAt(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	days := []int{1}
	if !OperatingWindowActiveAt(days, "22:00", "06:00", "Europe/Paris", time.Date(2026, 12, 7, 23, 0, 0, 0, paris)) {
		t.Fatal("expected Monday night to be active")
	}
	if !OperatingWindowActiveAt(days, "22:00", "06:00", "Europe/Paris", time.Date(2026, 12, 8, 2, 0, 0, 0, paris)) {
		t.Fatal("expected overnight window to stay active after midnight")
	}
	if OperatingWindowActiveAt(days, "22:00", "06:00", "Europe/Paris", time.Date(2026, 12, 8, 7, 0, 0, 0, paris)) {
		t.Fatal("expected Tuesday morning to be inactive")
	}
	if !OperatingWindowActiveAt([]int{1, 2, 3, 4, 5}, "09:00", "18:00", "Europe/Paris", time.Date(2026, 12, 7, 12, 0, 0, 0, paris)) {
		t.Fatal("expected Monday noon to be active")
	}
	if OperatingWindowActiveAt([]int{1, 2, 3, 4, 5}, "09:00", "18:00", "Europe/Paris", time.Date(2026, 12, 12, 12, 0, 0, 0, paris)) {
		t.Fatal("expected Saturday to be inactive")
	}
}

func TestWorkloadScheduleDesiredReplicas(t *testing.T) {
	schedule := DefaultWorkloadSchedule()
	schedule.Replicas = 3
	schedule.OperatingDays = []int{1, 2, 3, 4, 5}
	schedule.OperatingStart = "09:00"
	schedule.OperatingEnd = "18:00"
	schedule.OperatingTimezone = "UTC"
	inside := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	outside := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	if got, managed := schedule.DesiredReplicasAt(inside); !managed || got != 3 {
		t.Fatalf("inside desired = %v, managed=%v", got, managed)
	}
	if got, managed := schedule.DesiredReplicasAt(outside); !managed || got != 0 {
		t.Fatalf("outside desired = %v, managed=%v", got, managed)
	}
	schedule.ScaleToZero = false
	if got, managed := schedule.DesiredReplicasAt(outside); !managed || got != 3 {
		t.Fatalf("outside desired = %v, managed=%v", got, managed)
	}
}
