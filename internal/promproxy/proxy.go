package promproxy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/slim/kubeco/internal/config"
	"github.com/slim/kubeco/internal/metrics"
)

const defaultMaxBodyBytes = 8 << 20

var metricNameRe = regexp.MustCompile(`^[A-Za-z_:][A-Za-z0-9_:]*$`)

type Proxy struct {
	routes []*route
	http   *http.Server
	logger *slog.Logger
}

type route struct {
	name       string
	prefix     string
	upstream   *url.URL
	timeout    time.Duration
	maxBody    int64
	transforms []requestTransform
	proxy      *httputil.ReverseProxy
}

// New builds a stateless Prometheus/Mimir reverse proxy. It can be run as a
// standalone deployment and scaled horizontally; routes are independent and
// hold no mutable state.
func New(cfg config.PrometheusProxyConfig, logger *slog.Logger) (*Proxy, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if len(cfg.Routes) == 0 {
		return nil, fmt.Errorf("prometheus_proxy.routes is required")
	}
	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = ":8081"
	}
	maxBody := cfg.MaxBodyBytes
	if maxBody <= 0 {
		maxBody = defaultMaxBodyBytes
	}
	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}

	routes := make([]*route, 0, len(cfg.Routes))
	seen := make(map[string]bool, len(cfg.Routes))
	for i, rc := range cfg.Routes {
		rt, err := newRoute(i, rc, maxBody, transport, logger)
		if err != nil {
			return nil, err
		}
		if seen[rt.prefix] {
			return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): duplicate path_prefix %q", i, rt.name, rt.prefix)
		}
		seen[rt.prefix] = true
		routes = append(routes, rt)
	}
	sort.SliceStable(routes, func(i, j int) bool {
		return len(routes[i].prefix) > len(routes[j].prefix)
	})

	p := &Proxy{
		routes: routes,
		logger: logger,
	}
	p.http = &http.Server{
		Addr:         addr,
		Handler:      p.handler(),
		ReadTimeout:  cfg.ReadTimeout.Std(),
		WriteTimeout: cfg.WriteTimeout.Std(),
		IdleTimeout:  cfg.IdleTimeout.Std(),
	}
	if p.http.ReadTimeout <= 0 {
		p.http.ReadTimeout = 30 * time.Second
	}
	if p.http.WriteTimeout <= 0 {
		p.http.WriteTimeout = 60 * time.Second
	}
	if p.http.IdleTimeout <= 0 {
		p.http.IdleTimeout = 60 * time.Second
	}
	return p, nil
}

func newRoute(index int, cfg config.PrometheusProxyRoute, maxBody int64, transport http.RoundTripper, logger *slog.Logger) (*route, error) {
	name := strings.TrimSpace(cfg.Name)
	if name == "" {
		name = fmt.Sprintf("route-%d", index+1)
	}
	prefix := strings.TrimSpace(cfg.PathPrefix)
	if prefix == "" {
		prefix = "/"
	}
	if !strings.HasPrefix(prefix, "/") {
		return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): path_prefix must start with /", index, name)
	}
	prefix = strings.TrimRight(prefix, "/")
	if prefix == "" {
		prefix = "/"
	}
	upstreamRaw := strings.TrimRight(strings.TrimSpace(cfg.UpstreamURL), "/")
	upstream, err := url.Parse(upstreamRaw)
	if err != nil || (upstream.Scheme != "http" && upstream.Scheme != "https") || upstream.Host == "" {
		return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): invalid upstream_url %q", index, name, cfg.UpstreamURL)
	}
	timeout := cfg.Timeout.Std()
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	headers := make(map[string]string, len(cfg.Headers))
	for key, value := range cfg.Headers {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		headers[key] = value
	}
	aliases := make(map[string]string, len(cfg.MetricAliases))
	for from, to := range cfg.MetricAliases {
		from, to = strings.TrimSpace(from), strings.TrimSpace(to)
		if from == "" || to == "" {
			return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): metric alias entries need from and to", index, name)
		}
		if !metricNameRe.MatchString(from) || !metricNameRe.MatchString(to) {
			return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): invalid metric alias %q -> %q", index, name, from, to)
		}
		aliases[from] = to
	}

	var transforms []requestTransform
	if len(aliases) > 0 {
		transforms = append(transforms, metricAliasTransform{aliases: aliases})
	}
	if len(headers) > 0 {
		transforms = append(transforms, headerTransform{set: headers})
	}
	username := strings.TrimSpace(cfg.BasicAuth.Username)
	if username != "" {
		password, err := readSecret(cfg.BasicAuth.Password, cfg.BasicAuth.PasswordFile)
		if err != nil {
			return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): %w", index, name, err)
		}
		if password == "" {
			return nil, fmt.Errorf("prometheus_proxy.routes[%d] (%s): basic_auth.password or password_file is required", index, name)
		}
		transforms = append(transforms, basicAuthTransform{username: username, password: password})
	}

	rt := &route{
		name:       name,
		prefix:     prefix,
		upstream:   upstream,
		timeout:    timeout,
		maxBody:    maxBody,
		transforms: transforms,
	}
	rt.proxy = &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.SetXForwarded()
			pr.Out.Host = upstream.Host
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logger.Error("prometheus proxy upstream failed", "route", name, "upstream", upstreamRaw, "err", err)
			http.Error(w, "prometheus proxy: upstream request failed", http.StatusBadGateway)
		},
	}
	return rt, nil
}

