package server

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"net/http"
	"strings"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
)

type providerDTO struct {
	Name        string               `json:"name"`
	DisplayName string               `json:"display_name"`
	Protocol    string               `json:"protocol"`
	BaseURL     string               `json:"base_url"`
	APIKeyEnv   string               `json:"api_key_env,omitempty"`
	NeedsAPIKey bool                 `json:"needs_api_key"`
	HasKey      bool                 `json:"has_key"`
	Enabled     bool                 `json:"enabled"`
	Configured  bool                 `json:"configured"`
	Models      []config.ModelConfig `json:"models"`
}

func (s *Server) toProviderDTOs(list []config.ProviderConfig) []providerDTO {
	out := make([]providerDTO, 0, len(list))
	for _, p := range list {
		disp := p.DisplayName
		if disp == "" {
			disp = p.Name
		}
		models := make([]config.ModelConfig, len(p.Models))
		for i, m := range p.Models {
			if !m.CustomPrice && m.InputCostPer1M == 0 && m.OutputCostPer1M == 0 && s.providers != nil && s.providers.Pricing() != nil {
				if pr, ok := s.providers.Pricing().Lookup(p.Name, m.ID); ok {
					m.InputCostPer1M = pr.InputPer1M
					m.OutputCostPer1M = pr.OutputPer1M
					m.CachedInputCostPer1M = pr.CachedInputPer1M
				}
			}
			models[i] = m
		}
		out = append(out, providerDTO{
			Name:        p.Name,
			DisplayName: disp,
			Protocol:    p.Protocol,
			BaseURL:     p.BaseURL,
			APIKeyEnv:   p.APIKeyEnv,
			NeedsAPIKey: p.NeedsAPIKey(),
			HasKey:      p.ResolveAPIKey() != "",
			Enabled:     p.Enabled,
			Configured:  p.IsConfigured(),
			Models:      models,
		})
	}
	return out
}

