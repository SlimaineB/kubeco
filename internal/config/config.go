package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration is a time.Duration that unmarshals from strings such as "1h30m".
type Duration time.Duration

func (d *Duration) UnmarshalYAML(value *yaml.Node) error {
	var s string
	if err := value.Decode(&s); err != nil {
		return err
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) Std() time.Duration { return time.Duration(d) }

type Config struct {
	LogLevel        string                `yaml:"log_level"`
	Server          ServerConfig          `yaml:"server"`
	ClickHouse      ClickHouseConfig      `yaml:"clickhouse"`
	Collector       CollectorConfig       `yaml:"collector"`
	Alerts          AlertsConfig          `yaml:"alerts"`
	ArgoCD          ArgoCDConfig          `yaml:"argocd"`
	Direct          DirectConfig          `yaml:"direct"`
	PrometheusProxy PrometheusProxyConfig `yaml:"prometheus_proxy"`
}

type ServerConfig struct {
	Addr         string   `yaml:"addr"`
	Currency     string   `yaml:"currency"`
	ReadTimeout  Duration `yaml:"read_timeout"`
	WriteTimeout Duration `yaml:"write_timeout"`
	IdleTimeout  Duration `yaml:"idle_timeout"`
	EnableCORS   bool     `yaml:"enable_cors"`
}

type ClickHouseConfig struct {
	DSN                 string   `yaml:"dsn"`
	Database            string   `yaml:"database"`
	BatchSize           int      `yaml:"batch_size"`
	FlushInterval       Duration `yaml:"flush_interval"`
	RawRetentionDays    int      `yaml:"raw_retention_days"`
	RollupRetentionDays int      `yaml:"rollup_retention_days"`
}

type CollectorConfig struct {
	Interval         Duration        `yaml:"interval"`
	Window           Duration        `yaml:"window"`
	Lookback         int             `yaml:"lookback"`
	Currency         string          `yaml:"currency"`
	Aggregate        string          `yaml:"aggregate"`
	StoreRaw         bool            `yaml:"store_raw"`
	LabelKeys        []string        `yaml:"label_keys"`
	ExcludeLabelKeys []string        `yaml:"exclude_label_keys"`
	Clusters         []ClusterConfig `yaml:"clusters"`
}

type ClusterConfig struct {
	Name                   string            `yaml:"name"`
	ClusterID              string            `yaml:"cluster_id"`
	OpenCostURL            string            `yaml:"opencost_url"`
	Token                  string            `yaml:"token"`
	Timeout                Duration          `yaml:"timeout"`
	Filter                 string            `yaml:"filter"`
	Namespaces             []string          `yaml:"namespaces"`
	PrometheusURL          string            `yaml:"prometheus_url"`
	PrometheusToken        string            `yaml:"prometheus_token"`
	PrometheusTenant       string            `yaml:"prometheus_tenant"`
	PrometheusClusterLabel string            `yaml:"prometheus_cluster_label"`
	PrometheusHeaders      map[string]string `yaml:"prometheus_headers"`
}

func (c ClusterConfig) ID() string {
	if c.ClusterID != "" {
		return c.ClusterID
	}
	return c.Name
}

type AlertsConfig struct {
	Enabled      bool     `yaml:"enabled"`
	EvalInterval Duration `yaml:"eval_interval"`
	Cooldown     Duration `yaml:"cooldown"`
	WarnRatio    float64  `yaml:"warn_ratio"`
}

type ArgoCDConfig struct {
	Enabled         bool              `yaml:"enabled"`
	URL             string            `yaml:"url"`
	Token           string            `yaml:"token"`
	TokenFile       string            `yaml:"token_file"`
	Insecure        bool              `yaml:"insecure"`
	Timeout         Duration          `yaml:"timeout"`
	RefreshInterval Duration          `yaml:"refresh_interval"`
	ClusterMap      map[string]string `yaml:"cluster_map"`
}

type DirectConfig struct {
	Enabled       bool   `yaml:"enabled"`
	Kubeconfig    string `yaml:"kubeconfig"`
	Context       string `yaml:"context"`
	ClusterID     string `yaml:"cluster_id"`
	InPlaceResize bool   `yaml:"in_place_resize"`
}

// PrometheusProxyConfig describes the optional stateless Prometheus/Mimir
// gateway. Routes are matched by longest path prefix so one deployment can
// serve several tenants, clusters or metric mappings.
type PrometheusProxyConfig struct {
	Addr         string                 `yaml:"addr"`
	ReadTimeout  Duration               `yaml:"read_timeout"`
	WriteTimeout Duration               `yaml:"write_timeout"`
	IdleTimeout  Duration               `yaml:"idle_timeout"`
	MaxBodyBytes int64                  `yaml:"max_body_bytes"`
	Routes       []PrometheusProxyRoute `yaml:"routes"`
}

type PrometheusProxyRoute struct {
	Name          string                   `yaml:"name"`
	PathPrefix    string                   `yaml:"path_prefix"`
	UpstreamURL   string                   `yaml:"upstream_url"`
	Timeout       Duration                 `yaml:"timeout"`
	Headers       map[string]string        `yaml:"headers"`
	MetricAliases map[string]string        `yaml:"metric_aliases"`
	BasicAuth     PrometheusProxyBasicAuth `yaml:"basic_auth"`
}

type PrometheusProxyBasicAuth struct {
	Username     string `yaml:"username"`
	Password     string `yaml:"password"`
	PasswordFile string `yaml:"password_file"`
}

func Default() *Config {
	return &Config{
		LogLevel: "info",
		Server: ServerConfig{
			Addr:         ":8080",
			Currency:     "USD",
			ReadTimeout:  Duration(10 * time.Second),
			WriteTimeout: Duration(30 * time.Second),
			IdleTimeout:  Duration(60 * time.Second),
		},
		ClickHouse: ClickHouseConfig{
			DSN:                 "clickhouse://localhost:9000/kubeco",
			Database:            "kubeco",
			BatchSize:           5000,
			FlushInterval:       Duration(5 * time.Second),
			RawRetentionDays:    30,
			RollupRetentionDays: 400,
		},
		Collector: CollectorConfig{
			Interval:  Duration(time.Minute),
			Window:    Duration(time.Hour),
			Lookback:  2,
			Currency:  "USD",
			Aggregate: "pod",
			StoreRaw:  true,
		},
		Alerts: AlertsConfig{
			Enabled:      true,
			EvalInterval: Duration(5 * time.Minute),
			Cooldown:     Duration(6 * time.Hour),
			WarnRatio:    0.8,
		},
		ArgoCD: ArgoCDConfig{
			Timeout:         Duration(10 * time.Second),
			RefreshInterval: Duration(30 * time.Second),
			ClusterMap:      map[string]string{},
		},
		PrometheusProxy: PrometheusProxyConfig{
			Addr:         ":8081",
			ReadTimeout:  Duration(30 * time.Second),
			WriteTimeout: Duration(60 * time.Second),
			IdleTimeout:  Duration(60 * time.Second),
			MaxBodyBytes: 8 << 20,
		},
	}
}

// Load reads a YAML config file and applies environment overrides. A missing
// file is not an error: defaults are used instead.
func Load(path string) (*Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, fmt.Errorf("parse %s: %w", path, err)
			}
		case errors.Is(err, os.ErrNotExist):
			// defaults only
		default:
			return nil, fmt.Errorf("read %s: %w", path, err)
		}
	}
	applyEnv(cfg)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("KUBECO_LOG_LEVEL"); v != "" {
		cfg.LogLevel = v
	}
	if v := os.Getenv("KUBECO_SERVER_ADDR"); v != "" {
		cfg.Server.Addr = v
	}
	if v := os.Getenv("KUBECO_CLICKHOUSE_DSN"); v != "" {
		cfg.ClickHouse.DSN = v
	}
	if v := os.Getenv("KUBECO_CLICKHOUSE_DATABASE"); v != "" {
		cfg.ClickHouse.Database = v
	}
	if v := os.Getenv("KUBECO_CURRENCY"); v != "" {
		cfg.Collector.Currency = v
	}
	if v := os.Getenv("KUBECO_ARGOCD_ENABLED"); v != "" {
		cfg.ArgoCD.Enabled = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
	}
	if v := os.Getenv("KUBECO_ARGOCD_URL"); v != "" {
		cfg.ArgoCD.URL = v
	}
	if v := os.Getenv("KUBECO_ARGOCD_TOKEN"); v != "" {
		cfg.ArgoCD.Token = v
	}
	if v := os.Getenv("KUBECO_ARGOCD_TOKEN_FILE"); v != "" {
		cfg.ArgoCD.TokenFile = v
	}
	if v := os.Getenv("KUBECO_ARGOCD_INSECURE"); v != "" {
		cfg.ArgoCD.Insecure = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
	}
	if v := os.Getenv("KUBECO_ARGOCD_CLUSTER_MAP"); v != "" {
		cfg.ArgoCD.ClusterMap = parseClusterMap(v)
	}
	if v := os.Getenv("KUBECO_DIRECT_ENABLED"); v != "" {
		cfg.Direct.Enabled = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
	}
	if v := os.Getenv("KUBECO_DIRECT_CLUSTER_ID"); v != "" {
		cfg.Direct.ClusterID = v
	}
	if v := os.Getenv("KUBECO_DIRECT_IN_PLACE_RESIZE"); v != "" {
		cfg.Direct.InPlaceResize = v == "1" || strings.EqualFold(v, "true") || strings.EqualFold(v, "yes")
	}
}

