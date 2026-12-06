package opencost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestUnmountedPVCs(t *testing.T) {
	metrics := `# HELP pod_pvc_allocation pod_pvc_allocation
# TYPE pod_pvc_allocation gauge
pod_pvc_allocation{namespace="ns",persistentvolume="pv-a",persistentvolumeclaim="data",pod="unmounted-pvs"} 2147483648
pod_pvc_allocation{namespace="ns",persistentvolume="pv-a",persistentvolumeclaim="data",pod="app-0"} 2147483648
# HELP pv_hourly_cost pv_hourly_cost
# TYPE pv_hourly_cost gauge
pv_hourly_cost{persistentvolume="pv-a",volumename="pv-a"} 0.0001
# HELP kubecost_pv_info kubecost_pv_info
# TYPE kubecost_pv_info gauge
kubecost_pv_info{persistentvolume="pv-a",storageclass="fast"} 1
# HELP kube_persistentvolumeclaim_info kube_persistentvolumeclaim_info
# TYPE kube_persistentvolumeclaim_info gauge
kube_persistentvolumeclaim_info{namespace="ns",persistentvolumeclaim="data",storageclass="fast",volumename="pv-a"} 1
`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte(metrics))
	}))
	defer server.Close()

	client := NewClient(server.URL, "", 5*time.Second)
	rows, err := client.UnmountedPVCs(context.Background())
	if err != nil {
		t.Fatalf("unmounted pvcs: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("expected 1 unmounted pvc, got %d", len(rows))
	}
	row := rows[0]
	if row.Namespace != "ns" || row.ClaimName != "data" || row.PV != "pv-a" || row.StorageClass != "fast" {
		t.Fatalf("unexpected pvc: %+v", row)
	}
	if row.CapacityBytes != 2147483648 || row.PricePerGBHour != 0.0001 {
		t.Fatalf("unexpected capacity/price: %+v", row)
	}
}
