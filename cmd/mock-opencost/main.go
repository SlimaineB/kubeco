package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/opencost"
)

const gib = 1024 * 1024 * 1024

// mock-opencost serves synthetic OpenCost allocation, asset and Prometheus
// payloads so the stack can be demoed or load-tested without a Kubernetes
// cluster. It scales the number of pods to stress the collector and ClickHouse
// write path and can act as a small fake Prometheus for KRR and volume usage.
func main() {
	addr := flag.String("addr", ":9003", "listen address")
	pods := flag.Int("pods", 500, "number of synthetic pods per window")
	namespaces := flag.Int("namespaces", 24, "number of namespaces")
	apps := flag.Int("apps", 40, "number of distinct app labels")
	nodes := flag.Int("nodes", 64, "number of synthetic nodes")
	cluster := flag.String("cluster", "mock-prod", "synthetic cluster ID")
	namespaceNames := flag.String("namespace-names", "", "optional comma-separated namespace names")
	appNames := flag.String("app-names", "", "optional comma-separated workload names")
	flag.Parse()

	sim := newSimulator(*pods, *namespaces, *apps, *nodes, *cluster, splitNames(*namespaceNames), splitNames(*appNames))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /allocation", sim.handleAllocation)
	mux.HandleFunc("GET /allocation/summary", sim.handleAllocation)
	mux.HandleFunc("GET /assets", sim.handleAssets)
	mux.HandleFunc("GET /metrics", sim.handleMetrics)
	mux.HandleFunc("GET /api/v1/query", sim.handleQuery)
	mux.HandleFunc("POST /api/v1/query", sim.handleQuery)
	mux.HandleFunc("GET /api/v1/query_range", sim.handleQueryRange)
	mux.HandleFunc("POST /api/v1/query_range", sim.handleQueryRange)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	log.Printf("mock-opencost listening on %s (cluster=%s pods=%d namespaces=%d apps=%d nodes=%d)",
		*addr, sim.cluster, sim.pods, sim.namespaces, sim.apps, sim.nodes)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

func splitNames(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if name := strings.TrimSpace(part); name != "" {
			out = append(out, name)
		}
	}
	return out
}

type pvc struct {
	PV           string
	Claim        string
	Namespace    string
	StorageClass string
	Capacity     float64
	Used         float64
	Unmounted    bool
}

type podInfo struct {
	Index     int
	Namespace string
	App       string
	Node      string
	Pod       string
	Container string
	CPU       float64
	RAM       float64
	CPUReq    float64
	RAMReq    float64
	PVC       *pvc
	OOM       bool
}

type simulator struct {
	pods       int
	namespaces int
	apps       int
	nodes      int
	cluster    string
	nsNames    []string
	appNames   []string
	pvcs       []pvc
	podsInfo   []podInfo
}

func newSimulator(pods, namespaces, apps, nodes int, cluster string, nsNames, appNames []string) *simulator {
	if pods < 1 {
		pods = 1
	}
	if namespaces < 1 {
		namespaces = 1
	}
	if apps < 1 {
		apps = 1
	}
	if nodes < 1 {
		nodes = 1
	}
	if cluster == "" {
		cluster = "mock-prod"
	}
	s := &simulator{
		pods: pods, namespaces: namespaces, apps: apps, nodes: nodes, cluster: cluster,
		nsNames: nsNames, appNames: appNames,
	}
	for i := 0; i < namespaces; i++ {
		s.nsNames = s.ensureName(s.nsNames, i, "ns-%02d")
	}
	for i := 0; i < apps; i++ {
		s.appNames = s.ensureName(s.appNames, i, "app-%02d")
	}
	s.buildPods()
	s.buildPVCs()
	return s
}

func (s *simulator) ensureName(names []string, i int, pattern string) []string {
	if i < len(names) {
		return names
	}
	return append(names, fmt.Sprintf(pattern, i))
}

func (s *simulator) namespace(i int) string {
	idx := i % s.namespaces
	if idx < len(s.nsNames) && s.nsNames[idx] != "" {
		return s.nsNames[idx]
	}
	return fmt.Sprintf("ns-%02d", idx)
}

func (s *simulator) app(i int) string {
	idx := i % s.apps
	if idx < len(s.appNames) && s.appNames[idx] != "" {
		return s.appNames[idx]
	}
	return fmt.Sprintf("app-%02d", idx)
}

