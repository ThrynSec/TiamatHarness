package provider

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"tiamat-harness/internal/config"
)

// Registry manages named LLM provider clients built from config.yaml.
type Registry struct {
	mu      sync.RWMutex
	clients map[string]Client
	configs map[string]config.ProviderConfig
	pricing *PricingCatalog
	defProv string
	defMod  string
}

func NewRegistry(cfg *config.Config) (*Registry, error) {
	pricingPath := ""
	if cfg != nil && cfg.HomeDir != "" {
		pricingPath = filepath.Join(cfg.HomeDir, "pricing.json")
	}
	r := &Registry{
		clients: make(map[string]Client),
		configs: make(map[string]config.ProviderConfig),
		pricing: LoadPricingCatalog(pricingPath),
		defProv: cfg.Defaults.Provider,
		defMod:  cfg.Defaults.Model,
	}
	for _, pc := range cfg.Providers {
		if err := r.Register(pc); err != nil {
			return nil, err
		}
	}
	return r, nil
}

// Pricing exposes the live editable pricing catalog.
func (r *Registry) Pricing() *PricingCatalog {
	return r.pricing
}

// ApplyCatalogPricing fills in missing model prices from the pricing catalog while preserving
// any live API-supplied prices (e.g. OpenRouter) or user-customized overrides.
func (r *Registry) ApplyCatalogPricing(providerName string, models []config.ModelConfig, existing []config.ModelConfig) []config.ModelConfig {
	prevByID := make(map[string]config.ModelConfig, len(existing))
	for _, em := range existing {
		prevByID[em.ID] = em
	}
	out := make([]config.ModelConfig, len(models))
	for i, m := range models {
		if prev, ok := prevByID[m.ID]; ok && prev.CustomPrice {
			m.InputCostPer1M = prev.InputCostPer1M
			m.OutputCostPer1M = prev.OutputCostPer1M
			m.CachedInputCostPer1M = prev.CachedInputCostPer1M
			m.CustomPrice = true
		} else if m.InputCostPer1M == 0 && m.OutputCostPer1M == 0 && r.pricing != nil {
			if p, ok := r.pricing.Lookup(providerName, m.ID); ok {
				m.InputCostPer1M = p.InputPer1M
				m.OutputCostPer1M = p.OutputPer1M
				m.CachedInputCostPer1M = p.CachedInputPer1M
			}
		}
		out[i] = m
	}
	return out
}

// ResolveModelPricing returns the effective USD/1M token rates for (providerName, modelID).
func (r *Registry) ResolveModelPricing(providerName, modelID string) (ModelPricing, bool) {
	r.mu.RLock()
	pc, ok := r.configs[providerName]
	r.mu.RUnlock()
	if ok {
		for _, m := range pc.Models {
			if m.ID == modelID && (m.CustomPrice || m.InputCostPer1M > 0 || m.OutputCostPer1M > 0) {
				return ModelPricing{
					InputPer1M:       m.InputCostPer1M,
					OutputPer1M:      m.OutputCostPer1M,
					CachedInputPer1M: m.CachedInputCostPer1M,
				}, true
			}
		}
	}
	if r.pricing != nil {
		return r.pricing.Lookup(providerName, modelID)
	}
	return ModelPricing{}, false
}

func (r *Registry) Register(pc config.ProviderConfig) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var client Client
	switch strings.ToLower(pc.Protocol) {
	case "openai", "":
		client = NewOpenAIClient(pc.BaseURL, pc.ResolveAPIKey(), pc.CustomHeaders)
	case "anthropic":
		client = NewAnthropicClient(pc.BaseURL, pc.ResolveAPIKey(), pc.CustomHeaders)
	default:
		return fmt.Errorf("unsupported provider protocol %q for %q", pc.Protocol, pc.Name)
	}
	r.clients[pc.Name] = client
	r.configs[pc.Name] = pc
	return nil
}

func (r *Registry) SetDefaults(providerName, modelID string) {
	r.mu.Lock()
	r.defProv = providerName
	r.defMod = modelID
	r.mu.Unlock()
}

// Resolve returns the Client, effective provider name, and effective model ID.
// It rejects unconfigured providers and models not in the provider's detected model list.
func (r *Registry) Resolve(providerName, modelID string) (Client, string, string, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if providerName == "" {
		providerName = r.defProv
	}
	if modelID == "" {
		modelID = r.defMod
	}
	if providerName == "" || modelID == "" {
		return nil, "", "", fmt.Errorf("no configured model selected — configure a provider in Settings first")
	}
	client, ok := r.clients[providerName]
	if !ok {
		return nil, "", "", fmt.Errorf("provider %q not configured", providerName)
	}
	pc := r.configs[providerName]
	if len(pc.Models) > 0 {
		found := false
		for _, m := range pc.Models {
			if m.ID == modelID {
				found = true
				break
			}
		}
		if !found {
			return nil, "", "", fmt.Errorf("model %q is not in configured models for provider %q", modelID, providerName)
		}
	}
	return client, providerName, modelID, nil
}

// EstimateCost calculates estimated USD cost using model pricing (user overrides, live API pricing,
// or ~/.tiamat/pricing.json catalog), accounting for discounted cached input tokens.
func (r *Registry) EstimateCost(providerName, modelID string, u *Usage) float64 {
	if u == nil {
		return 0
	}
	p, ok := r.ResolveModelPricing(providerName, modelID)
	if !ok {
		return 0
	}
	cached := u.CachedTokens
	if cached < 0 {
		cached = 0
	}
	if cached > u.PromptTokens {
		cached = u.PromptTokens
	}
	uncachedPrompt := u.PromptTokens - cached
	cachedRate := p.CachedInputPer1M
	if cached > 0 && cachedRate == 0 && p.InputPer1M > 0 {
		cachedRate = p.InputPer1M * 0.25
	}
	inCost := float64(uncachedPrompt) / 1_000_000.0 * p.InputPer1M
	cachedCost := float64(cached) / 1_000_000.0 * cachedRate
	outCost := float64(u.CompletionTokens) / 1_000_000.0 * p.OutputPer1M
	return inCost + cachedCost + outCost
}
