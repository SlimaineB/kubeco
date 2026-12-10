package promproxy

import "testing"

func TestRewritePromQL(t *testing.T) {
	aliases := map[string]string{
		"pod_info":                           "kube_pod_info",
		"container_memory_allocations_bytes": "container_memory_working_set_bytes",
		"kube_pod_container_status_running":  "kube_pod_container_info",
		"pod_pvc_volume":                     "kube_pod_spec_volumes_persistentvolumeclaims_info",
	}
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "metric selector",
			in:   `pod_info{namespace="team-a"}`,
			want: `kube_pod_info{namespace="team-a"}`,
		},
		{
			name: "nested function",
			in:   `sum(rate(container_memory_allocations_bytes{container!=""}[5m])) by (pod)`,
			want: `sum(rate(container_memory_working_set_bytes{container!=""}[5m])) by (pod)`,
		},
		{
			name: "comparison still rewrites",
			in:   `pod_info != 0`,
			want: `kube_pod_info != 0`,
		},
		{
			name: "equality comparison rewrites",
			in:   `pod_info == 1`,
			want: `kube_pod_info == 1`,
		},
		{
			name: "label key is untouched",
			in:   `up{pod_info="literal"}`,
			want: `up{pod_info="literal"}`,
		},
		{
			name: "string and label_replace target are untouched",
			in:   `label_replace(pod_pvc_volume, "dst", "$1", "pod_pvc_volume", "pod_pvc_volume")`,
			want: `label_replace(kube_pod_spec_volumes_persistentvolumeclaims_info, "dst", "$1", "pod_pvc_volume", "pod_pvc_volume")`,
		},
		{
			name: "comment is untouched",
			in:   "# pod_info\npod_info",
			want: "# pod_info\nkube_pod_info",
		},
		{
			name: "unknown metric is untouched",
			in:   `up`,
			want: `up`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := rewritePromQL(tc.in, aliases); got != tc.want {
				t.Fatalf("rewritePromQL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
