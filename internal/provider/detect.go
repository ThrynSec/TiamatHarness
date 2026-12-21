package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"tiamat-harness/internal/config"
)

func isBlockedSSRFIP(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return true
	}
	ip = ip.Unmap()
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() ||
		ip.IsMulticast()
}

func newSafeHTTPClient(allowLocal bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	if !allowLocal {
		dialer.Control = func(network, address string, c syscall.RawConn) error {
			if isBlockedSSRFIP(address) {
				return fmt.Errorf("blocked connection to private/local address")
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			DialContext: dialer.DialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			if !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				return fmt.Errorf("cross-host redirects are blocked")
			}
			return nil
		},
	}
}

// DetectModels queries a provider's live /models endpoint (OpenAI- or Anthropic-compatible)
// and returns the list of available models.
func DetectModels(ctx context.Context, pc config.ProviderConfig) ([]config.ModelConfig, error) {
	base := strings.TrimRight(strings.TrimSpace(pc.BaseURL), "/")
	if base == "" {
		return nil, fmt.Errorf("base_url is required")
	}
	parsedURL, err := url.Parse(base)
	if err != nil || parsedURL.Host == "" {
		return nil, fmt.Errorf("invalid base_url")
	}
	allowLocal := pc.Name == "local"
	if !allowLocal && !strings.EqualFold(parsedURL.Scheme, "https") {
		return nil, fmt.Errorf("remote provider base_url must use https://")
	}

	apiKey := pc.ResolveAPIKey()
	if pc.NeedsAPIKey() && apiKey == "" {
		return nil, fmt.Errorf("API key is required for %s", pc.Name)
	}

	endpoint := base + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build models request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	if strings.EqualFold(pc.Protocol, "anthropic") {
		req.Header.Set("anthropic-version", "2023-06-01")
		if apiKey != "" {
			req.Header.Set("x-api-key", apiKey)
		}
	} else if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	for k, v := range pc.CustomHeaders {
		req.Header.Set(k, v)
	}

	httpClient := newSafeHTTPClient(allowLocal)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to provider endpoint")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, fmt.Errorf("read models response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		// V-03: Never reflect raw upstream error bodies (prevents SSRF response disclosure).
		return nil, fmt.Errorf("provider returned HTTP %d", resp.StatusCode)
	}

	var parsed struct {
		Data []struct {
			ID               string `json:"id"`
			Name             string `json:"name"`
			DisplayName      string `json:"display_name"`
			ContextLength    int    `json:"context_length"`
			MaxContextLength int    `json:"max_context_length"`
			ContextWindow    int    `json:"context_window"`
			InputTokenLimit  int    `json:"input_token_limit"`
			Pricing          *struct {
				Prompt         any `json:"prompt"`
				Completion     any `json:"completion"`
				InputCacheRead any `json:"input_cache_read"`
			} `json:"pricing"`
		} `json:"data"`
		Models []struct {
			ID              string `json:"id"`
			Name            string `json:"name"`
			ContextLength   int    `json:"context_length"`
			InputTokenLimit int    `json:"inputTokenLimit"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("invalid models JSON from provider")
	}

	pickCtx := func(id string, candidates ...int) int {
		for _, v := range candidates {
			if v > 0 {
				return v
			}
		}
		return inferContextWindow(id)
	}
	parsePerTokenToPer1M := func(v any) float64 {
		switch x := v.(type) {
		case float64:
			if x > 0 {
				return x * 1_000_000.0
			}
		case string:
			if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil && f > 0 {
				return f * 1_000_000.0
			}
		}
		return 0
	}

	seen := make(map[string]bool)
	var models []config.ModelConfig
	for _, m := range parsed.Data {
		if m.ID == "" || seen[m.ID] {
			continue
		}
		seen[m.ID] = true
		label := m.DisplayName
		if label == "" {
			label = m.Name
		}
		if label == "" {
			label = m.ID
		}
		mc := config.ModelConfig{
			ID:            m.ID,
			Name:          label,
			ContextWindow: pickCtx(m.ID, m.ContextWindow, m.ContextLength, m.MaxContextLength, m.InputTokenLimit),
		}
		if m.Pricing != nil {
			mc.InputCostPer1M = parsePerTokenToPer1M(m.Pricing.Prompt)
			mc.OutputCostPer1M = parsePerTokenToPer1M(m.Pricing.Completion)
			mc.CachedInputCostPer1M = parsePerTokenToPer1M(m.Pricing.InputCacheRead)
		}
		models = append(models, mc)
	}
	for _, m := range parsed.Models {
		id := m.ID
		if id == "" {
			id = m.Name
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := m.Name
		if label == "" {
			label = id
		}
		models = append(models, config.ModelConfig{
			ID:            id,
			Name:          label,
			ContextWindow: pickCtx(id, m.ContextLength, m.InputTokenLimit),
		})
	}

	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	if len(models) == 0 {
		return nil, fmt.Errorf("no models returned by provider")
	}
	return models, nil
}

// inferContextWindow returns a sensible default context window for well-known model families
// when a provider's /models endpoint does not include context length metadata.
func inferContextWindow(modelID string) int {
	id := strings.ToLower(modelID)
	switch {
	case strings.Contains(id, "gemini-2") || strings.Contains(id, "gemini-1.5") || strings.Contains(id, "gemini-3"):
		return 1000000
	case strings.Contains(id, "gpt-4.1"):
		return 1000000
	case strings.Contains(id, "gpt-5"):
		return 400000
	case strings.Contains(id, "claude-"):
		return 200000
	case strings.Contains(id, "o1") || strings.Contains(id, "o3") || strings.Contains(id, "o4"):
		return 200000
	case strings.Contains(id, "codestral") || strings.Contains(id, "devstral"):
		return 256000
	case strings.Contains(id, "qwen3") || strings.Contains(id, "qwen-max") || strings.Contains(id, "qwen-plus"):
		return 256000
	case strings.Contains(id, "deepseek"):
		return 128000
	default:
		return 128000
	}
}
