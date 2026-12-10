package krr

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultCPUPercentile       = 95
	DefaultMemoryBufferPercent = 15
	DefaultPointsRequired      = 100
	DefaultOOMBumpUpRatio      = 1.2
	DefaultOOMMinBumpUpBytes   = 100 * 1024 * 1024
)

type Options struct {
	From                time.Time
	To                  time.Time
	CPUPercentile       float64
	MemoryBufferPercent float64
	PointsRequired      int
	Step                time.Duration
	OOMBumpUpRatio      float64
	OOMMinBumpUpBytes   float64
}

type Recommendation struct {
	Cluster       string  `json:"cluster"`
	Namespace     string  `json:"namespace"`
	Workload      string  `json:"workload"`
	WorkloadKind  string  `json:"workloadKind"`
	CPUCores      float64 `json:"cpuCores"`
	RAMBytes      float64 `json:"ramBytes"`
	CPUValid      bool    `json:"cpuValid"`
	RAMValid      bool    `json:"ramValid"`
	Pods          int     `json:"pods"`
	Containers    int     `json:"containers"`
	CPUPoints     float64 `json:"cpuPoints"`
	RAMPoints     float64 `json:"ramPoints"`
	OOMKilled     bool    `json:"oomKilled"`
	OOMContainers int     `json:"oomContainers"`
}

type Check struct {
	Cluster             string           `json:"cluster"`
	From                time.Time        `json:"from"`
	To                  time.Time        `json:"to"`
	Step                string           `json:"step"`
	CPUPercentile       float64          `json:"cpuPercentile"`
	MemoryBufferPercent float64          `json:"memoryBufferPercent"`
	PointsRequired      int              `json:"pointsRequired"`
	OOMBumpUpRatio      float64          `json:"oomBumpUpRatio"`
	OOMMinBumpUpBytes   float64          `json:"oomMinBumpUpBytes"`
	Recommendations     []Recommendation `json:"recommendations"`
	Warnings            []string         `json:"warnings,omitempty"`
}

type SeriesPoint struct {
	Timestamp int64   `json:"t"`
	Value     float64 `json:"v"`
}

type WorkloadSeries struct {
	Cluster   string        `json:"cluster"`
	Namespace string        `json:"namespace"`
	Workload  string        `json:"workload"`
	Kind      string        `json:"kind"`
	From      time.Time     `json:"from"`
	To        time.Time     `json:"to"`
	Step      string        `json:"step"`
	Pods      int           `json:"pods"`
	Points    int           `json:"points"`
	CPU       []SeriesPoint `json:"cpu"`
	RAM       []SeriesPoint `json:"ram"`
}

type Engine struct {
	client       QueryClient
	cluster      string
	clusterLabel string
}

func NewEngine(client QueryClient, cluster, clusterLabel string) *Engine {
	return &Engine{client: client, cluster: cluster, clusterLabel: strings.TrimSpace(clusterLabel)}
}

