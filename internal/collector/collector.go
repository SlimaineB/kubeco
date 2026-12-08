package collector

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/metrics"
	"github.com/slim/kubeco/internal/model"
	"github.com/slim/kubeco/internal/opencost"
	"github.com/slim/kubeco/internal/storage/clickhouse"
)

// Collector scrapes OpenCost allocations for every configured cluster and
// writes both a raw (pod-level) sample stream and pre-aggregated rollups.
type Collector struct {
	cfg    config.CollectorConfig
	store  *clickhouse.Store
	logger *slog.Logger
}

func New(cfg config.CollectorConfig, store *clickhouse.Store, logger *slog.Logger) *Collector {
	return &Collector{cfg: cfg, store: store, logger: logger}
}

type scrapeWindow struct {
	start time.Time
	end   time.Time
}

// Run scrapes each cluster concurrently on the configured interval until the
// context is cancelled.
func (c *Collector) Run(ctx context.Context) error {
	if len(c.cfg.Clusters) == 0 {
		c.logger.Warn("collector: no clusters configured")
		<-ctx.Done()
		return ctx.Err()
	}
	var wg sync.WaitGroup
	for _, cluster := range c.cfg.Clusters {
		wg.Add(1)
		go func(cl config.ClusterConfig) {
			defer wg.Done()
			c.runCluster(ctx, cl)
		}(cluster)
	}
	wg.Wait()
	return nil
}

// RunOnce performs a single scrape cycle for every cluster.
func (c *Collector) RunOnce(ctx context.Context) error {
	var wg sync.WaitGroup
	errs := make(chan error, len(c.cfg.Clusters))
	for _, cluster := range c.cfg.Clusters {
		wg.Add(1)
		go func(cl config.ClusterConfig) {
			defer wg.Done()
			if err := c.scrapeCluster(ctx, cl); err != nil {
				errs <- err
			}
		}(cluster)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func (c *Collector) runCluster(ctx context.Context, cl config.ClusterConfig) {
	log := c.logger.With("cluster", cl.ID())
	if filter := allocationFilter(cl); filter != "" {
		log.Info("using OpenCost allocation filter", "filter", filter)
	}
	client := opencost.NewClient(cl.OpenCostURL, cl.Token, cl.Timeout.Std())
	ticker := time.NewTicker(c.cfg.Interval.Std())
	defer ticker.Stop()

	var lastWindowEnd time.Time
	scrape := func(failureMessage string) {
		now := time.Now()
		latest := c.latestWindowEnd(now)
		if !shouldScrapeWindow(latest, lastWindowEnd) {
			return
		}
		if err := c.scrapeWith(ctx, cl, client, log, now); err != nil {
			log.Error(failureMessage, "err", err)
			return
		}
		lastWindowEnd = latest
	}

	scrape("initial scrape failed")
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			scrape("scrape failed")
		}
	}
}

func (c *Collector) scrapeCluster(ctx context.Context, cl config.ClusterConfig) error {
	client := opencost.NewClient(cl.OpenCostURL, cl.Token, cl.Timeout.Std())
	return c.scrapeWith(ctx, cl, client, c.logger.With("cluster", cl.ID()), time.Now())
}

