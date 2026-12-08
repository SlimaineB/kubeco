package opencost

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDecodeAllocationsArrayOfMaps(t *testing.T) {
	raw := json.RawMessage(`[
		{
			"window": {"start": "2026-01-01T00:00:00Z", "end": "2026-01-01T01:00:00Z"},
			"ns1": {
				"name": "ns1",
				"properties": {"cluster": "prod", "namespace": "ns1", "controller": "api", "controllerKind": "Deployment", "pod": "api-0"},
				"window": {"start": "2026-01-01T00:00:00Z", "end": "2026-01-01T01:00:00Z"},
				"cpuCost": 1.5,
				"ramCost": 0.5,
				"totalCost": 2
			}
		}
	]`)
	allocs, err := decodeAllocations(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(allocs) != 1 {
		t.Fatalf("expected 1 allocation, got %d", len(allocs))
	}
	if allocs[0].Name != "ns1" || allocs[0].Properties.Cluster != "prod" || allocs[0].TotalCost != 2 {
		t.Fatalf("unexpected allocation: %+v", allocs[0])
	}
}

func TestDecodeAllocationsDirectObject(t *testing.T) {
	raw := json.RawMessage(`{
		"name": "pod-a",
		"properties": {"cluster": "c1", "namespace": "ns", "pod": "pod-a"},
		"totalCost": 4.25
	}`)
	allocs, err := decodeAllocations(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(allocs) != 1 || allocs[0].Name != "pod-a" || allocs[0].TotalCost != 4.25 {
		t.Fatalf("unexpected allocations: %+v", allocs)
	}
}

func TestDecodeAllocationsSingleMap(t *testing.T) {
	raw := json.RawMessage(`{
		"window": {"start": "2026-01-01T00:00:00Z", "end": "2026-01-01T01:00:00Z"},
		"ns2": {"name": "ns2", "properties": {"namespace": "ns2"}, "totalCost": 1}
	}`)
	allocs, err := decodeAllocations(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(allocs) != 1 || allocs[0].Name != "ns2" {
		t.Fatalf("unexpected allocations: %+v", allocs)
	}
}

func TestParseTimestamp(t *testing.T) {
	ts, ok := ParseTimestamp("2026-01-01T00:00:00Z")
	if !ok || ts.IsZero() {
		t.Fatalf("expected valid timestamp, got %v %v", ts, ok)
	}
	if _, ok := ParseTimestamp(""); ok {
		t.Fatal("expected empty timestamp to be invalid")
	}
}

func TestAllocationsRangeUsesWindowFirst(t *testing.T) {
	var calls int
	var seenWindow, seenStart, seenEnd, seenAggregate, seenFilter string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		seenWindow = q.Get("window")
		seenStart = q.Get("start")
		seenEnd = q.Get("end")
		seenAggregate = q.Get("aggregate")
		seenFilter = q.Get("filter")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
	}))
	defer srv.Close()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	client := NewClient(srv.URL, "", time.Second)
	if _, err := client.AllocationsRange(context.Background(), start, end, "pod", `namespace:"opencost"`); err != nil {
		t.Fatalf("allocations: %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 request, got %d", calls)
	}
	if want := "2026-01-01T00:00:00Z,2026-01-01T00:05:00Z"; seenWindow != want {
		t.Fatalf("unexpected window %q, want %q", seenWindow, want)
	}
	if seenStart != "" || seenEnd != "" {
		t.Fatalf("expected no start/end params, got start=%q end=%q", seenStart, seenEnd)
	}
	if seenAggregate != "pod" {
		t.Fatalf("unexpected aggregate %q", seenAggregate)
	}
	if seenFilter != `namespace:"opencost"` {
		t.Fatalf("unexpected filter %q", seenFilter)
	}
}

func TestAllocationsRangeFallsBackToStartEnd(t *testing.T) {
	var calls int
	var seenStart, seenEnd string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query()
		if q.Get("window") != "" {
			http.Error(w, `{"code":400,"message":"bad window"}`, http.StatusBadRequest)
			return
		}
		seenStart = q.Get("start")
		seenEnd = q.Get("end")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":200,"data":[]}`))
	}))
	defer srv.Close()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	client := NewClient(srv.URL, "", time.Second)
	if _, err := client.AllocationsRange(context.Background(), start, end, "pod", ""); err != nil {
		t.Fatalf("allocations: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 requests, got %d", calls)
	}
	if seenStart != "2026-01-01T00:00:00Z" || seenEnd != "2026-01-01T00:05:00Z" {
		t.Fatalf("unexpected fallback params start=%q end=%q", seenStart, seenEnd)
	}
}