func (e *Engine) Run(ctx context.Context, opts Options) (Check, error) {
	opts = normalizeOptions(opts)
	check := Check{
		Cluster:             e.cluster,
		From:                opts.From,
		To:                  opts.To,
		Step:                promDuration(opts.Step),
		CPUPercentile:       opts.CPUPercentile,
		MemoryBufferPercent: opts.MemoryBufferPercent,
		PointsRequired:      opts.PointsRequired,
		OOMBumpUpRatio:      opts.OOMBumpUpRatio,
		OOMMinBumpUpBytes:   opts.OOMMinBumpUpBytes,
	}

	owners, rsOwners, err := e.podOwners(ctx)
	if err != nil {
		return check, err
	}
	if len(owners) == 0 {
		return check, fmt.Errorf("kube_pod_owner returned no pods; ensure kube-state-metrics is scraped by Prometheus")
	}
	if len(rsOwners) == 0 {
		check.Warnings = append(check.Warnings, "kube_replicaset_owner returned no data; ReplicaSet pods may not map to Deployment names")
	}

	selector := e.selector()
	clusterMatch := e.clusterMatch()
	step := promDuration(opts.Step)
	duration := promDuration(opts.To.Sub(opts.From))
	percentile := strconv.FormatFloat(opts.CPUPercentile/100, 'f', -1, 64)

	cpuQuery := fmt.Sprintf(`quantile_over_time(%s,
  max by (namespace,pod,container) (
    rate(container_cpu_usage_seconds_total%s[%s])
  )
  [%s:%s]
)`, percentile, selector, step, duration, step)
	cpuCountQuery := fmt.Sprintf(`count_over_time(
  max by (namespace,pod,container) (container_cpu_usage_seconds_total%s)
  [%s:%s]
)`, selector, duration, step)
	ramQuery := fmt.Sprintf(`max_over_time(
  max by (namespace,pod,container) (container_memory_working_set_bytes%s)
  [%s:%s]
)`, selector, duration, step)
	ramCountQuery := fmt.Sprintf(`count_over_time(
  max by (namespace,pod,container) (container_memory_working_set_bytes%s)
  [%s:%s]
)`, selector, duration, step)
	requestQuery := fmt.Sprintf(`max by (namespace,pod,container) (
  kube_pod_container_resource_requests{resource="memory",container!=""%s}
)`, clusterMatch)
	oomQuery := fmt.Sprintf(`max_over_time(
  max by (namespace,pod,container) (
    kube_pod_container_status_last_terminated_reason{reason="OOMKilled",container!=""%s}
  )
  [%s:%s]
)`, clusterMatch, duration, step)

	queries := []struct {
		name  string
		query string
	}{
		{"cpu", cpuQuery},
		{"cpuPoints", cpuCountQuery},
		{"ram", ramQuery},
		{"ramPoints", ramCountQuery},
		{"requests", requestQuery},
		{"oom", oomQuery},
	}
	results := make([][]Sample, len(queries))
	errs := make([]error, len(queries))
	var wg sync.WaitGroup
	for i := range queries {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = e.client.Query(ctx, queries[i].query)
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			return check, fmt.Errorf("%s query: %w", queries[i].name, err)
		}
	}

	cpu := indexSamples(results[0])
	cpuPoints := indexSamples(results[1])
	ram := indexSamples(results[2])
	ramPoints := indexSamples(results[3])
	requests := indexSamples(results[4])
	oom := indexSamples(results[5])

	type containerKey struct {
		namespace string
		workload  string
		kind      string
		container string
	}
	type containerUsage struct {
		cpuMax     float64
		ramMax     float64
		ramRequest float64
		cpuPoints  float64
		ramPoints  float64
		oom        bool
		pods       map[string]struct{}
	}
	byContainer := make(map[containerKey]*containerUsage)
	for key, value := range requests {
		owner, ok := owners[podKey(key.namespace, key.pod)]
		if !ok || key.container == "" {
			continue
		}
		ck := containerKey{namespace: key.namespace, workload: owner.workload, kind: owner.kind, container: key.container}
		usage := byContainer[ck]
		if usage == nil {
			usage = &containerUsage{pods: map[string]struct{}{}}
			byContainer[ck] = usage
		}
		usage.ramRequest = value.value
	}
	for key, value := range oom {
		owner, ok := owners[podKey(key.namespace, key.pod)]
		if !ok || key.container == "" || value.value <= 0 {
			continue
		}
		ck := containerKey{namespace: key.namespace, workload: owner.workload, kind: owner.kind, container: key.container}
		usage := byContainer[ck]
		if usage == nil {
			usage = &containerUsage{pods: map[string]struct{}{}}
			byContainer[ck] = usage
		}
		usage.oom = true
	}
	for key, value := range cpu {
		owner, ok := owners[podKey(key.namespace, key.pod)]
		if !ok || key.container == "" {
			continue
		}
		ck := containerKey{namespace: key.namespace, workload: owner.workload, kind: owner.kind, container: key.container}
		usage := byContainer[ck]
		if usage == nil {
			usage = &containerUsage{pods: map[string]struct{}{}}
			byContainer[ck] = usage
		}
		if value.value > usage.cpuMax {
			usage.cpuMax = value.value
		}
		usage.cpuPoints += cpuPoints[key].value
		if _, ok := usage.pods[key.pod]; !ok {
			usage.pods[key.pod] = struct{}{}
		}
	}
	for key, value := range ram {
		owner, ok := owners[podKey(key.namespace, key.pod)]
		if !ok || key.container == "" {
			continue
		}
		ck := containerKey{namespace: key.namespace, workload: owner.workload, kind: owner.kind, container: key.container}
		usage := byContainer[ck]
		if usage == nil {
			usage = &containerUsage{pods: map[string]struct{}{}}
			byContainer[ck] = usage
		}
		if value.value > usage.ramMax {
			usage.ramMax = value.value
		}
		usage.ramPoints += ramPoints[key].value
		if _, ok := usage.pods[key.pod]; !ok {
			usage.pods[key.pod] = struct{}{}
		}
	}

	recs := make(map[string]*Recommendation)
	podsByWorkload := make(map[string]map[string]struct{})
	containersByWorkload := make(map[string]int)
	cpuValid := make(map[string]bool)
	ramValid := make(map[string]bool)
	keysByWorkload := make(map[string][]containerKey)
	for ck := range byContainer {
		wk := workloadKey(ck.namespace, ck.workload)
		keysByWorkload[wk] = append(keysByWorkload[wk], ck)
	}
	buffer := 1 + opts.MemoryBufferPercent/100
	for wk, keys := range keysByWorkload {
		rec := &Recommendation{
			Cluster:      e.cluster,
			WorkloadKind: keys[0].kind,
			Pods:         0,
			Containers:   len(keys),
		}
		rec.Namespace = keys[0].namespace
		rec.Workload = keys[0].workload
		cpuValid[wk] = true
		ramValid[wk] = true
		pods := map[string]struct{}{}
		for _, ck := range keys {
			usage := byContainer[ck]
			if usage == nil {
				continue
			}
			if usage.cpuPoints < float64(opts.PointsRequired) {
				cpuValid[wk] = false
			} else {
				rec.CPUCores += usage.cpuMax
			}
			ramTarget := usage.ramMax * buffer
			basis := math.Max(usage.ramMax, usage.ramRequest)
			if usage.oom {
				rec.OOMKilled = true
				rec.OOMContainers++
				if basis > 0 {
					bump := math.Max(basis+opts.OOMMinBumpUpBytes, basis*opts.OOMBumpUpRatio)
					if bump > ramTarget {
						ramTarget = bump
					}
				}
			}
			if usage.ramPoints < float64(opts.PointsRequired) && !(usage.oom && basis > 0) {
				ramValid[wk] = false
			} else {
				rec.RAMBytes += ramTarget
			}
			if usage.cpuPoints < rec.CPUPoints || rec.CPUPoints == 0 {
				rec.CPUPoints = usage.cpuPoints
			}
			if usage.ramPoints < rec.RAMPoints || rec.RAMPoints == 0 {
				rec.RAMPoints = usage.ramPoints
			}
			for pod := range usage.pods {
				pods[pod] = struct{}{}
			}
		}
		rec.Pods = len(pods)
		rec.CPUValid = cpuValid[wk]
		rec.RAMValid = ramValid[wk]
		if !rec.CPUValid && !rec.RAMValid {
			continue
		}
		recs[wk] = rec
	}
	for ck, usage := range byContainer {
		wk := workloadKey(ck.namespace, ck.workload)
		if podsByWorkload[wk] == nil {
			podsByWorkload[wk] = map[string]struct{}{}
		}
		for pod := range usage.pods {
			podsByWorkload[wk][pod] = struct{}{}
		}
		containersByWorkload[wk]++
	}
	for wk, rec := range recs {
		rec.Pods = len(podsByWorkload[wk])
		rec.Containers = containersByWorkload[wk]
	}

	check.Recommendations = make([]Recommendation, 0, len(recs))
	for _, rec := range recs {
		rec.CPUCores = round(rec.CPUCores, 4)
		rec.RAMBytes = round(rec.RAMBytes, 0)
		rec.CPUPoints = round(rec.CPUPoints, 0)
		rec.RAMPoints = round(rec.RAMPoints, 0)
		check.Recommendations = append(check.Recommendations, *rec)
	}
	sort.Slice(check.Recommendations, func(i, j int) bool {
		a, b := check.Recommendations[i], check.Recommendations[j]
		if a.Namespace != b.Namespace {
			return a.Namespace < b.Namespace
		}
		return a.Workload < b.Workload
	})
	if len(check.Recommendations) == 0 && len(check.Warnings) == 0 {
		check.Warnings = append(check.Warnings, "no workloads had enough Prometheus data for the selected history")
	}
	return check, nil
}

