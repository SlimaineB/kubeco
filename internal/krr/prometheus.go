package krr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxPrometheusBody = 64 << 20

type QueryClient interface {
	Query(ctx context.Context, query string) ([]Sample, error)
}

type Sample struct {
	Metric map[string]string
	Value  float64
}

type PrometheusClient struct {
	baseURL string
	token   string
	headers map[string]string
	http    *http.Client
}

func NewPrometheusClient(baseURL, token string, headers map[string]string, timeout time.Duration) (*PrometheusClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, fmt.Errorf("prometheus url is required")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid prometheus url %q", baseURL)
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	clean := make(map[string]string, len(headers))
	for key, value := range headers {
		if strings.TrimSpace(key) != "" {
			clean[key] = value
		}
	}
	return &PrometheusClient{
		baseURL: baseURL,
		token:   token,
		headers: clean,
		http:    &http.Client{Timeout: timeout},
	}, nil
}

func (c *PrometheusClient) Query(ctx context.Context, query string) ([]Sample, error) {
	form := url.Values{}
	form.Set("query", query)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/query", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	for key, value := range c.headers {
		req.Header.Set(key, value)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("prometheus request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPrometheusBody))
	if err != nil {
		return nil, fmt.Errorf("prometheus read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus status %d: %s", resp.StatusCode, snippet(body))
	}
	var decoded promResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("prometheus decode: %w", err)
	}
	if decoded.Status != "success" {
		message := decoded.Error
		if message == "" {
			message = decoded.ErrorType
		}
		if message == "" {
			message = "query failed"
		}
		return nil, fmt.Errorf("prometheus: %s", message)
	}
	out := make([]Sample, 0, len(decoded.Data.Result))
	for _, result := range decoded.Data.Result {
		value, ok := parseValue(result.Value)
		if !ok {
			continue
		}
		out = append(out, Sample{Metric: result.Metric, Value: value})
	}
	return out, nil
}

type promResponse struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
	Data      struct {
		ResultType string       `json:"resultType"`
		Result     []promResult `json:"result"`
	} `json:"data"`
}

type promResult struct {
	Metric map[string]string `json:"metric"`
	Value  json.RawMessage   `json:"value"`
}

func parseValue(raw json.RawMessage) (float64, bool) {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var pair []json.RawMessage
	if err := json.Unmarshal(raw, &pair); err != nil || len(pair) < 2 {
		return 0, false
	}
	var text string
	if err := json.Unmarshal(pair[1], &text); err != nil {
		return 0, false
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return 0, false
	}
	return value, true
}

func snippet(b []byte) string {
	const limit = 300
	s := strings.TrimSpace(string(b))
	if len(s) > limit {
		return s[:limit] + "..."
	}
	return s
}
