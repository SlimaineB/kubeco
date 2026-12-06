package opencost

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

// UnmountedPVC is a persistent volume claim that no pod is currently using.
type UnmountedPVC struct {
	Namespace      string
	ClaimName      string
	PV             string
	StorageClass   string
	CapacityBytes  float64
	PricePerGBHour float64
}

// UnmountedPVCs reads OpenCost's Prometheus metrics and returns claims that
// OpenCost reports with pod="unmounted-pvs". It uses pv_hourly_cost and
// kubecost_pv_info to price each claim, falling back to the average price of
// its storage class when the exact PV is not priced.
func (c *Client) UnmountedPVCs(ctx context.Context) ([]UnmountedPVC, error) {
	endpoint := c.baseURL + "/metrics"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/plain")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("opencost metrics request: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return nil, fmt.Errorf("opencost metrics status %d: %s", resp.StatusCode, snippet(body))
	}
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("opencost metrics decode: %w", err)
	}

	pricesByPV := map[string]float64{}
	classByPV := map[string]string{}
	for _, m := range familyMetrics(families, "pv_hourly_cost") {
		pv := firstLabel(m, "persistentvolume", "volumename")
		if pv == "" {
			continue
		}
		if price := metricValue(m); price > 0 {
			pricesByPV[pv] = price
		}
	}
	for _, m := range familyMetrics(families, "kubecost_pv_info") {
		pv := metricLabel(m, "persistentvolume")
		class := metricLabel(m, "storageclass")
		if pv != "" && class != "" {
			classByPV[pv] = class
		}
	}
	classPrices := map[string][]float64{}
	var allPrices []float64
	for pv, price := range pricesByPV {
		allPrices = append(allPrices, price)
		if class := classByPV[pv]; class != "" {
			classPrices[class] = append(classPrices[class], price)
		}
	}

	type claimInfo struct {
		storageClass string
		pv           string
	}
	claims := map[string]claimInfo{}
	for _, m := range familyMetrics(families, "kube_persistentvolumeclaim_info") {
		namespace := metricLabel(m, "namespace")
		name := metricLabel(m, "persistentvolumeclaim")
		if namespace == "" || name == "" {
			continue
		}
		claims[namespace+"\x00"+name] = claimInfo{
			storageClass: metricLabel(m, "storageclass"),
			pv:           metricLabel(m, "volumename"),
		}
	}

	seen := map[string]struct{}{}
	out := make([]UnmountedPVC, 0, 16)
	for _, m := range familyMetrics(families, "pod_pvc_allocation") {
		if metricLabel(m, "pod") != "unmounted-pvs" {
			continue
		}
		namespace := metricLabel(m, "namespace")
		claim := metricLabel(m, "persistentvolumeclaim")
		if namespace == "" || claim == "" {
			continue
		}
		key := namespace + "\x00" + claim
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		info := claims[key]
		pv := firstNonEmpty(metricLabel(m, "persistentvolume"), info.pv)
		class := firstNonEmpty(info.storageClass, classByPV[pv])
		price := pricesByPV[pv]
		if price <= 0 && class != "" {
			price = average(classPrices[class])
		}
		if price <= 0 {
			price = average(allPrices)
		}
		out = append(out, UnmountedPVC{
			Namespace:      namespace,
			ClaimName:      claim,
			PV:             pv,
			StorageClass:   class,
			CapacityBytes:  metricValue(m),
			PricePerGBHour: price,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Namespace == out[j].Namespace {
			return out[i].ClaimName < out[j].ClaimName
		}
		return out[i].Namespace < out[j].Namespace
	})
	return out, nil
}

func familyMetrics(families map[string]*dto.MetricFamily, name string) []*dto.Metric {
	family := families[name]
	if family == nil {
		return nil
	}
	return family.GetMetric()
}

func metricLabel(metric *dto.Metric, name string) string {
	for _, label := range metric.GetLabel() {
		if label.GetName() == name {
			return label.GetValue()
		}
	}
	return ""
}

func firstLabel(metric *dto.Metric, names ...string) string {
	for _, name := range names {
		if value := metricLabel(metric, name); value != "" {
			return value
		}
	}
	return ""
}

func metricValue(metric *dto.Metric) float64 {
	if gauge := metric.GetGauge(); gauge != nil {
		return gauge.GetValue()
	}
	return metric.GetUntyped().GetValue()
}

func average(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var total float64
	for _, value := range values {
		total += value
	}
	return total / float64(len(values))
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
