package provider

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed default_pricing.json
var defaultPricingJSON []byte

// ModelPricing stores USD pricing per 1,000,000 tokens.
type ModelPricing struct {
	InputPer1M       float64 `json:"input_per_1m"`
	OutputPer1M      float64 `json:"output_per_1m"`
	CachedInputPer1M float64 `json:"cached_input_per_1m,omitempty"`
}

type pricingFile struct {
	UpdatedAt string                             `json:"updated_at,omitempty"`
	Notes     string                             `json:"notes,omitempty"`
	Providers map[string]map[string]ModelPricing `json:"providers"`
}

// PricingCatalog holds model pricing backed by an embedded default catalog and
// an editable ~/.tiamat/pricing.json file (with optional live sync from models.dev).
type PricingCatalog struct {
	mu        sync.RWMutex
	path      string
	updatedAt string
	notes     string
	providers map[string]map[string]ModelPricing
}

// LoadPricingCatalog loads the embedded premade pricing table and overlays or seeds path (~/.tiamat/pricing.json).
func LoadPricingCatalog(path string) *PricingCatalog {
	cat := &PricingCatalog{
		path:      path,
		providers: make(map[string]map[string]ModelPricing),
	}
	cat.loadBytes(defaultPricingJSON, true)

	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			cat.loadBytes(data, false)
		} else if os.IsNotExist(err) {
			_ = os.MkdirAll(filepath.Dir(path), 0o700)
			_ = os.WriteFile(path, defaultPricingJSON, 0o600)
		}
	}
	return cat
}

func (c *PricingCatalog) loadBytes(data []byte, replace bool) {
	var pf pricingFile
	if err := json.Unmarshal(data, &pf); err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if replace {
		c.providers = make(map[string]map[string]ModelPricing)
	}
	if pf.UpdatedAt != "" {
		c.updatedAt = pf.UpdatedAt
	}
	if pf.Notes != "" {
		c.notes = pf.Notes
	}
	for prov, models := range pf.Providers {
		pKey := strings.ToLower(strings.TrimSpace(prov))
		if pKey == "" {
			continue
		}
		if c.providers[pKey] == nil {
			c.providers[pKey] = make(map[string]ModelPricing)
		}
		for mod, price := range models {
			mKey := strings.ToLower(strings.TrimSpace(mod))
			if mKey == "" {
				continue
			}
			c.providers[pKey][mKey] = price
		}
	}
}

