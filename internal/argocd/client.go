package argocd

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/slim/kubeco/internal/config"
)

type Client struct {
	baseURL    string
	token      string
	clusterMap map[string]string
	http       *http.Client
	logger     *slog.Logger
}

func New(cfg config.ArgoCDConfig, logger *slog.Logger) (*Client, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" && cfg.TokenFile != "" {
		data, err := os.ReadFile(cfg.TokenFile)
		if err != nil {
			return nil, fmt.Errorf("read argocd token file: %w", err)
		}
		token = strings.TrimSpace(string(data))
	}
	if token == "" {
		return nil, fmt.Errorf("argocd token is empty")
	}
	timeout := cfg.Timeout.Std()
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.Insecure {
		transport.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	clusterMap := cfg.ClusterMap
	if clusterMap == nil {
		clusterMap = map[string]string{}
	}
	return &Client{
		baseURL:    strings.TrimRight(cfg.URL, "/"),
		token:      token,
		clusterMap: clusterMap,
		http:       &http.Client{Timeout: timeout, Transport: transport},
		logger:     logger,
	}, nil
}

func (c *Client) Enabled() bool { return c != nil }

func (c *Client) ClusterName(kubecoID string) string {
	if c == nil {
		return kubecoID
	}
	if name := c.clusterMap[kubecoID]; name != "" {
		return name
	}
	return kubecoID
}

func (c *Client) WebURL(app string) string {
	if c == nil {
		return ""
	}
	return c.baseURL + "/applications/" + url.PathEscape(app)
}

func (c *Client) Applications(ctx context.Context) ([]Application, error) {
	var out ApplicationList
	if err := c.do(ctx, http.MethodGet, "/api/v1/applications", nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *Client) ManagedResources(ctx context.Context, app string) ([]ManagedResource, error) {
	var out ManagedResourceList
	path := "/api/v1/applications/" + url.PathEscape(app) + "/managed-resources"
	if err := c.do(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return out.Items, nil
}

func (c *Client) GetResource(ctx context.Context, app string, ref ResourceRef) (string, error) {
	query := url.Values{}
	query.Set("group", ref.Group)
	query.Set("version", ref.Version)
	query.Set("kind", ref.Kind)
	query.Set("namespace", ref.Namespace)
	query.Set("resourceName", ref.Name)
	var out ResourceResponse
	path := "/api/v1/applications/" + url.PathEscape(app) + "/resource"
	if err := c.do(ctx, http.MethodGet, path, query, nil, &out); err != nil {
		return "", err
	}
	return out.Manifest, nil
}

func (c *Client) PatchResource(ctx context.Context, app string, ref ResourceRef, patchType, patch string) error {
	query := url.Values{}
	query.Set("namespace", ref.Namespace)
	query.Set("resourceName", ref.Name)
	query.Set("version", ref.Version)
	query.Set("kind", ref.Kind)
	query.Set("group", ref.Group)
	query.Set("patchType", normalizePatchType(patchType))
	encoded, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("encode argocd patch: %w", err)
	}
	path := "/api/v1/applications/" + url.PathEscape(app) + "/resource"
	return c.do(ctx, http.MethodPost, path, query, json.RawMessage(encoded), nil)
}

func normalizePatchType(patchType string) string {
	switch strings.ToLower(strings.TrimSpace(patchType)) {
	case "", "merge", "merge-patch", "application/merge-patch+json":
		return "application/merge-patch+json"
	case "json", "json-patch", "application/json-patch+json":
		return "application/json-patch+json"
	case "strategic", "strategic-merge", "application/strategic-merge-patch+json":
		return "application/strategic-merge-patch+json"
	default:
		return patchType
	}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any, out any) error {
	if c == nil {
		return fmt.Errorf("argocd is not configured")
	}
	target := c.baseURL + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode argocd request: %w", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return fmt.Errorf("build argocd request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call argocd: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("argocd %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	if out == nil {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
		return fmt.Errorf("decode argocd response: %w", err)
	}
	return nil
}

func (c *Client) ServerVersion(ctx context.Context) (string, error) {
	var out struct {
		Version string `json:"Version"`
	}
	if err := c.do(ctx, http.MethodGet, "/api/version", nil, nil, &out); err != nil {
		return "", err
	}
	return out.Version, nil
}