func (e *Engine) Series(ctx context.Context, opts Options, namespace, workload, kind string) (WorkloadSeries, error) {
	opts = normalizeOptions(opts)
	result := WorkloadSeries{
		Cluster:   e.cluster,
		Namespace: namespace,
		Workload:  workload,
		Kind:      kind,
		From:      opts.From,
		To:        opts.To,
		Step:      promDuration(opts.Step),
		CPU:       []SeriesPoint{},
		RAM:       []SeriesPoint{},
	}
	namespace = strings.TrimSpace(namespace)
	workload = strings.TrimSpace(workload)
	if workload == "" {
		return result, fmt.Errorf("workload is required to load a series")
	}
	rangeClient, ok := e.client.(interface {
		QueryRange(ctx context.Context, query string, from, to time.Time, step time.Duration) ([]RangeSeries, error)
	})
	if !ok {
		return result, fmt.Errorf("prometheus client does not support range queries")
	}
	owners, _, err := e.podOwners(ctx)
	if err != nil {
		return result, err
	}
	namespaces := map[string]struct{}{}
	matchKind := strings.ToLower(strings.TrimSpace(kind))
	pods := make([]string, 0, 8)
	for pod, owner := range owners {
		if owner.workload != workload {
			continue
		}
		if namespace != "" && pod.namespace != namespace {
			continue
		}
		if matchKind != "" && strings.ToLower(owner.kind) != matchKind {
			continue
		}
		namespaces[pod.namespace] = struct{}{}
		pods = append(pods, pod.pod)
	}
	if len(pods) == 0 {
		return result, fmt.Errorf("no running pods found for %s", workload)
	}
	if len(namespaces) > 1 && namespace == "" {
		names := make([]string, 0, len(namespaces))
		for name := range namespaces {
			names = append(names, name)
		}
		sort.Strings(names)
		return result, fmt.Errorf("workload %s exists in several namespaces (%s); specify namespace", workload, strings.Join(names, ", "))
	}
	for name := range namespaces {
		result.Namespace = name
	}
	result.Pods = len(pods)
	sort.Strings(pods)
	quoted := make([]string, 0, len(pods))
	for _, pod := range pods {
		quoted = append(quoted, regexp.QuoteMeta(pod))
	}
	podMatch := "^(?:" + strings.Join(quoted, "|") + ")$"
	parts := []string{
		`image!=""`,
		`container!=""`,
		fmt.Sprintf(`namespace=%q`, result.Namespace),
		fmt.Sprintf(`pod=~%q`, podMatch),
	}
	if match := e.clusterMatch(); match != "" {
		parts = append(parts, strings.TrimPrefix(match, ","))
	}
	selector := "{" + strings.Join(parts, ",") + "}"
	step := promDuration(opts.Step)
	cpuQuery := fmt.Sprintf(`sum(rate(container_cpu_usage_seconds_total%s[%s]))`, selector, step)
	ramQuery := fmt.Sprintf(`sum(container_memory_working_set_bytes%s)`, selector)
	var cpuSeries, ramSeries []RangeSeries
	var cpuErr, ramErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		cpuSeries, cpuErr = rangeClient.QueryRange(ctx, cpuQuery, opts.From, opts.To, opts.Step)
	}()
	go func() {
		defer wg.Done()
		ramSeries, ramErr = rangeClient.QueryRange(ctx, ramQuery, opts.From, opts.To, opts.Step)
	}()
	wg.Wait()
	if cpuErr != nil {
		return result, fmt.Errorf("cpu series: %w", cpuErr)
	}
	if ramErr != nil {
		return result, fmt.Errorf("ram series: %w", ramErr)
	}
	if len(cpuSeries) > 0 {
		result.CPU = toSeriesPoints(cpuSeries[0].Points)
	}
	if len(ramSeries) > 0 {
		result.RAM = toSeriesPoints(ramSeries[0].Points)
	}
	result.Points = len(result.CPU)
	if len(result.RAM) > result.Points {
		result.Points = len(result.RAM)
	}
	if result.Points == 0 {
		return result, fmt.Errorf("prometheus returned no samples for %s in the selected history", workload)
	}
	return result, nil
}