func (c *Collector) scrapeWith(ctx context.Context, cl config.ClusterConfig, client *opencost.Client, log *slog.Logger, now time.Time) error {
	labelSettings, err := c.store.GetLabelSettings(ctx)
	if err != nil {
		log.Warn("load label settings failed", "err", err)
	}
	savingsSettings, err := c.store.GetSavingsSettings(ctx)
	if err != nil {
		log.Warn("load savings settings failed", "err", err)
	}
	pvMeta := c.pvMetadata(ctx, client, log)
	unmounted, err := client.UnmountedPVCs(ctx)
	if err != nil {
		log.Debug("opencost pv metrics unavailable", "err", err)
	}
	unmounted = filterUnmountedPVCs(unmounted, cl.Namespaces)
	filter := allocationFilter(cl)
	var firstErr error
	for _, w := range c.windows(now) {
		started := time.Now()
		allocs, err := client.AllocationsRange(ctx, w.start, w.end, c.cfg.Aggregate, filter)
		if err != nil {
			metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
			metrics.ScrapeDuration.WithLabelValues(cl.ID()).Observe(time.Since(started).Seconds())
			log.Error("opencost scrape failed", "window_start", w.start, "window_end", w.end, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		samples := normalize(allocs, cl.ID(), c.cfg.Currency, w)
		applyLabelSettings(samples, labelSettings)
		applyCommitments(samples, savingsSettings.Commitments)
		rollups := aggregateRollups(samples)
		nodeAssets := aggregateNodes(samples)
		pvAssets := aggregatePVAssets(allocs, cl.ID(), c.cfg.Currency, w, pvMeta, labelSettings)
		applyPVAssetCommitments(pvAssets, savingsSettings.Commitments)
		pvWaste := aggregatePVWaste(unmounted, cl.ID(), c.cfg.Currency, w)
		labelRollups := c.aggregateLabelRollups(samples)

		if c.cfg.StoreRaw {
			if err := c.store.InsertSamples(ctx, samples); err != nil {
				metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
				log.Error("store raw samples failed", "window_start", w.start, "err", err)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}
		if err := c.store.InsertRollups(ctx, rollups); err != nil {
			metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
			log.Error("store rollups failed", "window_start", w.start, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := c.store.InsertNodeAssets(ctx, nodeAssets); err != nil {
			metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
			log.Error("store node assets failed", "window_start", w.start, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := c.store.InsertPVAssets(ctx, pvAssets); err != nil {
			metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
			log.Error("store pv assets failed", "window_start", w.start, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := c.store.InsertPVWaste(ctx, pvWaste); err != nil {
			metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
			log.Error("store pv waste failed", "window_start", w.start, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if err := c.store.InsertLabelRollups(ctx, labelRollups); err != nil {
			metrics.Scrapes.WithLabelValues(cl.ID(), "error").Inc()
			log.Error("store label rollups failed", "window_start", w.start, "err", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		metrics.Scrapes.WithLabelValues(cl.ID(), "success").Inc()
		metrics.Samples.WithLabelValues(cl.ID()).Add(float64(len(samples)))
		metrics.ScrapeDuration.WithLabelValues(cl.ID()).Observe(time.Since(started).Seconds())
		metrics.LastSuccess.WithLabelValues(cl.ID()).SetToCurrentTime()
		log.Info("ingested window",
			"window_start", w.start,
			"window_end", w.end,
			"samples", len(samples),
			"rollups", len(rollups),
			"pv_assets", len(pvAssets),
			"pv_waste", len(pvWaste),
			"label_rollups", len(labelRollups),
		)
	}
	return firstErr
}

func (c *Collector) latestWindowEnd(now time.Time) time.Time {
	return now.UTC().Truncate(c.cfg.Window.Std())
}

func shouldScrapeWindow(latest, lastWindowEnd time.Time) bool {
	return lastWindowEnd.IsZero() || latest.After(lastWindowEnd)
}

// windows returns the last N completed, interval-aligned windows.
func (c *Collector) windows(now time.Time) []scrapeWindow {
	step := c.cfg.Window.Std()
	end := c.latestWindowEnd(now)
	n := c.cfg.Lookback
	if n < 1 {
		n = 1
	}
	out := make([]scrapeWindow, 0, n)
	for i := n; i >= 1; i-- {
		start := end.Add(-time.Duration(i) * step)
		out = append(out, scrapeWindow{start: start, end: start.Add(step)})
	}
	return out
}

func normalize(allocs []opencost.Allocation, clusterID, currency string, w scrapeWindow) []model.CostSample {
	out := make([]model.CostSample, 0, len(allocs))
	for _, a := range allocs {
		start, ok := opencost.ParseTimestamp(firstNonEmpty(a.Start, a.Window.Start))
		if !ok {
			start = w.start
		}
		end, ok := opencost.ParseTimestamp(firstNonEmpty(a.End, a.Window.End))
		if !ok {
			end = w.end
		}
		if !end.After(start) {
			start, end = w.start, w.end
		}

		cluster := a.Properties.Cluster
		if cluster == "" {
			cluster = clusterID
		}
		namespace, workload, kind, idle, _ := allocationScope(a)

		hours := end.Sub(start).Hours()
		if hours <= 0 {
			hours = w.end.Sub(w.start).Hours()
		}
		cpuRequestHours := a.CPURequestAvg * hours
		cpuUsageHours := a.CPUUsageAvg * hours
		if cpuUsageHours == 0 {
			cpuUsageHours = a.CPUHours
		}
		ramRequestByteHours := a.RAMRequestAvg * hours
		ramUsageByteHours := a.RAMUsageAvg * hours
		if ramUsageByteHours == 0 {
			ramUsageByteHours = a.RAMByteHours
		}
		cpuEff, ramEff, totalEff := model.ComputeEfficiency(cpuUsageHours, cpuRequestHours, ramUsageByteHours, ramRequestByteHours, a.CPUCost, a.RAMCost)
		if cpuRequestHours <= 0 && a.CPUEfficiency > 0 {
			cpuEff = a.CPUEfficiency
		}
		if ramRequestByteHours <= 0 && a.RAMEfficiency > 0 {
			ramEff = a.RAMEfficiency
		}
		if cpuRequestHours <= 0 && ramRequestByteHours <= 0 && a.TotalEfficiency > 0 {
			totalEff = a.TotalEfficiency
		}

		total := a.TotalCost
		if total == 0 {
			total = a.CPUCost + a.RAMCost + a.GPUCost + a.PVCost + a.NetworkCost + a.LoadBalancerCost + a.SharedCost + a.ExternalCost
		}
		labels := a.Properties.Labels
		if labels == nil {
			labels = map[string]string{}
		}
		out = append(out, model.CostSample{
			Cluster:             cluster,
			Namespace:           namespace,
			Workload:            workload,
			WorkloadKind:        kind,
			Pod:                 a.Properties.Pod,
			Container:           a.Properties.Container,
			Node:                a.Properties.Node,
			Labels:              labels,
			WindowStart:         start.UTC(),
			WindowEnd:           end.UTC(),
			Currency:            currency,
			CPUHours:            a.CPUHours,
			RAMByteHours:        a.RAMByteHours,
			GPUHours:            a.GPUHours,
			PVByteHours:         a.PVByteHours,
			CPURequestHours:     cpuRequestHours,
			CPUUsageHours:       cpuUsageHours,
			RAMRequestByteHours: ramRequestByteHours,
			RAMUsageByteHours:   ramUsageByteHours,
			CPUEfficiency:       cpuEff,
			RAMEfficiency:       ramEff,
			TotalEfficiency:     totalEff,
			IsIdle:              idle,
			CPUCost:             a.CPUCost,
			RAMCost:             a.RAMCost,
			GPUCost:             a.GPUCost,
			PVCost:              a.PVCost,
			NetworkCost:         a.NetworkCost,
			LoadBalancerCost:    a.LoadBalancerCost,
			SharedCost:          a.SharedCost,
			ExternalCost:        a.ExternalCost,
			TotalCost:           total,
		})
	}
	return out
}

// allocationScope derives the normalized namespace/workload identity shared by
// cost samples and PV assets.
func allocationScope(a opencost.Allocation) (namespace, workload, kind string, idle, unallocated bool) {
	lowerName := strings.ToLower(a.Name)
	idle = strings.Contains(lowerName, "idle")
	unallocated = strings.Contains(lowerName, "unallocated")
	namespace = a.Properties.Namespace
	workload = a.Properties.Controller
	kind = a.Properties.ControllerKind
	switch {
	case idle:
		namespace = "__idle__"
		workload = "__idle__"
		kind = "idle"
	case unallocated:
		namespace = "__unallocated__"
		workload = "__unallocated__"
		kind = "unallocated"
	case namespace == "":
		namespace = "__unallocated__"
	}
	if !idle && !unallocated {
		if workload == "" {
			workload = a.Properties.Pod
			if workload != "" && kind == "" {
				kind = "pod"
			}
		}
		if workload == "" {
			workload = a.Name
			if kind == "" {
				kind = "unallocated"
			}
		}
	}
	return
}

type rollupKey struct {
	cluster   string
	namespace string
	workload  string
	kind      string
	currency  string
	idle      bool
	start     int64
	end       int64
}

func aggregateRollups(samples []model.CostSample) []model.CostSample {
	index := make(map[rollupKey]int, len(samples)/4+1)
	out := make([]model.CostSample, 0, len(samples)/4+1)
	for _, s := range samples {
		k := rollupKey{
			cluster:   s.Cluster,
			namespace: s.Namespace,
			workload:  s.Workload,
			kind:      s.WorkloadKind,
			currency:  s.Currency,
			idle:      s.IsIdle,
			start:     s.WindowStart.UnixNano(),
			end:       s.WindowEnd.UnixNano(),
		}
		idx, ok := index[k]
		if !ok {
			out = append(out, model.CostSample{
				Cluster:      s.Cluster,
				Namespace:    s.Namespace,
				Workload:     s.Workload,
				WorkloadKind: s.WorkloadKind,
				Currency:     s.Currency,
				IsIdle:       s.IsIdle,
				WindowStart:  s.WindowStart,
				WindowEnd:    s.WindowEnd,
			})
			idx = len(out) - 1
			index[k] = idx
		}
		r := &out[idx]
		r.CPUHours += s.CPUHours
		r.RAMByteHours += s.RAMByteHours
		r.GPUHours += s.GPUHours
		r.PVByteHours += s.PVByteHours
		r.CPURequestHours += s.CPURequestHours
		r.CPUUsageHours += s.CPUUsageHours
		r.RAMRequestByteHours += s.RAMRequestByteHours
		r.RAMUsageByteHours += s.RAMUsageByteHours
		r.CPUCost += s.CPUCost
		r.RAMCost += s.RAMCost
		r.GPUCost += s.GPUCost
		r.PVCost += s.PVCost
		r.NetworkCost += s.NetworkCost
		r.LoadBalancerCost += s.LoadBalancerCost
		r.SharedCost += s.SharedCost
		r.ExternalCost += s.ExternalCost
		r.TotalCost += s.TotalCost
	}
	for i := range out {
		r := &out[i]
		r.CPUEfficiency, r.RAMEfficiency, r.TotalEfficiency = model.ComputeEfficiency(
			r.CPUUsageHours, r.CPURequestHours, r.RAMUsageByteHours, r.RAMRequestByteHours, r.CPUCost, r.RAMCost)
	}
	return out
}

type nodeKey struct {
	cluster  string
	node     string
	currency string
	start    int64
	end      int64
}

func aggregateNodes(samples []model.CostSample) []model.NodeAsset {
	index := make(map[nodeKey]int, len(samples)/8+1)
	pods := make(map[nodeKey]map[string]struct{}, len(samples)/8+1)
	out := make([]model.NodeAsset, 0, len(samples)/8+1)
	for _, s := range samples {
		if s.Node == "" {
			continue
		}
		k := nodeKey{
			cluster:  s.Cluster,
			node:     s.Node,
			currency: s.Currency,
			start:    s.WindowStart.UnixNano(),
			end:      s.WindowEnd.UnixNano(),
		}
		idx, ok := index[k]
		if !ok {
			out = append(out, model.NodeAsset{
				Cluster:     s.Cluster,
				Node:        s.Node,
				Currency:    s.Currency,
				WindowStart: s.WindowStart,
				WindowEnd:   s.WindowEnd,
			})
			idx = len(out) - 1
			index[k] = idx
			pods[k] = make(map[string]struct{})
		}
		if s.Pod != "" {
			pods[k][s.Pod] = struct{}{}
		}
		a := &out[idx]
		a.CPURequestHours += s.CPURequestHours
		a.CPUUsageHours += s.CPUUsageHours
		a.RAMRequestByteHours += s.RAMRequestByteHours
		a.RAMUsageByteHours += s.RAMUsageByteHours
		a.CPUCost += s.CPUCost
		a.RAMCost += s.RAMCost
		a.GPUCost += s.GPUCost
		a.PVCost += s.PVCost
		a.NetworkCost += s.NetworkCost
		a.LoadBalancerCost += s.LoadBalancerCost
		a.SharedCost += s.SharedCost
		a.ExternalCost += s.ExternalCost
		a.TotalCost += s.TotalCost
	}
	for k, idx := range index {
		a := &out[idx]
		a.PodCount = len(pods[k])
		a.CPUEfficiency, a.RAMEfficiency, _ = model.ComputeEfficiency(
			a.CPUUsageHours, a.CPURequestHours, a.RAMUsageByteHours, a.RAMRequestByteHours, a.CPUCost, a.RAMCost)
	}
	return out
}

func allocationFilter(cl config.ClusterConfig) string {
	if filter := strings.TrimSpace(cl.Filter); filter != "" {
		return filter
	}
	parts := make([]string, 0, len(cl.Namespaces))
	seen := make(map[string]struct{}, len(cl.Namespaces))
	for _, namespace := range cl.Namespaces {
		namespace = strings.TrimSpace(namespace)
		if namespace == "" {
			continue
		}
		if _, ok := seen[namespace]; ok {
			continue
		}
		seen[namespace] = struct{}{}
		parts = append(parts, fmt.Sprintf("namespace:%q", namespace))
	}
	return strings.Join(parts, "|")
}

func filterUnmountedPVCs(rows []opencost.UnmountedPVC, namespaces []string) []opencost.UnmountedPVC {
	if len(namespaces) == 0 {
		return rows
	}
	allowed := make(map[string]struct{}, len(namespaces))
	for _, namespace := range namespaces {
		if namespace = strings.TrimSpace(namespace); namespace != "" {
			allowed[namespace] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return rows
	}
	out := make([]opencost.UnmountedPVC, 0, len(rows))
	for _, row := range rows {
		if _, ok := allowed[row.Namespace]; ok {
			out = append(out, row)
		}
	}
	return out
}

type pvMeta struct {
	ClaimName      string
	ClaimNamespace string
	StorageClass   string
	CapacityBytes  float64
}

func (c *Collector) pvMetadata(ctx context.Context, client *opencost.Client, log *slog.Logger) map[string]pvMeta {
	assets, err := client.Assets(ctx, "60m")
	if err != nil {
		log.Debug("opencost assets unavailable", "err", err)
		return nil
	}
	out := make(map[string]pvMeta, len(assets))
	for _, a := range assets {
		if a.Type != "Disk" {
			continue
		}
		meta := pvMeta{
			ClaimName:      a.ClaimName,
			ClaimNamespace: a.ClaimNamespace,
			StorageClass:   a.StorageClass,
			CapacityBytes:  a.Bytes,
		}
		if a.VolumeName != "" {
			out[a.VolumeName] = meta
		}
		if a.Properties.Name != "" {
			out[a.Properties.Name] = meta
		}
	}
	return out
}

func aggregatePVAssets(allocs []opencost.Allocation, clusterID, currency string, w scrapeWindow, meta map[string]pvMeta, labelSettings model.LabelSettings) []model.PVAsset {
	out := make([]model.PVAsset, 0, 16)
	for _, a := range allocs {
		if len(a.PVs) == 0 {
			continue
		}
		start, ok := opencost.ParseTimestamp(firstNonEmpty(a.Start, a.Window.Start))
		if !ok {
			start = w.start
		}
		end, ok := opencost.ParseTimestamp(firstNonEmpty(a.End, a.Window.End))
		if !ok {
			end = w.end
		}
		if !end.After(start) {
			start, end = w.start, w.end
		}
		cluster := a.Properties.Cluster
		if cluster == "" {
			cluster = clusterID
		}
		namespace, workload, kind, _, _ := allocationScope(a)
		for key, pv := range a.PVs {
			name := opencost.PVName(key, pv.ProviderID)
			if name == "" {
				continue
			}
			m := meta[name]
			out = append(out, model.PVAsset{
				Cluster:        cluster,
				PV:             name,
				ClaimName:      m.ClaimName,
				ClaimNamespace: m.ClaimNamespace,
				StorageClass:   m.StorageClass,
				Namespace:      namespace,
				Workload:       workload,
				WorkloadKind:   kind,
				Pod:            a.Properties.Pod,
				Node:           a.Properties.Node,
				Labels:         applyLabelRules(a.Properties.Labels, labelSettings),
				ProviderID:     pv.ProviderID,
				Currency:       currency,
				WindowStart:    start.UTC(),
				WindowEnd:      end.UTC(),
				ByteHours:      pv.ByteHours,
				CapacityBytes:  m.CapacityBytes,
				Cost:           pv.Cost,
			})
		}
	}
	return out
}

type labelRollupKey struct {
	cluster   string
	namespace string
	workload  string
	kind      string
	currency  string
	key       string
	value     string
	start     int64
	end       int64
}

var defaultExcludedLabelKeys = map[string]struct{}{
	"pod-template-hash":                  {},
	"controller-revision-hash":           {},
	"statefulset.kubernetes.io/pod-name": {},
	"apps.kubernetes.io/pod-index":       {},
	"batch.kubernetes.io/job-name":       {},
	"job-name":                           {},
	"pod-name":                           {},
	"pod-uid":                            {},
	"controller-uid":                     {},
	"deployment.kubernetes.io/revision":  {},
	"helm.sh/chart":                      {},
	"app.kubernetes.io/managed-by":       {},
}

func applyCommitments(samples []model.CostSample, commitments []model.Commitment) {
	if len(commitments) == 0 {
		return
	}
	for i := range samples {
		s := &samples[i]
		discount := model.CommitmentDiscount(commitments, s.WindowStart, s.Cluster, s.Namespace, s.Workload, s.Node, s.Labels)
		applyCostDiscount(s, discount)
	}
}

func applyPVAssetCommitments(assets []model.PVAsset, commitments []model.Commitment) {
	if len(commitments) == 0 {
		return
	}
	for i := range assets {
		a := &assets[i]
		discount := model.CommitmentDiscount(commitments, a.WindowStart, a.Cluster, a.Namespace, a.Workload, a.Node, a.Labels)
		if discount > 0 {
			a.Cost *= 1 - discount/100
		}
	}
}

func applyCostDiscount(s *model.CostSample, discount float64) {
	if discount <= 0 {
		return
	}
	factor := 1 - discount/100
	s.CPUCost *= factor
	s.RAMCost *= factor
	s.GPUCost *= factor
	s.PVCost *= factor
	s.NetworkCost *= factor
	s.LoadBalancerCost *= factor
	s.SharedCost *= factor
	s.ExternalCost *= factor
	s.TotalCost *= factor
}

func applyLabelSettings(samples []model.CostSample, settings model.LabelSettings) {
	for i := range samples {
		samples[i].Labels = applyLabelRules(samples[i].Labels, settings)
	}
}

func applyLabelRules(labels map[string]string, settings model.LabelSettings) map[string]string {
	if len(labels) == 0 || (len(settings.Hidden) == 0 && len(settings.Aliases) == 0) {
		return labels
	}
	out := make(map[string]string, len(labels)+len(settings.Aliases))
	for key, value := range labels {
		out[key] = value
	}
	for _, alias := range settings.Aliases {
		value := ""
		for _, source := range alias.Sources {
			if v := out[source]; v != "" {
				value = v
				break
			}
		}
		if value == "" {
			continue
		}
		for _, source := range alias.Sources {
			if source != alias.Canonical {
				delete(out, source)
			}
		}
		out[alias.Canonical] = value
	}
	for _, key := range settings.Hidden {
		delete(out, key)
	}
	return out
}

func aggregatePVWaste(rows []opencost.UnmountedPVC, clusterID, currency string, w scrapeWindow) []model.PVWaste {
	if len(rows) == 0 {
		return nil
	}
	hours := w.end.Sub(w.start).Hours()
	out := make([]model.PVWaste, 0, len(rows))
	for _, row := range rows {
		cost := row.CapacityBytes / (1024 * 1024 * 1024) * row.PricePerGBHour * hours
		out = append(out, model.PVWaste{
			Cluster:        clusterID,
			Namespace:      row.Namespace,
			ClaimName:      row.ClaimName,
			PV:             row.PV,
			StorageClass:   row.StorageClass,
			CapacityBytes:  row.CapacityBytes,
			PricePerGBHour: row.PricePerGBHour,
			Currency:       currency,
			WindowStart:    w.start,
			WindowEnd:      w.end,
			Cost:           cost,
		})
	}
	return out
}

func (c *Collector) aggregateLabelRollups(samples []model.CostSample) []model.LabelRollup {
	allow := make(map[string]struct{}, len(c.cfg.LabelKeys))
	for _, key := range c.cfg.LabelKeys {
		allow[key] = struct{}{}
	}
	exclude := make(map[string]struct{}, len(c.cfg.ExcludeLabelKeys))
	for _, key := range c.cfg.ExcludeLabelKeys {
		exclude[key] = struct{}{}
	}

	index := make(map[labelRollupKey]int, len(samples)/2)
	pods := make(map[labelRollupKey]map[string]struct{}, len(samples)/2)
	out := make([]model.LabelRollup, 0, len(samples)/2)
	for _, s := range samples {
		if s.IsIdle || s.Namespace == "__idle__" || s.Namespace == "__unallocated__" {
			continue
		}
		for key, value := range s.Labels {
			if key == "" || value == "" {
				continue
			}
			if len(allow) > 0 {
				if _, ok := allow[key]; !ok {
					continue
				}
			} else if _, noisy := defaultExcludedLabelKeys[key]; noisy {
				continue
			}
			if _, denied := exclude[key]; denied {
				continue
			}

			k := labelRollupKey{
				cluster:   s.Cluster,
				namespace: s.Namespace,
				workload:  s.Workload,
				kind:      s.WorkloadKind,
				currency:  s.Currency,
				key:       key,
				value:     value,
				start:     s.WindowStart.UnixNano(),
				end:       s.WindowEnd.UnixNano(),
			}
			idx, ok := index[k]
			if !ok {
				out = append(out, model.LabelRollup{
					CostSample: model.CostSample{
						Cluster:      s.Cluster,
						Namespace:    s.Namespace,
						Workload:     s.Workload,
						WorkloadKind: s.WorkloadKind,
						Currency:     s.Currency,
						WindowStart:  s.WindowStart,
						WindowEnd:    s.WindowEnd,
					},
					LabelKey:   key,
					LabelValue: value,
				})
				idx = len(out) - 1
				index[k] = idx
				pods[k] = make(map[string]struct{})
			}
			r := &out[idx].CostSample
			r.CPUHours += s.CPUHours
			r.RAMByteHours += s.RAMByteHours
			r.GPUHours += s.GPUHours
			r.PVByteHours += s.PVByteHours
			r.CPURequestHours += s.CPURequestHours
			r.CPUUsageHours += s.CPUUsageHours
			r.RAMRequestByteHours += s.RAMRequestByteHours
			r.RAMUsageByteHours += s.RAMUsageByteHours
			r.CPUCost += s.CPUCost
			r.RAMCost += s.RAMCost
			r.GPUCost += s.GPUCost
			r.PVCost += s.PVCost
			r.NetworkCost += s.NetworkCost
			r.LoadBalancerCost += s.LoadBalancerCost
			r.SharedCost += s.SharedCost
			r.ExternalCost += s.ExternalCost
			r.TotalCost += s.TotalCost
			if s.Pod != "" {
				pods[k][s.Pod] = struct{}{}
			}
		}
	}
	for k, idx := range index {
		out[idx].PodCount = len(pods[k])
		r := &out[idx].CostSample
		r.CPUEfficiency, r.RAMEfficiency, r.TotalEfficiency = model.ComputeEfficiency(
			r.CPUUsageHours, r.CPURequestHours, r.RAMUsageByteHours, r.RAMRequestByteHours, r.CPUCost, r.RAMCost)
	}
	return out
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
