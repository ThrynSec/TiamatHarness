package provider

import (
	"fmt"
	"strings"
	"sync"

	"tiamat-harness/internal/config"
)

// Registry manages named LLM provider clients built from config.yaml.
type Registry struct {
	mu      sync.RWMutex
	clients map[string]Client
	configs map[string]config.ProviderConfig
	defProv string
	defMod  string
}

func NewRegistry(cfg *config.Config) (*Registry, error) {
	r := &Registry{
		clients: make(map[string]Client),
		configs: make(map[string]config.ProviderConfig),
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

// EstimateCost calculates estimated USD cost using model pricing in config.yaml.
func (r *Registry) EstimateCost(providerName, modelID string, u *Usage) float64 {
	if u == nil {
		return 0
	}
	r.mu.RLock()
	pc, ok := r.configs[providerName]
	r.mu.RUnlock()
	if !ok {
		return 0
	}
	for _, m := range pc.Models {
		if m.ID == modelID {
			inCost := float64(u.PromptTokens) / 1_000_000.0 * m.InputCostPer1M
			outCost := float64(u.CompletionTokens) / 1_000_000.0 * m.OutputCostPer1M
			return inCost + outCost
		}
	}
	return 0
}