func toSeriesPoints(points []RangePoint) []SeriesPoint {
	out := make([]SeriesPoint, 0, len(points))
	for _, point := range points {
		if math.IsNaN(point.Value) || math.IsInf(point.Value, 0) {
			continue
		}
		out = append(out, SeriesPoint{Timestamp: point.Timestamp.Unix(), Value: point.Value})
	}
	return out
}

type podOwner struct {
	workload string
	kind     string
}

type podID struct {
	namespace string
	pod       string
}

type sampleID struct {
	namespace string
	pod       string
	container string
}

type sampleValue struct {
	value float64
}

func (e *Engine) podOwners(ctx context.Context) (map[podID]podOwner, map[string]string, error) {
	cluster := ""
	if e.clusterLabel != "" && e.cluster != "" {
		cluster = fmt.Sprintf(`,%s="%s"`, e.clusterLabel, promLabelValue(e.cluster))
	}
	ownersQuery := fmt.Sprintf(`max by (namespace,pod,owner_kind,owner_name) (kube_pod_owner{owner_kind!="",owner_name!=""%s})`, cluster)
	rsQuery := fmt.Sprintf(`max by (namespace,replicaset,owner_kind,owner_name) (kube_replicaset_owner{owner_kind="Deployment"%s})`, cluster)
	var owners []Sample
	var rs []Sample
	var ownersErr, rsErr error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		owners, ownersErr = e.client.Query(ctx, ownersQuery)
	}()
	go func() {
		defer wg.Done()
		rs, rsErr = e.client.Query(ctx, rsQuery)
	}()
	wg.Wait()
	if ownersErr != nil {
		return nil, nil, fmt.Errorf("pod owner query: %w", ownersErr)
	}
	if rsErr != nil {
		return nil, nil, fmt.Errorf("replicaset owner query: %w", rsErr)
	}
	rsMap := make(map[string]string, len(rs))
	for _, sample := range rs {
		namespace := sample.Metric["namespace"]
		replicaset := sample.Metric["replicaset"]
		owner := sample.Metric["owner_name"]
		if namespace != "" && replicaset != "" && owner != "" {
			rsMap[namespace+"/"+replicaset] = owner
		}
	}
	out := make(map[podID]podOwner, len(owners))
	for _, sample := range owners {
		namespace := sample.Metric["namespace"]
		pod := sample.Metric["pod"]
		kind := strings.ToLower(sample.Metric["owner_kind"])
		name := sample.Metric["owner_name"]
		if namespace == "" || pod == "" || name == "" {
			continue
		}
		switch kind {
		case "node":
			continue
		case "replicaset":
			if deployment := rsMap[namespace+"/"+name]; deployment != "" {
				out[podID{namespace: namespace, pod: pod}] = podOwner{workload: deployment, kind: "deployment"}
				continue
			}
		}
		out[podID{namespace: namespace, pod: pod}] = podOwner{workload: name, kind: kind}
	}
	return out, rsMap, nil
}

