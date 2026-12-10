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

type RangePoint struct {
	Timestamp time.Time
	Value     float64
}

type RangeSeries struct {
	Metric map[string]string
	Points []RangePoint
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

func (c *PrometheusClient) QueryRange(ctx context.Context, query string, from, to time.Time, step time.Duration) ([]RangeSeries, error) {
	form := url.Values{}
	form.Set("query", query)
	form.Set("start", strconv.FormatInt(from.Unix(), 10))
	form.Set("end", strconv.FormatInt(to.Unix(), 10))
	stepSeconds := int64(step.Seconds())
	if stepSeconds < 1 {
		stepSeconds = 1
	}
	form.Set("step", strconv.FormatInt(stepSeconds, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/query_range", strings.NewReader(form.Encode()))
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
	var decoded promRangeResponse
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
	out := make([]RangeSeries, 0, len(decoded.Data.Result))
	for _, result := range decoded.Data.Result {
		series := RangeSeries{Metric: result.Metric, Points: make([]RangePoint, 0, len(result.Values))}
		for _, raw := range result.Values {
			timestamp, value, ok := parseRangeValue(raw)
			if !ok {
				continue
			}
			series.Points = append(series.Points, RangePoint{Timestamp: timestamp, Value: value})
		}
		if len(series.Points) > 0 {
			out = append(out, series)
		}
	}
	return out, nil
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

type promRangeResponse struct {
	Status    string `json:"status"`
	ErrorType string `json:"errorType"`
	Error     string `json:"error"`
	Data      struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Metric map[string]string `json:"metric"`
			Values []json.RawMessage `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func parseRangeValue(raw json.RawMessage) (time.Time, float64, bool) {
	var pair []json.RawMessage
	if err := json.Unmarshal(raw, &pair); err != nil || len(pair) < 2 {
		return time.Time{}, 0, false
	}
	var timestamp float64
	if err := json.Unmarshal(pair[0], &timestamp); err != nil {
		return time.Time{}, 0, false
	}
	var text string
	if err := json.Unmarshal(pair[1], &text); err != nil {
		return time.Time{}, 0, false
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return time.Time{}, 0, false
	}
	return time.Unix(int64(timestamp), 0).UTC(), value, true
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