func (s *simulator) node(i int) string {
	return fmt.Sprintf("node-%02d", i%s.nodes)
}

func (s *simulator) buildPods() {
	s.podsInfo = make([]podInfo, 0, s.pods)
	for i := 0; i < s.pods; i++ {
		ns := s.namespace(i)
		app := s.app(i)
		cpu := 0.02 + float64((i*7)%18)*0.006
		cpureq := 0.12 + float64((i*5)%11)*0.04
		ram := (180.0 + float64((i*13)%180)) * 1024 * 1024
		ramreq := (320.0 + float64((i*11)%220)) * 1024 * 1024
		s.podsInfo = append(s.podsInfo, podInfo{
			Index: i, Namespace: ns, App: app, Node: s.node(i),
			Pod: fmt.Sprintf("%s-%s-%06d", ns, app, i), Container: "app",
			CPU: cpu, RAM: ram, CPUReq: cpureq, RAMReq: ramreq,
			OOM: i%37 == 0,
		})
	}
}

func (s *simulator) buildPVCs() {
	classes := []string{"gp3", "gp2", "io2", "st1"}
	for nsIdx := 0; nsIdx < s.namespaces; nsIdx++ {
		ns := s.nsNames[nsIdx]
		claim := "data-" + ns
		if len(claim) > 63 {
			claim = claim[:63]
		}
		p := pvc{
			PV:           "pvc-" + ns + "-data",
			Claim:        claim,
			Namespace:    ns,
			StorageClass: classes[nsIdx%len(classes)],
			Capacity:     float64(64+nsIdx*32) * gib,
			Used:         float64(18+nsIdx*7) * gib,
		}
		s.pvcs = append(s.pvcs, p)
	}
	unmountedNames := []string{"archive-old", "snapshot-restore", "legacy-uploads"}
	unmountedNS := []string{"analytics", "platform", "batch"}
	for i, name := range unmountedNames {
		ns := unmountedNS[i%len(unmountedNS)]
		if i < len(s.pvcs) {
			ns = s.pvcs[i].Namespace
		}
		s.pvcs = append(s.pvcs, pvc{
			PV:           "pvc-" + ns + "-" + name,
			Claim:        name,
			Namespace:    ns,
			StorageClass: classes[i%len(classes)],
			Capacity:     float64(32+i*16) * gib,
			Used:         0,
			Unmounted:    true,
		})
	}
	// Attach the first mounted PVC in each namespace to one pod in that namespace.
	assigned := make(map[int]bool)
	for i := range s.pvcs {
		if s.pvcs[i].Unmounted || assigned[i] {
			continue
		}
		for j := range s.podsInfo {
			if s.podsInfo[j].Namespace != s.pvcs[i].Namespace || s.podsInfo[j].PVC != nil {
				continue
			}
			s.podsInfo[j].PVC = &s.pvcs[i]
			assigned[i] = true
			break
		}
	}
}

func pvcByteHours(p *pvc, hours float64) float64 {
	if p == nil {
		return 0
	}
	return p.Capacity * hours
}