func (s *Server) handleGetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"defaults":  s.cfg.Defaults,
		"providers": s.toProviderDTOs(s.cfg.Providers),
	})
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	updatedAt := ""
	if s.providers != nil && s.providers.Pricing() != nil {
		updatedAt = s.providers.Pricing().UpdatedAt()
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":          s.toProviderDTOs(s.cfg.Providers),
		"defaults":           s.cfg.Defaults,
		"pricing_updated_at": updatedAt,
	})
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	pc, ok := s.cfg.FindProvider(name)
	if !ok {
		writeError(w, http.StatusNotFound, "provider not found")
		return
	}

	var body struct {
		APIKey   string `json:"api_key"`
		BaseURL  string `json:"base_url"`
		Protocol string `json:"protocol"`
		ClearKey bool   `json:"clear_key"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if pc.Name == "other" && body.Protocol != "" {
		proto := strings.ToLower(strings.TrimSpace(body.Protocol))
		if proto != "openai" && proto != "anthropic" {
			writeError(w, http.StatusBadRequest, "protocol must be openai or anthropic")
			return
		}
		pc.Protocol = proto
	}

	newBase := strings.TrimSpace(body.BaseURL)
	if newBase != "" && newBase != pc.BaseURL {
		if pc.Name != "local" && !strings.HasPrefix(strings.ToLower(newBase), "https://") {
			writeError(w, http.StatusBadRequest, "remote provider base_url must use https://")
			return
		}
		// V-03: Never forward an existing stored API key to a newly-supplied host.
		if !body.ClearKey && pc.BaseURL != "" && (pc.NeedsAPIKey() || pc.APIKey != "") && strings.TrimSpace(body.APIKey) == "" {
			writeError(w, http.StatusBadRequest, "api_key must be re-supplied when changing base_url")
			return
		}
		pc.BaseURL = newBase
	}
	if body.ClearKey {
		pc.APIKey = ""
		pc.Enabled = false
		pc.Models = nil
		s.cfg.UpsertProvider(pc)
		if s.cfg.Defaults.Provider == pc.Name {
			s.cfg.Defaults.Provider = ""
			s.cfg.Defaults.Model = ""
			s.providers.SetDefaults("", "")
		}
		_ = s.providers.Register(pc)
		_ = config.Save(s.cfg)
		writeJSON(w, http.StatusOK, map[string]any{
			"provider": s.toProviderDTOs([]config.ProviderConfig{pc})[0],
			"defaults": s.cfg.Defaults,
		})
		return
	}
	if strings.TrimSpace(body.APIKey) != "" {
		pc.APIKey = strings.TrimSpace(body.APIKey)
	}
	if body.Enabled != nil {
		pc.Enabled = *body.Enabled
	} else {
		pc.Enabled = true
	}

	models, err := provider.DetectModels(r.Context(), pc)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Model auto-detection failed: "+err.Error())
		return
	}
	pc.Models = s.providers.ApplyCatalogPricing(pc.Name, models, pc.Models)
	pc.Enabled = true
	s.cfg.UpsertProvider(pc)

	if err := s.providers.Register(pc); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Auto-select default model if none is currently configured.
	if s.cfg.Defaults.Provider == "" || s.cfg.Defaults.Model == "" {
		s.cfg.Defaults.Provider = pc.Name
		s.cfg.Defaults.Model = models[0].ID
		s.providers.SetDefaults(pc.Name, models[0].ID)
	}
	if err := config.Save(s.cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"provider": s.toProviderDTOs([]config.ProviderConfig{pc})[0],
		"defaults": s.cfg.Defaults,
	})
}

func (s *Server) handleDetectProviderModels(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	pc, ok := s.cfg.FindProvider(name)
	if !ok {
		writeError(w, http.StatusNotFound, "provider not found")
		return
	}
	models, err := provider.DetectModels(r.Context(), pc)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Model auto-detection failed: "+err.Error())
		return
	}
	pc.Models = s.providers.ApplyCatalogPricing(pc.Name, models, pc.Models)
	pc.Enabled = true
	s.cfg.UpsertProvider(pc)
	_ = s.providers.Register(pc)
	if s.cfg.Defaults.Provider == "" || s.cfg.Defaults.Model == "" {
		s.cfg.Defaults.Provider = pc.Name
		s.cfg.Defaults.Model = models[0].ID
		s.providers.SetDefaults(pc.Name, models[0].ID)
	}
	_ = config.Save(s.cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": s.toProviderDTOs([]config.ProviderConfig{pc})[0],
		"defaults": s.cfg.Defaults,
	})
}

func (s *Server) handleUpdateProviderModelPricing(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	pc, ok := s.cfg.FindProvider(name)
	if !ok {
		writeError(w, http.StatusNotFound, "provider not found")
		return
	}
	var body struct {
		ModelID              string  `json:"model_id"`
		InputCostPer1M       float64 `json:"input_cost_per_1m"`
		OutputCostPer1M      float64 `json:"output_cost_per_1m"`
		CachedInputCostPer1M float64 `json:"cached_input_cost_per_1m"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	modelID := strings.TrimSpace(body.ModelID)
	if modelID == "" {
		writeError(w, http.StatusBadRequest, "model_id is required")
		return
	}
	if body.InputCostPer1M < 0 || body.OutputCostPer1M < 0 || body.CachedInputCostPer1M < 0 {
		writeError(w, http.StatusBadRequest, "prices must be >= 0")
		return
	}
	found := false
	for i := range pc.Models {
		if pc.Models[i].ID == modelID {
			pc.Models[i].InputCostPer1M = body.InputCostPer1M
			pc.Models[i].OutputCostPer1M = body.OutputCostPer1M
			pc.Models[i].CachedInputCostPer1M = body.CachedInputCostPer1M
			pc.Models[i].CustomPrice = true
			found = true
			break
		}
	}
	if !found {
		writeError(w, http.StatusNotFound, "model not found for provider")
		return
	}
	s.cfg.UpsertProvider(pc)
	_ = s.providers.Register(pc)
	if s.providers.Pricing() != nil {
		_ = s.providers.Pricing().SetModelPrice(pc.Name, modelID, provider.ModelPricing{
			InputPer1M:       body.InputCostPer1M,
			OutputPer1M:      body.OutputCostPer1M,
			CachedInputPer1M: body.CachedInputCostPer1M,
		})
	}
	if err := config.Save(s.cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"provider": s.toProviderDTOs([]config.ProviderConfig{pc})[0],
	})
}

func (s *Server) handleSyncLivePricing(w http.ResponseWriter, r *http.Request) {
	if s.providers == nil || s.providers.Pricing() == nil {
		writeError(w, http.StatusServiceUnavailable, "pricing catalog unavailable")
		return
	}
	updated, err := s.providers.Pricing().SyncLive(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	for i := range s.cfg.Providers {
		pc := s.cfg.Providers[i]
		for j := range pc.Models {
			if pc.Models[j].CustomPrice {
				continue
			}
			if pr, ok := s.providers.Pricing().Lookup(pc.Name, pc.Models[j].ID); ok {
				pc.Models[j].InputCostPer1M = pr.InputPer1M
				pc.Models[j].OutputCostPer1M = pr.OutputPer1M
				pc.Models[j].CachedInputCostPer1M = pr.CachedInputPer1M
			}
		}
		s.cfg.Providers[i] = pc
		_ = s.providers.Register(pc)
	}
	_ = config.Save(s.cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"updated":            updated,
		"pricing_updated_at": s.providers.Pricing().UpdatedAt(),
		"providers":          s.toProviderDTOs(s.cfg.Providers),
	})
}

