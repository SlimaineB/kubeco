package volumes

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/slim/kubeco/internal/krr"
)

type QueryClient interface {
	Query(ctx context.Context, query string) ([]krr.Sample, error)
}

type Key struct {
	Cluster   string
	Namespace string
	Claim     string
}

type Usage struct {
	Key            Key
	UsedBytes      float64
	CapacityBytes  float64
	AvailableBytes float64
}

type Engine struct {
	client       QueryClient
	cluster      string
	clusterLabel string
}

func NewEngine(client QueryClient, cluster, clusterLabel string) *Engine {
	return &Engine{client: client, cluster: cluster, clusterLabel: strings.TrimSpace(clusterLabel)}
}

func (e *Engine) Usage(ctx context.Context) ([]Usage, error) {
	selector := e.selector()
	queries := []string{
		`max by (namespace,persistentvolumeclaim) (kubelet_volume_stats_used_bytes` + selector + `)`,
		`max by (namespace,persistentvolumeclaim) (kubelet_volume_stats_capacity_bytes` + selector + `)`,
		`max by (namespace,persistentvolumeclaim) (kubelet_volume_stats_available_bytes` + selector + `)`,
	}
	results := make([][]krr.Sample, len(queries))
	errs := make([]error, len(queries))
	var wg sync.WaitGroup
	for i := range queries {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = e.client.Query(ctx, queries[i])
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("volume usage query %d: %w", i+1, err)
		}
	}

	used := indexSamples(results[0])
	capacity := indexSamples(results[1])
	available := indexSamples(results[2])
	out := make([]Usage, 0, len(used)+len(capacity))
	seen := make(map[Key]bool, len(used)+len(capacity))
	add := func(key Key, usage Usage) {
		if seen[key] {
			return
		}
		seen[key] = true
		usage.Key = key
		out = append(out, usage)
	}
	for key, value := range used {
		usage := Usage{UsedBytes: value}
		if v, ok := capacity[key]; ok {
			usage.CapacityBytes = v
		}
		if v, ok := available[key]; ok {
			usage.AvailableBytes = v
		}
		add(key, usage)
	}
	for key, value := range capacity {
		usage := Usage{CapacityBytes: value}
		if v, ok := used[key]; ok {
			usage.UsedBytes = v
		}
		if v, ok := available[key]; ok {
			usage.AvailableBytes = v
		}
		add(key, usage)
	}
	return out, nil
}

func (e *Engine) selector() string {
	match := e.clusterMatch()
	if match == "" {
		return `{persistentvolumeclaim!=""}`
	}
	return `{persistentvolumeclaim!="",` + strings.TrimPrefix(match, ",") + `}`
}

func (e *Engine) clusterMatch() string {
	if e.clusterLabel == "" || e.cluster == "" {
		return ""
	}
	return fmt.Sprintf(`,%s="%s"`, e.clusterLabel, promLabelValue(e.cluster))
}

func indexSamples(samples []krr.Sample) map[Key]float64 {
	out := make(map[Key]float64, len(samples))
	for _, sample := range samples {
		namespace := sample.Metric["namespace"]
		claim := sample.Metric["persistentvolumeclaim"]
		if namespace == "" || claim == "" {
			continue
		}
		out[Key{Namespace: namespace, Claim: claim}] = sample.Value
	}
	return out
}

func promLabelValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return value
}