func (s *simulator) handleAllocation(w http.ResponseWriter, r *http.Request) {
	start, end := window(r)
	hours := end.Sub(start).Hours()
	if hours <= 0 {
		hours = 1
	}
	items := make(map[string]opencost.Allocation, s.pods+1)
	for _, p := range s.podsInfo {
		pvCost := 0.0
		var pvs map[string]opencost.PVEntry
		if p.PVC != nil {
			pvCost = p.PVC.Capacity / gib * 0.00008 * hours
			pvs = map[string]opencost.PVEntry{
				"cluster=" + s.cluster + ":name=" + p.PVC.PV: {
					ByteHours:  p.PVC.Capacity * hours,
					Cost:       pvCost,
					ProviderID: "vol-" + strings.TrimPrefix(p.PVC.PV, "pvc-"),
				},
			}
		}
		cpuCost := p.CPU * 0.031 * hours
		ramCost := p.RAM / gib * 0.004 * hours
		networkCost := 0.0005 * float64(p.Index%11)
		lbCost := 0.0
		if p.Index%17 == 0 {
			lbCost = 0.001
		}
		total := cpuCost + ramCost + pvCost + networkCost + lbCost
		items[p.Pod] = opencost.Allocation{
			Name: p.Pod,
			Properties: opencost.Properties{
				Cluster:        s.cluster,
				Node:           p.Node,
				Namespace:      p.Namespace,
				Controller:     p.App,
				ControllerKind: "Deployment",
				Pod:            p.Pod,
				Container:      p.Container,
				Labels: map[string]string{
					"app":         p.App,
					"team":        fmt.Sprintf("team-%02d", p.Index%8),
					"env":         "prod",
					"cost-center": fmt.Sprintf("cc-%02d", p.Index%6),
					"tier":        []string{"frontend", "backend", "data"}[p.Index%3],
				},
			},
			Start:            start.Format(time.RFC3339),
			End:              end.Format(time.RFC3339),
			Window:           opencost.Window{Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)},
			CPUHours:         p.CPU * hours,
			RAMByteHours:     p.RAM * hours,
			PVByteHours:      pvcByteHours(p.PVC, hours),
			CPURequestAvg:    p.CPUReq,
			CPUUsageAvg:      p.CPU,
			RAMRequestAvg:    p.RAMReq,
			RAMUsageAvg:      p.RAM,
			CPUCost:          cpuCost,
			RAMCost:          ramCost,
			PVCost:           pvCost,
			NetworkCost:      networkCost,
			LoadBalancerCost: lbCost,
			TotalCost:        total,
			PVs:              pvs,
		}
	}
	items["idle"] = opencost.Allocation{
		Name: "idle",
		Properties: opencost.Properties{
			Cluster:        s.cluster,
			Node:           "node-00",
			Namespace:      "__idle__",
			Controller:     "__idle__",
			ControllerKind: "idle",
		},
		Start:         start.Format(time.RFC3339),
		End:           end.Format(time.RFC3339),
		Window:        opencost.Window{Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)},
		CPURequestAvg: float64(s.nodes) * 1.4,
		CPUUsageAvg:   float64(s.nodes) * 0.18,
		RAMRequestAvg: float64(s.nodes) * 12 * gib,
		RAMUsageAvg:   float64(s.nodes) * 2.4 * gib,
		CPUCost:       float64(s.nodes) * 0.3,
		RAMCost:       float64(s.nodes) * 0.05,
		TotalCost:     float64(s.nodes) * 0.35,
	}
	payload := map[string]any{
		"code": 200,
		"data": []map[string]opencost.Allocation{items},
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		log.Printf("encode allocations: %v", err)
	}
}

func (s *simulator) handleAssets(w http.ResponseWriter, r *http.Request) {
	start, end := window(r)
	assets := make(map[string]opencost.Asset, len(s.pvcs))
	for _, p := range s.pvcs {
		cost := 0.0
		if !p.Unmounted {
			cost = p.Capacity / gib * 0.00008
		}
		assets[p.PV] = opencost.Asset{
			Type: "Disk",
			Properties: opencost.AssetProperties{
				Category:   "Storage",
				Provider:   "AWS",
				Cluster:    s.cluster,
				Name:       p.PV,
				ProviderID: "vol-" + strings.TrimPrefix(p.PV, "pvc-"),
			},
			Window:         opencost.Window{Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)},
			Start:          start.Format(time.RFC3339),
			End:            end.Format(time.RFC3339),
			Minutes:        end.Sub(start).Minutes(),
			ByteHours:      p.Capacity * end.Sub(start).Hours(),
			Bytes:          p.Capacity,
			TotalCost:      cost,
			StorageClass:   p.StorageClass,
			VolumeName:     p.PV,
			ClaimName:      p.Claim,
			ClaimNamespace: p.Namespace,
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"code": 200, "data": assets})
}

func (s *simulator) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, p := range s.pvcs {
		if !p.Unmounted {
			continue
		}
		price := p.Capacity / gib * 0.00008
		fmt.Fprintf(w, "pod_pvc_allocation{cluster=%q,namespace=%q,persistentvolumeclaim=%q,pod=%q} 1\n", s.cluster, p.Namespace, p.Claim, "unmounted-pvs")
		fmt.Fprintf(w, "pv_hourly_cost{cluster=%q,persistentvolume=%q,storageclass=%q} %g\n", s.cluster, p.PV, p.StorageClass, price)
		fmt.Fprintf(w, "kubecost_pv_info{cluster=%q,persistentvolume=%q,storageclass=%q} 1\n", s.cluster, p.PV, p.StorageClass)
		fmt.Fprintf(w, "kube_persistentvolumeclaim_info{cluster=%q,namespace=%q,persistentvolumeclaim=%q,storageclass=%q,volumename=%q} 1\n", s.cluster, p.Namespace, p.Claim, p.StorageClass, p.PV)
	}
}

