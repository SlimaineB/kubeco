package krr

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClient func(string) ([]Sample, error)

func (f fakeClient) Query(_ context.Context, query string) ([]Sample, error) {
	return f(query)
}

func sample(labels map[string]string, value float64) Sample {
	return Sample{Metric: labels, Value: value}
}

type fakeRangeClient struct {
	fakeClient
}

func (f fakeRangeClient) QueryRange(_ context.Context, query string, from, _ time.Time, _ time.Duration) ([]RangeSeries, error) {
	value := 0.5
	if strings.Contains(query, "container_memory_working_set_bytes") {
		value = 128 * 1024 * 1024
	}
	return []RangeSeries{{
		Metric: map[string]string{"namespace": "default"},
		Points: []RangePoint{
			{Timestamp: from, Value: value},
			{Timestamp: from.Add(time.Minute), Value: value * 2},
		},
	}}, nil
}

func usageClient(cpuPoints, ramPoints float64) fakeClient {
	return func(query string) ([]Sample, error) {
		switch {
		case strings.Contains(query, "kube_pod_owner"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "owner_kind": "ReplicaSet", "owner_name": "web-rs"}, 1),
				sample(map[string]string{"namespace": "default", "pod": "db-0", "owner_kind": "StatefulSet", "owner_name": "db"}, 1),
			}, nil
		case strings.Contains(query, "kube_replicaset_owner"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "replicaset": "web-rs", "owner_kind": "Deployment", "owner_name": "web"}, 1),
			}, nil
		case strings.Contains(query, "last_terminated_reason"):
			return nil, nil
		case strings.Contains(query, "kube_pod_container_resource_requests"):
			return nil, nil
		case strings.Contains(query, "quantile_over_time"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, 0.5),
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "sidecar"}, 0.1),
				sample(map[string]string{"namespace": "default", "pod": "db-0", "container": "db"}, 0.2),
			}, nil
		case strings.Contains(query, "count_over_time") && strings.Contains(query, "container_cpu_usage_seconds_total"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, cpuPoints),
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "sidecar"}, cpuPoints),
				sample(map[string]string{"namespace": "default", "pod": "db-0", "container": "db"}, cpuPoints),
			}, nil
		case strings.Contains(query, "max_over_time"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, 100*1024*1024),
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "sidecar"}, 20*1024*1024),
				sample(map[string]string{"namespace": "default", "pod": "db-0", "container": "db"}, 200*1024*1024),
			}, nil
		case strings.Contains(query, "count_over_time"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, ramPoints),
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "sidecar"}, ramPoints),
				sample(map[string]string{"namespace": "default", "pod": "db-0", "container": "db"}, ramPoints),
			}, nil
		}
		return nil, nil
	}
}

