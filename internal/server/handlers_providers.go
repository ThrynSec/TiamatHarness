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

func toProviderDTOs(list []config.ProviderConfig) []providerDTO {
	out := make([]providerDTO, 0, len(list))
	for _, p := range list {
		disp := p.DisplayName
		if disp == "" {
			disp = p.Name
		}
		models := p.Models
		if models == nil {
			models = []config.ModelConfig{}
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
		"providers": toProviderDTOs(s.cfg.Providers),
	})
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"providers": toProviderDTOs(s.cfg.Providers),
		"defaults":  s.cfg.Defaults,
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
		ClearKey bool   `json:"clear_key"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	newBase := strings.TrimSpace(body.BaseURL)
	if newBase != "" && newBase != pc.BaseURL {
		if pc.Name != "local" && !strings.HasPrefix(strings.ToLower(newBase), "https://") {
			writeError(w, http.StatusBadRequest, "remote provider base_url must use https://")
			return
		}
		// V-03: Never forward an existing stored API key to a newly-supplied host.
		if !body.ClearKey && pc.NeedsAPIKey() && strings.TrimSpace(body.APIKey) == "" {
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
			"provider": toProviderDTOs([]config.ProviderConfig{pc})[0],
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
	pc.Models = models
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
		"provider": toProviderDTOs([]config.ProviderConfig{pc})[0],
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
	pc.Models = models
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
		"provider": toProviderDTOs([]config.ProviderConfig{pc})[0],
		"defaults": s.cfg.Defaults,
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
