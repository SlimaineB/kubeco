package opencost

import (
	"encoding/json"
	"testing"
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