func readSecret(value, file string) (string, error) {
	value = strings.TrimSpace(value)
	if strings.TrimSpace(file) != "" {
		data, err := os.ReadFile(strings.TrimSpace(file))
		if err != nil {
			return "", fmt.Errorf("read password_file: %w", err)
		}
		return strings.TrimRight(string(data), "\r\n"), nil
	}
	return value, nil
}

func (p *Proxy) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz", "/readyz":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = io.WriteString(w, "ok\n")
			return
		case "/metrics":
			promhttp.Handler().ServeHTTP(w, r)
			return
		}
		rt := p.match(r.URL.Path)
		if rt == nil {
			http.NotFound(w, r)
			return
		}
		rt.serveHTTP(w, r)
	})
}

func (p *Proxy) match(path string) *route {
	for _, rt := range p.routes {
		if pathMatches(rt.prefix, path) {
			return rt
		}
	}
	return nil
}

func pathMatches(prefix, path string) bool {
	if prefix == "/" {
		return true
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func (rt *route) serveHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	status := &statusRecorder{ResponseWriter: w}
	defer func() {
		code := status.status
		if code == 0 {
			code = http.StatusOK
		}
		metrics.PrometheusProxyRequests.WithLabelValues(rt.name, r.Method, strconv.Itoa(code)).Inc()
		metrics.PrometheusProxyDuration.WithLabelValues(rt.name).Observe(time.Since(start).Seconds())
	}()

	ctx := r.Context()
	if rt.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, rt.timeout)
		defer cancel()
	}
	r = r.WithContext(ctx)

	payload, err := readPayload(r, rt.maxBody)
	if err != nil {
		http.Error(status, "prometheus proxy: "+err.Error(), http.StatusBadRequest)
		return
	}
	rc := &requestContext{request: r, query: payload.query, form: payload.form, formPresent: payload.formPresent}
	for _, transform := range rt.transforms {
		if err := transform.transform(rc); err != nil {
			http.Error(status, "prometheus proxy: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if err := payload.write(r); err != nil {
		http.Error(status, "prometheus proxy: "+err.Error(), http.StatusInternalServerError)
		return
	}

	r.URL.Path = stripPrefix(r.URL.Path, rt.prefix)
	r.URL.RawPath = ""
	rt.proxy.ServeHTTP(status, r)
}

func stripPrefix(path, prefix string) string {
	if prefix == "/" {
		return path
	}
	path = strings.TrimPrefix(path, prefix)
	if path == "" {
		return "/"
	}
	if path[0] != '/' {
		return "/" + path
	}
	return path
}

type payload struct {
	query       url.Values
	form        url.Values
	formPresent bool
}

func readPayload(r *http.Request, maxBody int64) (*payload, error) {
	p := &payload{query: cloneValues(r.URL.Query())}
	if r.Method != http.MethodPost && r.Method != http.MethodPut && r.Method != http.MethodPatch {
		return p, nil
	}
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if !strings.HasPrefix(contentType, "application/x-www-form-urlencoded") || r.Body == nil {
		return p, nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return nil, fmt.Errorf("read form body: %w", err)
	}
	_ = r.Body.Close()
	if int64(len(body)) > maxBody {
		return nil, fmt.Errorf("form body exceeds %d bytes", maxBody)
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, fmt.Errorf("parse form body: %w", err)
	}
	p.form = form
	p.formPresent = true
	return p, nil
}

func (p *payload) write(r *http.Request) error {
	r.URL.RawQuery = p.query.Encode()
	if !p.formPresent {
		return nil
	}
	body := p.form.Encode()
	r.Body = io.NopCloser(strings.NewReader(body))
	r.ContentLength = int64(len(body))
	r.Header.Set("Content-Length", strconv.Itoa(len(body)))
	return nil
}

func cloneValues(values url.Values) url.Values {
	out := make(url.Values, len(values))
	for key, list := range values {
		out[key] = append([]string(nil), list...)
	}
	return out
}

func (p *Proxy) Run(ctx context.Context) error {
	errCh := make(chan error, 1)
	go func() {
		if err := p.http.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	p.logger.Info("prometheus proxy listening", "addr", p.http.Addr, "routes", len(p.routes))
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return p.http.Shutdown(shutdownCtx)
	case err := <-errCh:
		return err
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status != 0 {
		return
	}
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(body []byte) (int, error) {
	if r.status == 0 {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(body)
}

func (r *statusRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}
