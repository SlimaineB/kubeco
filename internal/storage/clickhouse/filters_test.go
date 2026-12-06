package clickhouse

import "testing"

func TestFilterField(t *testing.T) {
	cases := map[string]struct {
		table  string
		column string
		ok     bool
	}{
		"namespace": {"cost_rollups", "namespace", true},
		"workload":  {"cost_rollups", "workload", true},
		"pod":       {"cost_samples", "pod", true},
		"node":      {"node_assets", "node", true},
		"cluster":   {"cost_rollups", "cluster", true},
		"bogus":     {"", "", false},
	}
	for field, want := range cases {
		table, column, ok := filterField(field)
		if table != want.table || column != want.column || ok != want.ok {
			t.Fatalf("filterField(%q) = %q %q %v, want %q %q %v", field, table, column, ok, want.table, want.column, want.ok)
		}
	}
}

func TestListOrder(t *testing.T) {
	if got := listOrder("name", "asc", "value"); got != " ORDER BY value ASC, value ASC" {
		t.Fatalf("unexpected name order: %q", got)
	}
	if got := listOrder("pods", "desc", "value"); got != " ORDER BY pods DESC, value ASC" {
		t.Fatalf("unexpected pods order: %q", got)
	}
	if got := listOrder("cost", "asc", "value"); got != " ORDER BY cost ASC, value ASC" {
		t.Fatalf("unexpected cost order: %q", got)
	}
}
