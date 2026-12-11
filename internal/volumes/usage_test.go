package volumes

import (
	"context"
	"strings"
	"testing"

	"github.com/slim/kubeco/internal/krr"
)

type fakeClient struct {
	t       *testing.T
	queries []string
}

func (f *fakeClient) Query(_ context.Context, query string) ([]krr.Sample, error) {
	f.queries = append(f.queries, query)
	sample := func(namespace, claim string, value float64) krr.Sample {
		return krr.Sample{Metric: map[string]string{"namespace": namespace, "persistentvolumeclaim": claim}, Value: value}
	}
	switch {
	case strings.Contains(query, "kubelet_volume_stats_used_bytes"):
		return []krr.Sample{
			sample("apps", "data", 2<<30),
			sample("apps", "cache", 1<<30),
		}, nil
	case strings.Contains(query, "kubelet_volume_stats_capacity_bytes"):
		return []krr.Sample{
			sample("apps", "data", 10<<30),
			sample("apps", "cache", 2<<30),
		}, nil
	case strings.Contains(query, "kubelet_volume_stats_available_bytes"):
		return []krr.Sample{
			sample("apps", "data", 8<<30),
			sample("apps", "cache", 1<<30),
		}, nil
	default:
		f.t.Fatalf("unexpected query %q", query)
		return nil, nil
	}
}

func TestUsageAggregatesByClaim(t *testing.T) {
	client := &fakeClient{t: t}
	engine := NewEngine(client, "prod", "cluster")
	usage, err := engine.Usage(context.Background())
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if len(usage) != 2 {
		t.Fatalf("got %d usages, want 2", len(usage))
	}
	byClaim := map[string]Usage{}
	for _, item := range usage {
		byClaim[item.Key.Claim] = item
	}
	data := byClaim["data"]
	if data.UsedBytes != 2<<30 || data.CapacityBytes != 10<<30 || data.AvailableBytes != 8<<30 {
		t.Fatalf("unexpected data usage: %+v", data)
	}
	for _, query := range client.queries {
		if !strings.Contains(query, `cluster="prod"`) {
			t.Fatalf("query missing cluster label: %s", query)
		}
	}
}
