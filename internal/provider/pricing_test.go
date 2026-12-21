package provider

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"tiamat-harness/internal/config"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestPricingCatalogSeedLookupOverrideAndEstimateCost(t *testing.T) {
	dir := t.TempDir()
	pricingPath := filepath.Join(dir, "pricing.json")

	cat := LoadPricingCatalog(pricingPath)
	if _, err := os.Stat(pricingPath); err != nil {
		t.Fatalf("expected premade pricing.json to be seeded at %s: %v", pricingPath, err)
	}

	// Exact, prefix, Google models/ prefix, wildcard, and OpenRouter vendor/model lookups
	if p, ok := cat.Lookup("openai", "gpt-4o-2024-11-20"); !ok || !almostEqual(p.InputPer1M, 2.5) || !almostEqual(p.OutputPer1M, 10.0) {
		t.Fatalf("unexpected openai gpt-4o lookup: %+v ok=%v", p, ok)
	}
	if p, ok := cat.Lookup("anthropic", "claude-sonnet-4-20250514"); !ok || !almostEqual(p.InputPer1M, 3.0) || !almostEqual(p.CachedInputPer1M, 0.3) {
		t.Fatalf("unexpected anthropic lookup: %+v ok=%v", p, ok)
	}
	if p, ok := cat.Lookup("google", "models/gemini-2.5-flash"); !ok || !almostEqual(p.InputPer1M, 0.3) {
		t.Fatalf("unexpected google lookup: %+v ok=%v", p, ok)
	}
	if p, ok := cat.Lookup("qwencloud-token", "qwen3-max"); !ok || p.InputPer1M != 0 || p.OutputPer1M != 0 {
		t.Fatalf("expected qwencloud-token wildcard $0, got %+v ok=%v", p, ok)
	}
	if p, ok := cat.Lookup("openrouter", "anthropic/claude-sonnet-4"); !ok || !almostEqual(p.InputPer1M, 3.0) {
		t.Fatalf("expected openrouter cross-vendor fallback, got %+v ok=%v", p, ok)
	}

	// Cached-token discounted cost calculation
	cfg := config.DefaultConfig(dir)
	reg, err := NewRegistry(cfg)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	// 1M prompt (500k cached + 500k uncached) + 100k output on claude-sonnet-4 ($3/$0.30/$15)
	// = 0.5*3.0 + 0.5*0.3 + 0.1*15.0 = 1.5 + 0.15 + 1.5 = $3.15
	cost := reg.EstimateCost("anthropic", "claude-sonnet-4-20250514", &Usage{
		PromptTokens:     1_000_000,
		CachedTokens:     500_000,
		CompletionTokens: 100_000,
	})
	if !almostEqual(cost, 3.15) {
		t.Fatalf("expected cached-aware cost $3.15, got $%.6f", cost)
	}

	// Custom price persistence across reload + ResetToDefaults
	if err := cat.SetModelPrice("other", "my-custom-llm", ModelPricing{InputPer1M: 1.5, OutputPer1M: 4.5, CachedInputPer1M: 0.2}); err != nil {
		t.Fatalf("SetModelPrice: %v", err)
	}
	reloaded := LoadPricingCatalog(pricingPath)
	if p, ok := reloaded.Lookup("other", "my-custom-llm"); !ok || !almostEqual(p.InputPer1M, 1.5) || !almostEqual(p.OutputPer1M, 4.5) {
		t.Fatalf("expected persisted custom price, got %+v ok=%v", p, ok)
	}
	if err := reloaded.ResetToDefaults(); err != nil {
		t.Fatalf("ResetToDefaults: %v", err)
	}
	if _, ok := reloaded.Lookup("other", "my-custom-llm"); ok {
		t.Fatalf("expected custom model price to be cleared after ResetToDefaults")
	}
}

func TestDetectModelsParsesLiveOpenRouterPricing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{
					"id": "vendor/smart-1",
					"name": "Smart 1",
					"context_length": 200000,
					"pricing": {
						"prompt": "0.0000025",
						"completion": "0.00001",
						"input_cache_read": "0.0000005"
					}
				}
			]
		}`))
	}))
	defer srv.Close()

	models, err := DetectModels(context.Background(), config.ProviderConfig{
		Name:     "local",
		Protocol: "openai",
		BaseURL:  srv.URL,
	})
	if err != nil {
		t.Fatalf("DetectModels: %v", err)
	}
	if len(models) != 1 {
		t.Fatalf("expected 1 model, got %d", len(models))
	}
	if !almostEqual(models[0].InputCostPer1M, 2.5) || !almostEqual(models[0].OutputCostPer1M, 10.0) || !almostEqual(models[0].CachedInputCostPer1M, 0.5) {
		t.Fatalf("expected parsed OpenRouter pricing 2.5/10/0.5, got %+v", models[0])
	}
}
