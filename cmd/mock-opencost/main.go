package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/opencost"
)

// mock-opencost serves synthetic OpenCost allocation payloads so the stack can
// be demoed or load-tested without a Kubernetes cluster. It scales the number
// of pods to stress the collector and ClickHouse write path.
func main() {
	addr := flag.String("addr", ":9003", "listen address")
	pods := flag.Int("pods", 500, "number of synthetic pods per window")
	namespaces := flag.Int("namespaces", 24, "number of namespaces")
	apps := flag.Int("apps", 40, "number of distinct app labels")
	flag.Parse()

	a := &allocator{pods: *pods, namespaces: *namespaces, apps: *apps}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /allocation", a.handleAllocation)
	mux.HandleFunc("GET /allocation/summary", a.handleAllocation)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	log.Printf("mock-opencost listening on %s (pods=%d namespaces=%d)", *addr, *pods, *namespaces)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}

type allocator struct {
	pods       int
	namespaces int
	apps       int
}

func (a *allocator) handleAllocation(w http.ResponseWriter, r *http.Request) {
	start, end := window(r)
	hours := end.Sub(start).Hours()
	if hours <= 0 {
		hours = 1
	}
	items := make(map[string]opencost.Allocation, a.pods+1)
	for i := 0; i < a.pods; i++ {
		ns := fmt.Sprintf("ns-%02d", i%a.namespaces)
		app := fmt.Sprintf("app-%02d", i%a.apps)
		pod := fmt.Sprintf("%s-%s-%06d", ns, app, i)
		cpuHours := 0.15 + float64(i%13)*0.05
		ramGBHours := 0.5 + float64(i%29)*0.08
		ramByteHours := ramGBHours * 1e9
		cpuCost := cpuHours * 0.031
		ramCost := ramGBHours * 0.004
		pvCost := 0.0
		if i%5 == 0 {
			pvCost = 0.002
		}
		networkCost := 0.0005 * float64(i%11)
		lbCost := 0.0
		if i%17 == 0 {
			lbCost = 0.001
		}
		total := cpuCost + ramCost + pvCost + networkCost + lbCost
		items[pod] = opencost.Allocation{
			Name: pod,
			Properties: opencost.Properties{
				Cluster:        "mock-prod",
				Node:           fmt.Sprintf("node-%02d", i%64),
				Namespace:      ns,
				Controller:     app,
				ControllerKind: "Deployment",
				Pod:            pod,
				Container:      "app",
				Labels: map[string]string{
					"app":  app,
					"team": fmt.Sprintf("team-%02d", i%8),
				},
			},
			Start:            start.Format(time.RFC3339),
			End:              end.Format(time.RFC3339),
			Window:           opencost.Window{Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)},
			CPUHours:         cpuHours,
			RAMByteHours:     ramByteHours,
			CPURequestAvg:    cpuHours / hours * (1.2 + float64(i%7)*0.1),
			CPUUsageAvg:      cpuHours / hours,
			RAMRequestAvg:    ramByteHours / hours * (1.15 + float64(i%5)*0.08),
			RAMUsageAvg:      ramByteHours / hours,
			CPUCost:          cpuCost,
			RAMCost:          ramCost,
			PVCost:           pvCost,
			NetworkCost:      networkCost,
			LoadBalancerCost: lbCost,
			TotalCost:        total,
		}
	}
	items["idle"] = opencost.Allocation{
		Name: "idle",
		Properties: opencost.Properties{
			Cluster:        "mock-prod",
			Node:           "node-00",
			Namespace:      "__idle__",
			Controller:     "__idle__",
			ControllerKind: "idle",
		},
		Start:         start.Format(time.RFC3339),
		End:           end.Format(time.RFC3339),
		Window:        opencost.Window{Start: start.Format(time.RFC3339), End: end.Format(time.RFC3339)},
		CPURequestAvg: 64,
		CPUUsageAvg:   8,
		RAMRequestAvg: 256e9,
		RAMUsageAvg:   40e9,
		CPUCost:       5,
		RAMCost:       2,
		TotalCost:     7,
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