type promSample struct {
	Metric map[string]string `json:"metric"`
	Value  []any             `json:"value"`
}

type promMatrix struct {
	Metric map[string]string `json:"metric"`
	Values [][]any           `json:"values"`
}

func (s *simulator) handleQuery(w http.ResponseWriter, r *http.Request) {
	q, _ := queryAndParams(r)
	now := time.Now().Unix()
	writePromJSON(w, "vector", s.vector(q, now))
}

func (s *simulator) handleQueryRange(w http.ResponseWriter, r *http.Request) {
	q, params := queryAndParams(r)
	from, to, step := rangeParams(params)
	writePromJSON(w, "matrix", s.matrix(q, from, to, step))
}

func queryAndParams(r *http.Request) (string, map[string]string) {
	_ = r.ParseForm()
	params := make(map[string]string, len(r.Form))
	for key := range r.Form {
		params[key] = r.Form.Get(key)
	}
	if q := r.URL.Query().Get("query"); q != "" {
		params["query"] = q
	}
	return params["query"], params
}

func rangeParams(params map[string]string) (time.Time, time.Time, time.Duration) {
	end := time.Now().UTC()
	start := end.Add(-time.Hour)
	if raw := params["end"]; raw != "" {
		if ts, err := strconv.ParseFloat(raw, 64); err == nil {
			end = time.Unix(int64(ts), 0).UTC()
		}
	}
	if raw := params["start"]; raw != "" {
		if ts, err := strconv.ParseFloat(raw, 64); err == nil {
			start = time.Unix(int64(ts), 0).UTC()
		}
	}
	step := time.Minute
	if raw := params["step"]; raw != "" {
		if seconds, err := strconv.ParseFloat(raw, 64); err == nil && seconds > 0 {
			step = time.Duration(seconds * float64(time.Second))
		}
	}
	if !end.After(start) {
		start = end.Add(-time.Hour)
	}
	return start, end, step
}

func writePromJSON(w http.ResponseWriter, resultType string, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": resultType,
			"result":     result,
		},
	})
}

func sample(metric map[string]string, ts int64, value float64) promSample {
	return promSample{Metric: metric, Value: []any{ts, strconv.FormatFloat(value, 'g', -1, 64)}}
}

func (s *simulator) vector(q string, now int64) []promSample {
	switch {
	case strings.Contains(q, "kube_pod_owner"):
		out := make([]promSample, 0, len(s.podsInfo))
		for _, p := range s.podsInfo {
			out = append(out, sample(map[string]string{
				"cluster": s.cluster, "namespace": p.Namespace, "pod": p.Pod,
				"owner_kind": "Deployment", "owner_name": p.App,
			}, now, 1))
		}
		return out
	case strings.Contains(q, "kube_replicaset_owner"):
		out := make([]promSample, 0, len(s.appNames))
		for i, app := range s.appNames {
			out = append(out, sample(map[string]string{
				"cluster": s.cluster, "namespace": s.namespace(i), "replicaset": app + "-7c9f",
				"owner_kind": "Deployment", "owner_name": app,
			}, now, 1))
		}
		return out
	case strings.Contains(q, "kube_pod_container_resource_requests"):
		out := make([]promSample, 0, len(s.podsInfo))
		for _, p := range s.podsInfo {
			value := p.RAMReq
			resource := "memory"
			if strings.Contains(q, `resource="cpu"`) {
				value = p.CPUReq
				resource = "cpu"
			}
			out = append(out, sample(map[string]string{
				"cluster": s.cluster, "namespace": p.Namespace, "pod": p.Pod,
				"container": p.Container, "resource": resource,
			}, now, value))
		}
		return out
	case strings.Contains(q, "kube_pod_container_status_last_terminated_reason"):
		out := make([]promSample, 0, 4)
		for _, p := range s.podsInfo {
			if !p.OOM {
				continue
			}
			out = append(out, sample(map[string]string{
				"cluster": s.cluster, "namespace": p.Namespace, "pod": p.Pod,
				"container": p.Container, "reason": "OOMKilled",
			}, now, 1))
			if len(out) >= 4 {
				break
			}
		}
		return out
	case strings.Contains(q, "kubelet_volume_stats_used_bytes"):
		return s.volumeSamples(now, func(p pvc) float64 { return p.Used }, false)
	case strings.Contains(q, "kubelet_volume_stats_capacity_bytes"):
		return s.volumeSamples(now, func(p pvc) float64 { return p.Capacity }, false)
	case strings.Contains(q, "kubelet_volume_stats_available_bytes"):
		return s.volumeSamples(now, func(p pvc) float64 { return math.Max(0, p.Capacity-p.Used) }, false)
	case strings.Contains(q, "container_cpu_usage_seconds_total"):
		if strings.Contains(q, "count_over_time") {
			return s.containerCount(now)
		}
		out := make([]promSample, 0, len(s.podsInfo))
		for _, p := range s.podsInfo {
			out = append(out, sample(s.containerLabels(p), now, p.CPU))
		}
		return out
	case strings.Contains(q, "container_memory_working_set_bytes"):
		if strings.Contains(q, "count_over_time") {
			return s.containerCount(now)
		}
		out := make([]promSample, 0, len(s.podsInfo))
		for _, p := range s.podsInfo {
			out = append(out, sample(s.containerLabels(p), now, p.RAM))
		}
		return out
	default:
		// Unknown PromQL is intentionally empty rather than an error so the UI
		// can degrade gracefully while the simulator is extended.
		return []promSample{}
	}
}

