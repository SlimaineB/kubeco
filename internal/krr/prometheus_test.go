package krr

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPrometheusClientQuery(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("X-Scope-OrgID"); got != "tenant-a" {
			t.Errorf("tenant header = %q", got)
		}
		if got := r.FormValue("query"); got != `up{job="api"}` {
			t.Errorf("query = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"namespace":"default","pod":"web","container":"app"},"value":[1700000000,"1.5"]}]}}`))
	}))
	defer server.Close()

	client, err := NewPrometheusClient(server.URL, "secret", map[string]string{"X-Scope-OrgID": "tenant-a"}, 5*time.Second)
	if err != nil {
		t.Fatalf("NewPrometheusClient: %v", err)
	}
	samples, err := client.Query(context.Background(), `up{job="api"}`)
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(samples) != 1 || samples[0].Value != 1.5 || samples[0].Metric["container"] != "app" {
		t.Fatalf("unexpected samples: %+v", samples)
	}
}

func TestPrometheusClientErrorStatus(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, "", nil, 5*time.Second)
	if err != nil {
		t.Fatalf("NewPrometheusClient: %v", err)
	}
	if _, err := client.Query(context.Background(), "up"); err == nil {
		t.Fatal("want error for bad status")
	}
}

func TestPrometheusClientRejectsInvalidURL(t *testing.T) {
	for _, raw := range []string{"", "ftp://example.com", "http://"} {
		if _, err := NewPrometheusClient(raw, "", nil, time.Second); err == nil {
			t.Errorf("NewPrometheusClient(%q) succeeded", raw)
		}
	}
}

func TestPrometheusClientQueryRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/query_range" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if got := r.FormValue("query"); got != "sum(up)" {
			t.Errorf("query = %q", got)
		}
		if got := r.FormValue("start"); got != "1767225600" {
			t.Errorf("start = %q", got)
		}
		if got := r.FormValue("end"); got != "1767229200" {
			t.Errorf("end = %q", got)
		}
		if got := r.FormValue("step"); got != "60" {
			t.Errorf("step = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"namespace":"default"},"values":[[1767225600,"1.5"],[1767225660,"2.5"]]}]}}`))
	}))
	defer server.Close()

	client, err := NewPrometheusClient(server.URL, "", nil, 5*time.Second)
	if err != nil {
		t.Fatalf("NewPrometheusClient: %v", err)
	}
	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	series, err := client.QueryRange(context.Background(), "sum(up)", from, from.Add(time.Hour), time.Minute)
	if err != nil {
		t.Fatalf("QueryRange: %v", err)
	}
	if len(series) != 1 || len(series[0].Points) != 2 {
		t.Fatalf("unexpected series: %+v", series)
	}
	if series[0].Points[1].Value != 2.5 {
		t.Fatalf("unexpected point: %+v", series[0].Points[1])
	}
}