func parseClusterMap(raw string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		key, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if ok && key != "" && value != "" {
			out[key] = value
		}
	}
	return out
}

func (c *Config) Validate() error {
	if c.Server.Addr == "" {
		return errors.New("server.addr is required")
	}
	if c.Server.Currency == "" {
		c.Server.Currency = "USD"
	}
	if c.ClickHouse.DSN == "" {
		return errors.New("clickhouse.dsn is required")
	}
	if c.Collector.Interval.Std() <= 0 {
		return errors.New("collector.interval must be positive")
	}
	if c.Collector.Window.Std() <= 0 {
		return errors.New("collector.window must be positive")
	}
	if c.Collector.Currency == "" {
		c.Collector.Currency = "USD"
	}
	if c.Collector.Lookback < 1 {
		c.Collector.Lookback = 1
	}
	if c.ClickHouse.BatchSize <= 0 {
		c.ClickHouse.BatchSize = 5000
	}
	if c.ClickHouse.FlushInterval.Std() <= 0 {
		c.ClickHouse.FlushInterval = Duration(5 * time.Second)
	}
	if c.ClickHouse.RawRetentionDays < 0 {
		c.ClickHouse.RawRetentionDays = 0
	}
	if c.ClickHouse.RollupRetentionDays < 0 {
		c.ClickHouse.RollupRetentionDays = 0
	}
	if c.Alerts.WarnRatio <= 0 || c.Alerts.WarnRatio > 1 {
		c.Alerts.WarnRatio = 0.8
	}
	c.ArgoCD.URL = strings.TrimRight(strings.TrimSpace(c.ArgoCD.URL), "/")
	if c.ArgoCD.URL != "" && (c.ArgoCD.Token != "" || c.ArgoCD.TokenFile != "") {
		c.ArgoCD.Enabled = true
	}
	if c.ArgoCD.Enabled {
		if c.ArgoCD.URL == "" {
			return errors.New("argocd.url is required when argocd is enabled")
		}
		if c.ArgoCD.Token == "" && c.ArgoCD.TokenFile == "" {
			return errors.New("argocd.token or argocd.token_file is required when argocd is enabled")
		}
	}
	if c.ArgoCD.Timeout.Std() <= 0 {
		c.ArgoCD.Timeout = Duration(10 * time.Second)
	}
	if c.ArgoCD.RefreshInterval.Std() <= 0 {
		c.ArgoCD.RefreshInterval = Duration(30 * time.Second)
	}
	if c.ArgoCD.ClusterMap == nil {
		c.ArgoCD.ClusterMap = map[string]string{}
	}
	for i := range c.Collector.Clusters {
		cl := &c.Collector.Clusters[i]
		if cl.Name == "" && cl.ClusterID == "" {
			return fmt.Errorf("collector.clusters[%d]: name or cluster_id is required", i)
		}
		if cl.OpenCostURL == "" {
			return fmt.Errorf("collector.clusters[%d] (%s): opencost_url is required", i, cl.ID())
		}
		cl.OpenCostURL = strings.TrimRight(cl.OpenCostURL, "/")
		cl.PrometheusURL = strings.TrimRight(strings.TrimSpace(cl.PrometheusURL), "/")
		if cl.Timeout.Std() <= 0 {
			cl.Timeout = Duration(15 * time.Second)
		}
	}
	return c.normalizePrometheusProxy()
}

