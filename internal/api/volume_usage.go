package api

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/krr"
	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/volumes"
)

type volumeUsageRun struct {
	lane config.ClusterConfig
	rows []volumes.Usage
	err  error
}

func (s *Server) volumeUsage(ctx context.Context, clusters []string) (map[volumes.Key]volumes.Usage, []string) {
	lanes := s.krrClusters(clusters)
	if len(lanes) == 0 {
		return nil, nil
	}
	runs := make([]volumeUsageRun, 0, len(lanes))
	seen := make(map[string]bool, len(lanes))
	for _, lane := range lanes {
		if seen[lane.ID()] {
			continue
		}
		seen[lane.ID()] = true
		runs = append(runs, volumeUsageRun{lane: lane})
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i := range runs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			lane := runs[i].lane
			headers := make(map[string]string, len(lane.PrometheusHeaders)+1)
			for key, value := range lane.PrometheusHeaders {
				headers[key] = value
			}
			if lane.PrometheusTenant != "" {
				if _, ok := headers["X-Scope-OrgID"]; !ok {
					headers["X-Scope-OrgID"] = lane.PrometheusTenant
				}
			}
			client, err := krr.NewPrometheusClient(lane.PrometheusURL, lane.PrometheusToken, headers, lane.Timeout.Std())
			if err != nil {
				runs[i].err = err
				return
			}
			engine := volumes.NewEngine(client, lane.ID(), lane.PrometheusClusterLabel)
			runs[i].rows, runs[i].err = engine.Usage(ctx)
		}(i)
	}
	wg.Wait()

	out := make(map[volumes.Key]volumes.Usage)
	warnings := make([]string, 0, len(runs))
	for _, run := range runs {
		if run.err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", run.lane.ID(), run.err))
			continue
		}
		for _, row := range run.rows {
			row.Key.Cluster = run.lane.ID()
			out[row.Key] = row
		}
	}
	if len(out) == 0 && len(warnings) == 0 {
		warnings = append(warnings, "No kubelet_volume_stats_* samples from Prometheus; mounted volume usage is unavailable.")
	}
	return out, warnings
}

func enrichPVUsage(pvs []model.PVAsset, usage map[volumes.Key]volumes.Usage) (matched int, totalUsed, totalCapacity float64) {
	for i := range pvs {
		namespace := strings.TrimSpace(pvs[i].ClaimNamespace)
		if namespace == "" {
			namespace = strings.TrimSpace(pvs[i].Namespace)
		}
		item, ok := usage[volumes.Key{Cluster: pvs[i].Cluster, Namespace: namespace, Claim: pvs[i].ClaimName}]
		if !ok {
			continue
		}
		capacity := item.CapacityBytes
		if capacity <= 0 {
			capacity = pvs[i].CapacityBytes
		}
		pvs[i].UsageAvailable = true
		pvs[i].UsedBytes = item.UsedBytes
		pvs[i].AvailableBytes = item.AvailableBytes
		if pvs[i].CapacityBytes <= 0 && capacity > 0 {
			pvs[i].CapacityBytes = capacity
		}
		if capacity > 0 {
			pvs[i].UsageRatio = item.UsedBytes / capacity
		}
		matched++
		totalUsed += item.UsedBytes
		totalCapacity += capacity
	}
	return matched, totalUsed, totalCapacity
}