func (s *simulator) volumeSamples(now int64, value func(pvc) float64, includeUnmounted bool) []promSample {
	out := make([]promSample, 0, len(s.pvcs))
	for _, p := range s.pvcs {
		if p.Unmounted && !includeUnmounted {
			continue
		}
		out = append(out, sample(map[string]string{
			"cluster": s.cluster, "namespace": p.Namespace, "persistentvolumeclaim": p.Claim,
		}, now, value(p)))
	}
	return out
}

func (s *simulator) containerLabels(p podInfo) map[string]string {
	return map[string]string{
		"cluster": s.cluster, "namespace": p.Namespace, "pod": p.Pod,
		"container": p.Container, "image": p.App + ":1.0",
	}
}

func (s *simulator) containerCount(now int64) []promSample {
	out := make([]promSample, 0, len(s.podsInfo))
	for _, p := range s.podsInfo {
		out = append(out, sample(s.containerLabels(p), now, 168))
	}
	return out
}

func (s *simulator) matrix(q string, from, to time.Time, step time.Duration) []promMatrix {
	if step <= 0 {
		step = time.Minute
	}
	cpu := strings.Contains(q, "container_cpu_usage_seconds_total")
	ram := strings.Contains(q, "container_memory_working_set_bytes")
	if !cpu && !ram {
		return []promMatrix{}
	}
	base := 0.06
	if ram {
		base = 220 * 1024 * 1024
	}
	points := int(to.Sub(from)/step) + 1
	if points < 1 {
		points = 1
	}
	if points > 5000 {
		points = 5000
	}
	values := make([][]any, 0, points)
	for i := 0; i < points; i++ {
		ts := from.Add(time.Duration(i) * step).Unix()
		wave := 0.8 + 0.18*math.Sin(float64(i)/11)
		if ram {
			wave = 0.78 + 0.22*math.Sin(float64(i)/17)
		}
		values = append(values, []any{ts, strconv.FormatFloat(base*wave, 'g', -1, 64)})
	}
	return []promMatrix{{Metric: map[string]string{"cluster": s.cluster}, Values: values}}
}

func window(r *http.Request) (time.Time, time.Time) {
	now := time.Now().UTC().Truncate(time.Hour)
	start, end := now.Add(-time.Hour), now

	if raw := r.URL.Query().Get("start"); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			start = t.UTC()
		}
	}
	if raw := r.URL.Query().Get("end"); raw != "" {
		if t, err := time.Parse(time.RFC3339, raw); err == nil {
			end = t.UTC()
		}
	}
	if raw := r.URL.Query().Get("window"); raw != "" {
		if s, e, ok := strings.Cut(raw, ","); ok {
			if t, err := time.Parse(time.RFC3339, s); err == nil {
				start = t.UTC()
			}
			if t, err := time.Parse(time.RFC3339, e); err == nil {
				end = t.UTC()
			}
		}
	}
	if !end.After(start) {
		start, end = now.Add(-time.Hour), now
	}
	return start, end
}
