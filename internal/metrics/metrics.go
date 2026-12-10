package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	Scrapes = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "kubeco",
		Name:      "collector_scrapes_total",
		Help:      "Total OpenCost scrape attempts per cluster and result.",
	}, []string{"cluster", "result"})

	Samples = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "kubeco",
		Name:      "collector_samples_total",
		Help:      "Total cost samples written to storage per cluster.",
	}, []string{"cluster"})

	ScrapeDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "kubeco",
		Name:      "collector_scrape_duration_seconds",
		Help:      "Latency of OpenCost scrape + write cycles.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"cluster"})

	LastSuccess = promauto.NewGaugeVec(prometheus.GaugeOpts{
		Namespace: "kubeco",
		Name:      "collector_last_success_timestamp_seconds",
		Help:      "Unix timestamp of the last successful scrape per cluster.",
	}, []string{"cluster"})

	HTTPRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "kubeco",
		Name:      "http_requests_total",
		Help:      "HTTP requests served by the API.",
	}, []string{"method", "route", "status"})

	PrometheusProxyRequests = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "kubeco",
		Name:      "prometheus_proxy_requests_total",
		Help:      "HTTP requests served by the Prometheus proxy.",
	}, []string{"route", "method", "status"})

	PrometheusProxyDuration = promauto.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "kubeco",
		Name:      "prometheus_proxy_duration_seconds",
		Help:      "Latency of Prometheus proxy requests.",
		Buckets:   prometheus.DefBuckets,
	}, []string{"route"})
)