func (c *Config) normalizePrometheusProxy() error {
	proxy := &c.PrometheusProxy
	if len(proxy.Routes) == 0 {
		return nil
	}
	if strings.TrimSpace(proxy.Addr) == "" {
		proxy.Addr = ":8081"
	}
	if proxy.ReadTimeout.Std() <= 0 {
		proxy.ReadTimeout = Duration(30 * time.Second)
	}
	if proxy.WriteTimeout.Std() <= 0 {
		proxy.WriteTimeout = Duration(60 * time.Second)
	}
	if proxy.IdleTimeout.Std() <= 0 {
		proxy.IdleTimeout = Duration(60 * time.Second)
	}
	if proxy.MaxBodyBytes <= 0 {
		proxy.MaxBodyBytes = 8 << 20
	}
	prefixes := make(map[string]bool, len(proxy.Routes))
	for i := range proxy.Routes {
		route := &proxy.Routes[i]
		if strings.TrimSpace(route.Name) == "" {
			route.Name = fmt.Sprintf("route-%d", i+1)
		}
		route.PathPrefix = strings.TrimSpace(route.PathPrefix)
		if route.PathPrefix == "" {
			route.PathPrefix = "/"
		}
		if !strings.HasPrefix(route.PathPrefix, "/") {
			return fmt.Errorf("prometheus_proxy.routes[%d] (%s): path_prefix must start with /", i, route.Name)
		}
		route.PathPrefix = strings.TrimRight(route.PathPrefix, "/")
		if route.PathPrefix == "" {
			route.PathPrefix = "/"
		}
		if prefixes[route.PathPrefix] {
			return fmt.Errorf("prometheus_proxy.routes[%d] (%s): duplicate path_prefix %q", i, route.Name, route.PathPrefix)
		}
		prefixes[route.PathPrefix] = true
		route.UpstreamURL = strings.TrimRight(strings.TrimSpace(route.UpstreamURL), "/")
		if route.UpstreamURL == "" {
			return fmt.Errorf("prometheus_proxy.routes[%d] (%s): upstream_url is required", i, route.Name)
		}
		if route.Timeout.Std() <= 0 {
			route.Timeout = Duration(30 * time.Second)
		}
		if route.Headers == nil {
			route.Headers = map[string]string{}
		}
		if route.MetricAliases == nil {
			route.MetricAliases = map[string]string{}
		}
	}
	return nil
}