func TestEngineCombinesContainersIntoWorkload(t *testing.T) {
	engine := NewEngine(usageClient(200, 200), "k3s", "")
	check, err := engine.Run(context.Background(), Options{
		From:                time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:                  time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		CPUPercentile:       95,
		MemoryBufferPercent: 15,
		PointsRequired:      100,
		Step:                time.Minute,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(check.Recommendations) != 2 {
		t.Fatalf("want 2 recommendations, got %d: %+v", len(check.Recommendations), check.Recommendations)
	}
	web := check.Recommendations[1]
	if web.Workload != "web" || web.WorkloadKind != "deployment" {
		t.Fatalf("unexpected web workload: %+v", web)
	}
	if web.CPUCores != 0.6 {
		t.Errorf("web CPU = %v, want 0.6", web.CPUCores)
	}
	wantRAM := 120 * 1024 * 1024 * 1.15
	if web.RAMBytes != wantRAM {
		t.Errorf("web RAM = %v, want %v", web.RAMBytes, wantRAM)
	}
	if web.Pods != 1 || web.Containers != 2 {
		t.Errorf("web pods/containers = %d/%d, want 1/2", web.Pods, web.Containers)
	}
	db := check.Recommendations[0]
	if db.Workload != "db" || db.WorkloadKind != "statefulset" {
		t.Fatalf("unexpected db workload: %+v", db)
	}
	if db.CPUCores != 0.2 {
		t.Errorf("db CPU = %v, want 0.2", db.CPUCores)
	}
}

func TestEngineAppliesOOMBump(t *testing.T) {
	base := usageClient(200, 200)
	client := fakeClient(func(query string) ([]Sample, error) {
		switch {
		case strings.Contains(query, "last_terminated_reason"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, 1),
			}, nil
		case strings.Contains(query, "kube_pod_container_resource_requests"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, 200*1024*1024),
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "sidecar"}, 20*1024*1024),
				sample(map[string]string{"namespace": "default", "pod": "db-0", "container": "db"}, 200*1024*1024),
			}, nil
		}
		return base(query)
	})
	engine := NewEngine(client, "k3s", "")
	check, err := engine.Run(context.Background(), Options{
		From:                time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:                  time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		CPUPercentile:       95,
		MemoryBufferPercent: 15,
		PointsRequired:      100,
		Step:                time.Minute,
		OOMBumpUpRatio:      DefaultOOMBumpUpRatio,
		OOMMinBumpUpBytes:   DefaultOOMMinBumpUpBytes,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	web := check.Recommendations[1]
	if !web.OOMKilled || web.OOMContainers != 1 {
		t.Fatalf("web OOM = %v/%d, want true/1", web.OOMKilled, web.OOMContainers)
	}
	wantRAM := float64(323 * 1024 * 1024)
	if web.RAMBytes != wantRAM {
		t.Errorf("web RAM = %v, want %v", web.RAMBytes, wantRAM)
	}
	db := check.Recommendations[0]
	if db.OOMKilled || db.OOMContainers != 0 {
		t.Errorf("db OOM = %v/%d, want false/0", db.OOMKilled, db.OOMContainers)
	}
	if check.OOMBumpUpRatio != DefaultOOMBumpUpRatio || check.OOMMinBumpUpBytes != DefaultOOMMinBumpUpBytes {
		t.Errorf("OOM defaults = %v/%v", check.OOMBumpUpRatio, check.OOMMinBumpUpBytes)
	}
}

func TestEngineOOMBumpsWithoutUsagePoints(t *testing.T) {
	client := fakeClient(func(query string) ([]Sample, error) {
		switch {
		case strings.Contains(query, "kube_pod_owner"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "owner_kind": "ReplicaSet", "owner_name": "web-rs"}, 1),
			}, nil
		case strings.Contains(query, "kube_replicaset_owner"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "replicaset": "web-rs", "owner_kind": "Deployment", "owner_name": "web"}, 1),
			}, nil
		case strings.Contains(query, "last_terminated_reason"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, 1),
			}, nil
		case strings.Contains(query, "kube_pod_container_resource_requests"):
			return []Sample{
				sample(map[string]string{"namespace": "default", "pod": "web-abc", "container": "app"}, 32*1024*1024),
			}, nil
		}
		return nil, nil
	})
	engine := NewEngine(client, "k3s", "")
	check, err := engine.Run(context.Background(), Options{
		From:                time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:                  time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		MemoryBufferPercent: 15,
		PointsRequired:      100,
		Step:                time.Minute,
		OOMBumpUpRatio:      DefaultOOMBumpUpRatio,
		OOMMinBumpUpBytes:   DefaultOOMMinBumpUpBytes,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(check.Recommendations) != 1 {
		t.Fatalf("want 1 recommendation, got %+v", check.Recommendations)
	}
	web := check.Recommendations[0]
	if !web.RAMValid || !web.OOMKilled || web.OOMContainers != 1 {
		t.Fatalf("web = %+v", web)
	}
	if want := float64(132 * 1024 * 1024); web.RAMBytes != want {
		t.Errorf("web RAM = %v, want %v", web.RAMBytes, want)
	}
}

func TestEngineRequiresPoints(t *testing.T) {
	engine := NewEngine(usageClient(50, 50), "k3s", "")
	check, err := engine.Run(context.Background(), Options{
		From:                time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:                  time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		CPUPercentile:       95,
		MemoryBufferPercent: 15,
		PointsRequired:      100,
		Step:                time.Minute,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(check.Recommendations) != 0 {
		t.Fatalf("want no recommendations, got %+v", check.Recommendations)
	}
	if len(check.Warnings) == 0 {
		t.Fatal("want warning about insufficient data")
	}
}

func TestEngineOwnerError(t *testing.T) {
	client := fakeClient(func(query string) ([]Sample, error) {
		if strings.Contains(query, "kube_pod_owner") {
			return nil, nil
		}
		return nil, nil
	})
	engine := NewEngine(client, "k3s", "")
	if _, err := engine.Run(context.Background(), Options{PointsRequired: 1, Step: time.Minute}); err == nil {
		t.Fatal("want error when kube_pod_owner is empty")
	}
}

func TestDefaultStep(t *testing.T) {
	cases := []struct {
		span time.Duration
		want time.Duration
	}{
		{time.Hour, 75 * time.Second},
		{24 * time.Hour, 75 * time.Second},
		{7 * 24 * time.Hour, 5 * time.Minute},
		{10 * 24 * time.Hour, 10 * time.Minute},
		{20 * 24 * time.Hour, 15 * time.Minute},
	}
	for _, tc := range cases {
		if got := DefaultStep(tc.span); got != tc.want {
			t.Errorf("DefaultStep(%v) = %v, want %v", tc.span, got, tc.want)
		}
	}
}

func TestPromDuration(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want string
	}{
		{75 * time.Second, "75s"},
		{5 * time.Minute, "5m"},
		{2 * time.Hour, "2h"},
		{24 * time.Hour, "1d"},
		{14 * 24 * time.Hour, "14d"},
	}
	for _, tc := range cases {
		if got := promDuration(tc.in); got != tc.want {
			t.Errorf("promDuration(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestEngineAppliesClusterLabel(t *testing.T) {
	base := usageClient(200, 200)
	var mu sync.Mutex
	var queries []string
	client := fakeClient(func(query string) ([]Sample, error) {
		mu.Lock()
		queries = append(queries, query)
		mu.Unlock()
		return base(query)
	})
	engine := NewEngine(client, "prod-eu", "cluster")
	_, err := engine.Run(context.Background(), Options{
		From:           time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:             time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC),
		PointsRequired: 100,
		Step:           time.Minute,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, query := range queries {
		if (strings.Contains(query, "container_") || strings.Contains(query, "kube_pod_owner") ||
			strings.Contains(query, "kube_replicaset_owner") || strings.Contains(query, "kube_pod_container_resource_requests") ||
			strings.Contains(query, "kube_pod_container_status_last_terminated_reason")) &&
			!strings.Contains(query, `cluster="prod-eu"`) {
			t.Errorf("query missing cluster selector: %s", query)
		}
	}
}

func TestEngineSeriesInfersNamespaceAndAggregatesWorkload(t *testing.T) {
	engine := NewEngine(fakeRangeClient{fakeClient: usageClient(200, 200)}, "k3s", "")
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	series, err := engine.Series(context.Background(), Options{
		From: from,
		To:   from.Add(time.Hour),
		Step: time.Minute,
	}, "", "web", "")
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	if series.Namespace != "default" {
		t.Fatalf("namespace = %q, want default", series.Namespace)
	}
	if series.Workload != "web" || series.Pods != 1 {
		t.Fatalf("unexpected series metadata: %+v", series)
	}
	if len(series.CPU) != 2 || len(series.RAM) != 2 {
		t.Fatalf("points = cpu %d ram %d, want 2 each", len(series.CPU), len(series.RAM))
	}
	if series.CPU[1].Value != 1 || series.RAM[0].Value != 128*1024*1024 {
		t.Fatalf("unexpected point values: cpu=%+v ram=%+v", series.CPU, series.RAM)
	}
	if series.Step != "1m" {
		t.Fatalf("step = %q", series.Step)
	}
}
