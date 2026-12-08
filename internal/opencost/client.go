package opencost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const maxBody = 64 << 20

// Client is a small OpenCost allocation API client.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

func NewClient(baseURL, token string, timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		http:    &http.Client{Timeout: timeout},
	}
}

// AllocationsRange fetches allocations for an explicit [start, end) window.
// It uses the "window=start,end" parameter first and falls back to start/end
// for older OpenCost versions that reject it.
func (c *Client) AllocationsRange(ctx context.Context, start, end time.Time, aggregate, filter string) ([]Allocation, error) {
	params := allocationParams(start, end, aggregate, filter, true)
	allocs, status, err := c.fetch(ctx, params)
	if err != nil && status == http.StatusBadRequest {
		fallback := allocationParams(start, end, aggregate, filter, false)
		allocs, _, err = c.fetch(ctx, fallback)
	}
	return allocs, err
}

func allocationParams(start, end time.Time, aggregate, filter string, useWindow bool) url.Values {
	params := url.Values{}
	if useWindow {
		params.Set("window", start.UTC().Format(time.RFC3339)+","+end.UTC().Format(time.RFC3339))
	} else {
		params.Set("start", start.UTC().Format(time.RFC3339))
		params.Set("end", end.UTC().Format(time.RFC3339))
	}
	params.Set("format", "json")
	params.Set("accumulate", "false")
	params.Set("includeIdle", "true")
	if aggregate != "" {
		params.Set("aggregate", aggregate)
	}
	if filter != "" {
		params.Set("filter", filter)
	}
	return params
}

func (c *Client) fetch(ctx context.Context, params url.Values) ([]Allocation, int, error) {
	endpoint := c.baseURL + "/allocation?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("opencost request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("opencost read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("opencost status %d: %s", resp.StatusCode, snippet(body))
	}
	var decoded response
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("opencost decode: %w", err)
	}
	if decoded.Code != 0 && decoded.Code != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("opencost code %d: %s", decoded.Code, decoded.Message)
	}
	allocs, err := decodeAllocations(decoded.Data)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return allocs, resp.StatusCode, nil
}

func decodeAllocations(raw json.RawMessage) ([]Allocation, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	switch raw[0] {
	case '[':
		var items []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			var direct []Allocation
			if err2 := json.Unmarshal(raw, &direct); err2 == nil {
				return direct, nil
			}
			return nil, fmt.Errorf("opencost data: %w", err)
		}
		return collect(items), nil
	case '{':
		var item map[string]json.RawMessage
		if err := json.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("opencost data: %w", err)
		}
		return collect([]map[string]json.RawMessage{item}), nil
	default:
		return nil, fmt.Errorf("opencost data: unexpected payload")
	}
}

func collect(items []map[string]json.RawMessage) []Allocation {
	out := make([]Allocation, 0, len(items))
	for _, item := range items {
		// A single allocation object carries its own "properties" key.
		if _, ok := item["properties"]; ok {
			encoded, err := json.Marshal(item)
			if err != nil {
				continue
			}
			var alloc Allocation
			if err := json.Unmarshal(encoded, &alloc); err != nil {
				continue
			}
			out = append(out, alloc)
			continue
		}
		// Otherwise the object is a map of allocation-name -> allocation.
		for key, value := range item {
			if key == "window" {
				continue
			}
			var alloc Allocation
			if err := json.Unmarshal(value, &alloc); err != nil {
				continue
			}
			if alloc.Name == "" {
				alloc.Name = key
			}
			out = append(out, alloc)
		}
	}
	return out
}

func snippet(b []byte) string {
	const limit = 300
	s := strings.TrimSpace(string(b))
	if len(s) > limit {
		return s[:limit] + "..."
	}
	return s
}