func (e *Engine) selector() string {
	parts := []string{`image!=""`, `container!=""`}
	if match := e.clusterMatch(); match != "" {
		parts = append(parts, strings.TrimPrefix(match, ","))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

func (e *Engine) clusterMatch() string {
	if e.clusterLabel == "" || e.cluster == "" {
		return ""
	}
	return fmt.Sprintf(`,%s="%s"`, e.clusterLabel, promLabelValue(e.cluster))
}

func indexSamples(samples []Sample) map[sampleID]sampleValue {
	out := make(map[sampleID]sampleValue, len(samples))
	for _, sample := range samples {
		key := sampleID{
			namespace: sample.Metric["namespace"],
			pod:       sample.Metric["pod"],
			container: sample.Metric["container"],
		}
		if key.namespace == "" || key.pod == "" || key.container == "" {
			continue
		}
		out[key] = sampleValue{value: sample.Value}
	}
	return out
}

func normalizeOptions(opts Options) Options {
	if opts.To.IsZero() {
		opts.To = time.Now().UTC().Truncate(time.Minute)
	}
	opts.To = opts.To.UTC()
	if opts.From.IsZero() {
		opts.From = opts.To.Add(-7 * 24 * time.Hour)
	}
	opts.From = opts.From.UTC()
	if !opts.To.After(opts.From) {
		opts.From = opts.To.Add(-7 * 24 * time.Hour)
	}
	if opts.CPUPercentile <= 0 || opts.CPUPercentile > 100 {
		opts.CPUPercentile = DefaultCPUPercentile
	}
	if opts.MemoryBufferPercent < 0 || opts.MemoryBufferPercent > 1000 {
		opts.MemoryBufferPercent = DefaultMemoryBufferPercent
	}
	if opts.PointsRequired < 1 {
		opts.PointsRequired = DefaultPointsRequired
	}
	if opts.OOMBumpUpRatio < 1 {
		opts.OOMBumpUpRatio = DefaultOOMBumpUpRatio
	}
	if opts.OOMMinBumpUpBytes < 0 {
		opts.OOMMinBumpUpBytes = DefaultOOMMinBumpUpBytes
	}
	if opts.Step <= 0 {
		opts.Step = DefaultStep(opts.To.Sub(opts.From))
	}
	if opts.Step < 15*time.Second {
		opts.Step = 15 * time.Second
	}
	if opts.Step > 30*time.Minute {
		opts.Step = 30 * time.Minute
	}
	return opts
}

func DefaultStep(span time.Duration) time.Duration {
	switch {
	case span <= 24*time.Hour:
		return 75 * time.Second
	case span <= 7*24*time.Hour:
		return 5 * time.Minute
	case span <= 14*24*time.Hour:
		return 10 * time.Minute
	default:
		return 15 * time.Minute
	}
}

func promDuration(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d%(24*time.Hour) == 0 && d >= 24*time.Hour {
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	}
	if d%time.Hour == 0 {
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	}
	if d%time.Minute == 0 {
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	}
	return strconv.FormatInt(int64(d/time.Second), 10) + "s"
}

func promLabelValue(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return value
}

func podKey(namespace, pod string) podID {
	return podID{namespace: namespace, pod: pod}
}

func workloadKey(namespace, workload string) string {
	return namespace + "\x00" + workload
}

func round(value float64, places int) float64 {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	scale := math.Pow10(places)
	return math.Round(value*scale) / scale
}
