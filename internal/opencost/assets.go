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
)

// Assets fetches OpenCost assets for a relative window (e.g. "60m").
// OpenCost computes assets for recent windows only, so the collector uses this
// to enrich PV rows with claim metadata (claim name, namespace, capacity).
func (c *Client) Assets(ctx context.Context, window string) ([]Asset, error) {
	if window == "" {
		window = "60m"
	}
	params := url.Values{}
	params.Set("window", window)
	params.Set("format", "json")
	endpoint := c.baseURL + "/assets?" + params.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("opencost assets request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, fmt.Errorf("opencost assets read: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("opencost assets status %d: %s", resp.StatusCode, snippet(body))
	}
	var decoded response
	if err := json.Unmarshal(body, &decoded); err != nil {
		return nil, fmt.Errorf("opencost assets decode: %w", err)
	}
	if decoded.Code != 0 && decoded.Code != http.StatusOK {
		return nil, fmt.Errorf("opencost assets code %d: %s", decoded.Code, decoded.Message)
	}
	return decodeAssets(decoded.Data)
}

func decodeAssets(raw json.RawMessage) ([]Asset, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	switch raw[0] {
	case '{':
		var items map[string]Asset
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("opencost assets data: %w", err)
		}
		out := make([]Asset, 0, len(items))
		for key, asset := range items {
			if asset.Properties.Name == "" {
				asset.Properties.Name = key
			}
			out = append(out, asset)
		}
		return out, nil
	case '[':
		var items []Asset
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, fmt.Errorf("opencost assets data: %w", err)
		}
		return items, nil
	default:
		return nil, fmt.Errorf("opencost assets data: unexpected payload")
	}
}

// PVName extracts a readable volume name from an allocation pvs map key such
// as "cluster=k3s:name=pvc-123" and falls back to the provider ID.
func PVName(key, providerID string) string {
	for _, part := range strings.Split(key, ":") {
		if strings.HasPrefix(part, "name=") {
			if name := strings.TrimPrefix(part, "name="); name != "" {
				return name
			}
		}
	}
	if providerID != "" {
		return providerID
	}
	return key
}