func (s *Server) handleResetPricing(w http.ResponseWriter, r *http.Request) {
	if s.providers == nil || s.providers.Pricing() == nil {
		writeError(w, http.StatusServiceUnavailable, "pricing catalog unavailable")
		return
	}
	if err := s.providers.Pricing().ResetToDefaults(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range s.cfg.Providers {
		pc := s.cfg.Providers[i]
		for j := range pc.Models {
			pc.Models[j].CustomPrice = false
			if pr, ok := s.providers.Pricing().Lookup(pc.Name, pc.Models[j].ID); ok {
				pc.Models[j].InputCostPer1M = pr.InputPer1M
				pc.Models[j].OutputCostPer1M = pr.OutputPer1M
				pc.Models[j].CachedInputCostPer1M = pr.CachedInputPer1M
			} else {
				pc.Models[j].InputCostPer1M = 0
				pc.Models[j].OutputCostPer1M = 0
				pc.Models[j].CachedInputCostPer1M = 0
			}
		}
		s.cfg.Providers[i] = pc
		_ = s.providers.Register(pc)
	}
	_ = config.Save(s.cfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"pricing_updated_at": s.providers.Pricing().UpdatedAt(),
		"providers":          s.toProviderDTOs(s.cfg.Providers),
	})
}

func (s *Server) handleUpdateDefaults(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Provider           string    `json:"provider"`
		Model              string    `json:"model"`
		Theme              string    `json:"theme"`
		AdminSeeAll        *bool     `json:"admin_see_all"`
		ExecutionMode      string    `json:"execution_mode"`
		ToolLimitEnabled   *bool     `json:"tool_limit_enabled"`
		MaxToolIterations  *int      `json:"max_tool_iterations"`
		SwarmAllowedModels *[]string `json:"swarm_allowed_models"`
		FavoriteModels     *[]string `json:"favorite_models"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Provider != "" || body.Model != "" {
		pc, ok := s.cfg.FindProvider(body.Provider)
		if !ok || !pc.IsConfigured() {
			writeError(w, http.StatusBadRequest, "selected provider is not configured")
			return
		}
		if _, found := s.cfg.FindModel(body.Provider, body.Model); !found {
			writeError(w, http.StatusBadRequest, "selected model is not in configured models for that provider")
			return
		}
		s.cfg.Defaults.Provider = body.Provider
		s.cfg.Defaults.Model = body.Model
		s.providers.SetDefaults(body.Provider, body.Model)
	}
	if body.Theme == "light" || body.Theme == "dark" {
		s.cfg.Defaults.Theme = body.Theme
	}
	if body.AdminSeeAll != nil {
		caller, _ := currentUser(r.Context())
		if !isAdminRole(caller.Role) {
			writeError(w, http.StatusForbidden, "admin privileges required")
			return
		}
		s.cfg.Defaults.AdminSeeAll = *body.AdminSeeAll
	}
	switch body.ExecutionMode {
	case mcp.ExecModePromptEach, mcp.ExecModeExternalOnly, mcp.ExecModeYOLO, mcp.ExecModeTeamLead:
		s.cfg.Defaults.ExecutionMode = body.ExecutionMode
	}
	if body.ToolLimitEnabled != nil {
		s.cfg.Defaults.ToolLimitEnabled = *body.ToolLimitEnabled
	}
	if body.MaxToolIterations != nil {
		v := *body.MaxToolIterations
		if v < 1 {
			v = 1
		}
		if v > 200 {
			v = 200
		}
		s.cfg.Defaults.MaxToolIterations = v
	}
	if body.SwarmAllowedModels != nil {
		seen := make(map[string]bool)
		var clean []string
		for _, raw := range *body.SwarmAllowedModels {
			m := strings.TrimSpace(raw)
			if m == "" || !strings.Contains(m, "/") || seen[m] {
				continue
			}
			seen[m] = true
			clean = append(clean, m)
		}
		s.cfg.Defaults.SwarmAllowedModels = clean
	}
	if body.FavoriteModels != nil {
		seen := make(map[string]bool)
		var clean []string
		for _, raw := range *body.FavoriteModels {
			m := strings.TrimSpace(raw)
			if m == "" || seen[m] {
				continue
			}
			seen[m] = true
			clean = append(clean, m)
		}
		s.cfg.Defaults.FavoriteModels = clean
	}
	if err := config.Save(s.cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"defaults": s.cfg.Defaults})
}