func (c *PricingCatalog) saveLocked() error {
	if c.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	pf := pricingFile{
		UpdatedAt: c.updatedAt,
		Notes:     c.notes,
		Providers: c.providers,
	}
	data, err := json.MarshalIndent(pf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(c.path, append(data, '\n'), 0o600)
}

// Lookup resolves USD per-1M-token pricing for (providerName, modelID) via exact match,
// longest prefix match, provider wildcard ("*"), or cross-provider lookup for OpenRouter/Other.
func (c *PricingCatalog) Lookup(providerName, modelID string) (ModelPricing, bool) {
	if c == nil {
		return ModelPricing{}, false
	}
	prov := strings.ToLower(strings.TrimSpace(providerName))
	mod := normalizePricingModelID(modelID)

	c.mu.RLock()
	defer c.mu.RUnlock()

	if p, ok := lookupInMap(c.providers[prov], mod); ok {
		return p, true
	}

	// For aggregators/custom endpoints (e.g. openrouter "anthropic/claude-sonnet-4" or other),
	// try matching the vendor prefix or bare model ID against known provider tables.
	if prov == "openrouter" || prov == "other" || prov == "" {
		if vendor, bare, hasSlash := strings.Cut(mod, "/"); hasSlash {
			if mapped := mapExternalProviderName(vendor); mapped != "" {
				if p, ok := lookupInMap(c.providers[mapped], normalizePricingModelID(bare)); ok {
					return p, true
				}
			}
			for _, m := range c.providers {
				if p, ok := lookupInMapNoWildcard(m, normalizePricingModelID(bare)); ok {
					return p, true
				}
			}
		}
		for _, m := range c.providers {
			if p, ok := lookupInMapNoWildcard(m, mod); ok {
				return p, true
			}
		}
	}

	return ModelPricing{}, false
}

func normalizePricingModelID(id string) string {
	s := strings.ToLower(strings.TrimSpace(id))
	s = strings.TrimPrefix(s, "models/")
	return s
}

func lookupInMap(m map[string]ModelPricing, mod string) (ModelPricing, bool) {
	if len(m) == 0 {
		return ModelPricing{}, false
	}
	if p, ok := lookupInMapNoWildcard(m, mod); ok {
		return p, true
	}
	if p, ok := m["*"]; ok {
		return p, true
	}
	return ModelPricing{}, false
}

func lookupInMapNoWildcard(m map[string]ModelPricing, mod string) (ModelPricing, bool) {
	if len(m) == 0 || mod == "" {
		return ModelPricing{}, false
	}
	if p, ok := m[mod]; ok {
		return p, true
	}
	bestLen := 0
	var best ModelPricing
	found := false
	for key, val := range m {
		if key == "*" {
			continue
		}
		if strings.HasPrefix(mod, key) && len(key) > bestLen {
			// Ensure boundary so e.g. "gpt-4" doesn't match "gpt-40" unexpectedly
			if len(mod) == len(key) || isModelBoundary(mod[len(key)]) {
				bestLen = len(key)
				best = val
				found = true
			}
		}
	}
	return best, found
}

func isModelBoundary(b byte) bool {
	return b == '-' || b == '_' || b == '.' || b == ':' || b == '@' || b == '/'
}

// SetModelPrice stores a user-edited price for (providerName, modelID) and persists pricing.json.
func (c *PricingCatalog) SetModelPrice(providerName, modelID string, p ModelPricing) error {
	if c == nil {
		return nil
	}
	prov := strings.ToLower(strings.TrimSpace(providerName))
	mod := normalizePricingModelID(modelID)
	if prov == "" || mod == "" {
		return fmt.Errorf("provider and model are required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.providers[prov] == nil {
		c.providers[prov] = make(map[string]ModelPricing)
	}
	c.providers[prov][mod] = p
	c.updatedAt = time.Now().UTC().Format("2006-01-02")
	return c.saveLocked()
}

// ResetToDefaults restores the embedded premade default_pricing.json and writes it to disk.
func (c *PricingCatalog) ResetToDefaults() error {
	if c == nil {
		return nil
	}
	c.loadBytes(defaultPricingJSON, true)
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.saveLocked()
}

// UpdatedAt returns the last update date of the catalog.
func (c *PricingCatalog) UpdatedAt() string {
	if c == nil {
		return ""
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.updatedAt
}

func mapExternalProviderName(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "openai":
		return "openai"
	case "anthropic":
		return "anthropic"
	case "google", "google-ai-studio", "gemini":
		return "google"
	case "alibaba", "alibaba-cn", "dashscope", "qwen":
		return "qwencloud-payg"
	case "mistral", "mistralai":
		return "mistral"
	case "zhipuai", "zhipu", "zai", "z-ai":
		return "zai"
	case "openrouter":
		return "openrouter"
	default:
		return ""
	}
}

const livePricingCatalogURL = "https://models.dev/api.json"

// SyncLive fetches up-to-date pricing from models.dev (HTTPS-only, SSRF-safe) and merges it into pricing.json.
func (c *PricingCatalog) SyncLive(ctx context.Context) (int, error) {
	if c == nil {
		return 0, fmt.Errorf("pricing catalog not initialized")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, livePricingCatalogURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	client := newSafeHTTPClient(false)
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("failed to fetch live pricing catalog: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("live pricing catalog returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return 0, err
	}

	var parsed map[string]struct {
		Models map[string]struct {
			ID   string `json:"id"`
			Cost *struct {
				Input     float64 `json:"input"`
				Output    float64 `json:"output"`
				CacheRead float64 `json:"cache_read"`
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, fmt.Errorf("invalid live pricing JSON: %w", err)
	}

	updated := 0
	c.mu.Lock()
	for extProv, pData := range parsed {
		mapped := mapExternalProviderName(extProv)
		if mapped == "" {
			continue
		}
		if c.providers[mapped] == nil {
			c.providers[mapped] = make(map[string]ModelPricing)
		}
		for mKey, mData := range pData.Models {
			if mData.Cost == nil {
				continue
			}
			if mData.Cost.Input < 0 || mData.Cost.Output < 0 {
				continue
			}
			id := normalizePricingModelID(mData.ID)
			if id == "" {
				id = normalizePricingModelID(mKey)
			}
			if id == "" {
				continue
			}
			c.providers[mapped][id] = ModelPricing{
				InputPer1M:       mData.Cost.Input,
				OutputPer1M:      mData.Cost.Output,
				CachedInputPer1M: mData.Cost.CacheRead,
			}
			updated++
		}
	}
	c.updatedAt = time.Now().UTC().Format("2006-01-02")
	saveErr := c.saveLocked()
	c.mu.Unlock()
	if saveErr != nil {
		return updated, saveErr
	}
	return updated, nil
}
