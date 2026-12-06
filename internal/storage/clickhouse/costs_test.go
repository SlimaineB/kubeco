package clickhouse

import (
	"testing"

	"github.com/slim/kubeco/internal/model"
)

func TestPlanQuery(t *testing.T) {
	tests := []struct {
		name      string
		query     model.CostQuery
		table     string
		labelKey  string
		labelVal  string
		expectErr bool
	}{
		{name: "namespace rollup", query: model.CostQuery{GroupBy: []string{"namespace"}}, table: "cost_rollups"},
		{name: "label group", query: model.CostQuery{GroupBy: []string{"label:team"}}, table: "label_rollups", labelKey: "team"},
		{name: "label filter", query: model.CostQuery{Labels: map[string]string{"team": "platform"}}, table: "label_rollups", labelKey: "team", labelVal: "platform"},
		{name: "label group and filter", query: model.CostQuery{GroupBy: []string{"label:team"}, Labels: map[string]string{"team": "platform"}}, table: "label_rollups", labelKey: "team", labelVal: "platform"},
		{name: "label filter and dimension", query: model.CostQuery{GroupBy: []string{"namespace"}, Labels: map[string]string{"team": "platform"}}, table: "label_rollups", labelKey: "team", labelVal: "platform"},
		{name: "pod requires raw", query: model.CostQuery{GroupBy: []string{"pod"}}, table: "cost_samples"},
		{name: "node requires raw", query: model.CostQuery{GroupBy: []string{"node"}}, table: "cost_samples"},
		{name: "pods filter requires raw", query: model.CostQuery{Pods: []string{"p"}}, table: "cost_samples"},
		{name: "multiple label groups require raw", query: model.CostQuery{GroupBy: []string{"label:team", "label:app"}}, table: "cost_samples"},
		{name: "multiple label filters require raw", query: model.CostQuery{Labels: map[string]string{"team": "platform", "app": "api"}}, table: "cost_samples"},
		{name: "mismatched label group and filter require raw", query: model.CostQuery{GroupBy: []string{"label:app"}, Labels: map[string]string{"team": "platform"}}, table: "cost_samples"},
		{name: "invalid label group", query: model.CostQuery{GroupBy: []string{"label:bad key"}}, expectErr: true},
		{name: "invalid label filter", query: model.CostQuery{Labels: map[string]string{"bad key": "x"}}, expectErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			plan, err := planQuery(tc.query)
			if tc.expectErr {
				if err == nil {
					t.Fatalf("expected error, got plan %+v", plan)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if plan.table != tc.table {
				t.Fatalf("expected table %q, got %q", tc.table, plan.table)
			}
			if plan.labelKey != tc.labelKey || plan.labelValue != tc.labelVal {
				t.Fatalf("unexpected label plan: %+v", plan)
			}
		})
	}
}

func TestGroupExpressionLabelRollup(t *testing.T) {
	expr, err := groupExpression("label:team", queryPlan{table: "label_rollups", labelKey: "team"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if expr != "label_value" {
		t.Fatalf("expected label_value for rollup grouping, got %q", expr)
	}
	expr, err = groupExpression("label:team", queryPlan{table: "cost_samples"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if expr != "labels['team']" {
		t.Fatalf("expected raw label expression, got %q", expr)
	}
}
