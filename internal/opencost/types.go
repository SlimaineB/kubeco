package opencost

import (
	"encoding/json"
	"time"
)

// Allocation mirrors the subset of the OpenCost allocation payload that we
// persist. Numbers are in the currency configured on the OpenCost side.
type Allocation struct {
	Name             string             `json:"name"`
	Properties       Properties         `json:"properties"`
	Window           Window             `json:"window"`
	Start            string             `json:"start"`
	End              string             `json:"end"`
	CPUHours         float64            `json:"cpuCoreHours"`
	RAMByteHours     float64            `json:"ramByteHours"`
	GPUHours         float64            `json:"gpuHours"`
	PVByteHours      float64            `json:"pvByteHours"`
	Minutes          float64            `json:"minutes"`
	CPURequestAvg    float64            `json:"cpuCoreRequestAverage"`
	CPUUsageAvg      float64            `json:"cpuCoreUsageAverage"`
	RAMRequestAvg    float64            `json:"ramByteRequestAverage"`
	RAMUsageAvg      float64            `json:"ramByteUsageAverage"`
	CPUEfficiency    float64            `json:"cpuEfficiency"`
	RAMEfficiency    float64            `json:"ramEfficiency"`
	TotalEfficiency  float64            `json:"totalEfficiency"`
	CPUCost          float64            `json:"cpuCost"`
	RAMCost          float64            `json:"ramCost"`
	GPUCost          float64            `json:"gpuCost"`
	PVCost           float64            `json:"pvCost"`
	NetworkCost      float64            `json:"networkCost"`
	LoadBalancerCost float64            `json:"loadBalancerCost"`
	SharedCost       float64            `json:"sharedCost"`
	ExternalCost     float64            `json:"externalCost"`
	TotalCost        float64            `json:"totalCost"`
	PVs              map[string]PVEntry `json:"pvs"`
}

// PVEntry is the per-volume breakdown attached to an allocation.
type PVEntry struct {
	ByteHours  float64 `json:"byteHours"`
	Cost       float64 `json:"cost"`
	ProviderID string  `json:"providerID"`
	Adjustment float64 `json:"adjustment"`
}

// Asset is the subset of the OpenCost /assets payload used for PV metadata.
type Asset struct {
	Type           string          `json:"type"`
	Properties     AssetProperties `json:"properties"`
	Window         Window          `json:"window"`
	Start          string          `json:"start"`
	End            string          `json:"end"`
	Minutes        float64         `json:"minutes"`
	ByteHours      float64         `json:"byteHours"`
	Bytes          float64         `json:"bytes"`
	TotalCost      float64         `json:"totalCost"`
	StorageClass   string          `json:"storageClass"`
	VolumeName     string          `json:"volumeName"`
	ClaimName      string          `json:"claimName"`
	ClaimNamespace string          `json:"claimNamespace"`
}

type AssetProperties struct {
	Category   string `json:"category"`
	Provider   string `json:"provider"`
	Service    string `json:"service"`
	Cluster    string `json:"cluster"`
	Name       string `json:"name"`
	ProviderID string `json:"providerID"`
}

type Properties struct {
	Cluster        string            `json:"cluster"`
	Node           string            `json:"node"`
	Namespace      string            `json:"namespace"`
	Controller     string            `json:"controller"`
	ControllerKind string            `json:"controllerKind"`
	Pod            string            `json:"pod"`
	Container      string            `json:"container"`
	Labels         map[string]string `json:"labels"`
}

type Window struct {
	Start string `json:"start"`
	End   string `json:"end"`
}

type response struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// timeLayouts covers the formats OpenCost instances have emitted over time.
var timeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05Z0700",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
}

func ParseTimestamp(s string) (time.Time, bool) {
	if s == "" || s == "null" {
		return time.Time{}, false
	}
	for _, layout := range timeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}
