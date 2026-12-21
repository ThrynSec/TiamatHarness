package server

import (
	"encoding/json"
	"fmt"
	"github.com/go-chi/chi/v5"
	"gopkg.in/yaml.v3"
	"net/http"
	"strings"
	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/store"
)

func (s *Server) handleListBots(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeJSON(w, http.StatusOK, map[string]any{"bots": []any{}})
		return
	}
	u, _ := currentUser(r.Context())
	all := s.bots.List()
	visible := make([]bot.BotSnapshot, 0, len(all))
	for _, b := range all {
		if s.canAccessBot(u, b) {
			visible = append(visible, b)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"bots": visible})
}

func (s *Server) handleCreateBot(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager not initialized")
		return
	}
	caller, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var in bot.CreateBotInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	// V-06: Always assign owner to the authenticated caller (non-admins cannot spoof owner_id).
	if !isAdminRole(caller.Role) || in.OwnerID == "" {
		in.OwnerID = caller.ID
	}
	rt, err := s.bots.CreateBot(in)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, rt.Snapshot())
}

func (s *Server) handleGetBot(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	snap := rt.Snapshot()
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessBot(u, snap) {
		writeError(w, http.StatusForbidden, "access denied to private bot")
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleUpdateBotSwarmModels(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager unavailable")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	u, _ := currentUser(r.Context())
	if !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "only the bot owner or admin can update swarm models")
		return
	}
	var body struct {
		SwarmAllowedModels []string `json:"swarm_allowed_models"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	seen := make(map[string]bool)
	var clean []string
	for _, raw := range body.SwarmAllowedModels {
		m := strings.TrimSpace(raw)
		if m == "" || !strings.Contains(m, "/") || seen[m] {
			continue
		}
		seen[m] = true
		clean = append(clean, m)
	}
	cfg := rt.Snapshot().Config
	cfg.SwarmAllowedModels = clean
	yamlBytes, err := yaml.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updatedRT, err := s.bots.UpdateFile(id, "bot.yaml", string(yamlBytes))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updatedRT.Snapshot())
}

func (s *Server) handleUpdateBotSettings(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager unavailable")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	u, _ := currentUser(r.Context())
	if !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "only the bot owner or superadmin can update bot settings")
		return
	}
	var body struct {
		Name       *string              `json:"name"`
		Avatar     *config.AvatarConfig `json:"avatar"`
		Visibility *string              `json:"visibility"`
		SharedWith *[]string            `json:"shared_with"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	cfg := rt.Snapshot().Config
	if body.Name != nil {
		trimmed := strings.TrimSpace(*body.Name)
		if trimmed != "" {
			cfg.Name = trimmed
		}
	}
	if body.Avatar != nil {
		cfg.Avatar = *body.Avatar
	}
	if body.Visibility != nil {
		v := strings.ToLower(strings.TrimSpace(*body.Visibility))
		if v != "private" && v != "public" && v != "shared" {
			writeError(w, http.StatusBadRequest, "visibility must be private, public, or shared")
			return
		}
		cfg.Visibility = v
	}
	if body.SharedWith != nil {
		seen := make(map[string]bool)
		var clean []string
		for _, uid := range *body.SharedWith {
			uid = strings.TrimSpace(uid)
			if uid != "" && !seen[uid] {
				seen[uid] = true
				clean = append(clean, uid)
			}
		}
		cfg.SharedWith = clean
	}
	yamlBytes, err := yaml.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updatedRT, err := s.bots.UpdateFile(id, "bot.yaml", string(yamlBytes))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updatedRT.Snapshot())
}

func (s *Server) handleUpdateBotMCPAllowlist(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager unavailable")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	u, _ := currentUser(r.Context())
	if !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "only the bot owner or superadmin can update MCP access")
		return
	}
	var body struct {
		MCPAllowlist []string `json:"mcp_allowlist"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	seen := make(map[string]bool)
	var clean []string
	for _, raw := range body.MCPAllowlist {
		entry := strings.TrimSpace(raw)
		if entry == "" || seen[entry] {
			continue
		}
		seen[entry] = true
		clean = append(clean, entry)
	}
	cfg := rt.Snapshot().Config
	cfg.MCPAllowlist = clean
	yamlBytes, err := yaml.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updatedRT, err := s.bots.UpdateFile(id, "bot.yaml", string(yamlBytes))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, updatedRT.Snapshot())
}

func (s *Server) handleOpenBotMetaSession(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager not initialized")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	botID := chi.URLParam(r, "id")
	rt, exists := s.bots.Get(botID)
	if !exists {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	snap := rt.Snapshot()
	if !s.canAccessBot(u, snap) {
		writeError(w, http.StatusForbidden, "access denied to private bot")
		return
	}

	extID := fmt.Sprintf("meta:bot:%s:%s", u.ID, botID)
	if existing, err := s.store.GetSessionByExternalID(r.Context(), extID); err == nil {
		writeJSON(w, http.StatusOK, existing)
		return
	}
	created, err := s.store.CreateSession(r.Context(), store.Session{
		Kind:       "meta_bot",
		BotID:      botID,
		UserID:     u.ID,
		ExternalID: extID,
		Title:      snap.Config.Name + " — Meta Session",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleOpenTeamMetaSession(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		writeError(w, http.StatusServiceUnavailable, "team engine not initialized")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	teamID := chi.URLParam(r, "id")
	tcfg, exists := s.teams.Get(teamID)
	if !exists {
		writeError(w, http.StatusNotFound, "team not found")
		return
	}
	if !s.canAccessTeam(u, tcfg) {
		writeError(w, http.StatusForbidden, "access denied to private team")
		return
	}

	extID := fmt.Sprintf("meta:team:%s:%s", u.ID, teamID)
	if existing, err := s.store.GetSessionByExternalID(r.Context(), extID); err == nil {
		writeJSON(w, http.StatusOK, existing)
		return
	}
	created, err := s.store.CreateSession(r.Context(), store.Session{
		Kind:       "meta_team",
		TeamID:     teamID,
		UserID:     u.ID,
		ExternalID: extID,
		Title:      tcfg.Name + " — Meta Session",
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateBotFile(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	existing, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageBot(u, existing.Snapshot()) {
		writeError(w, http.StatusForbidden, "only the bot owner or an authorized admin can modify this bot")
		return
	}
	filename := chi.URLParam(r, "filename")
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	rt, err := s.bots.UpdateFile(id, filename, body.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rt.Snapshot())
}

func (s *Server) handleDeleteBot(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "bot manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	existing, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageBot(u, existing.Snapshot()) {
		writeError(w, http.StatusForbidden, "only the bot owner or an authorized admin can delete this bot")
		return
	}
	if s.discord != nil {
		_ = s.discord.DisconnectBot(id)
	}
	if err := s.bots.DeleteBot(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleGetBotDiscord(w http.ResponseWriter, r *http.Request) {
	if s.discord == nil || s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "discord manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "access denied")
		return
	}
	st, err := s.discord.Status(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleUpdateBotDiscord(w http.ResponseWriter, r *http.Request) {
	if s.bots == nil || s.discord == nil {
		writeError(w, http.StatusServiceUnavailable, "discord manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "access denied")
		return
	}

	var body struct {
		Enabled              bool     `json:"enabled"`
		Token                string   `json:"token"`
		ClearToken           bool     `json:"clear_token"`
		AdminUserIDs         []string `json:"admin_user_ids"`
		ChannelIDs           []string `json:"channel_ids"`
		DebounceMs           int      `json:"debounce_ms"`
		JitterMinutes        int      `json:"jitter_minutes"`
		MaxUnsolicitedPerDay int      `json:"max_unsolicited_per_day"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	cfg := rt.Snapshot().Config
	cfg.Discord.Enabled = body.Enabled
	if body.ClearToken {
		cfg.Discord.Token = ""
		cfg.Discord.Enabled = false
	} else if strings.TrimSpace(body.Token) != "" {
		cfg.Discord.Token = strings.TrimSpace(body.Token)
	}
	if body.AdminUserIDs != nil {
		cfg.Discord.AdminUserIDs = body.AdminUserIDs
	}
	if body.ChannelIDs != nil {
		cfg.Discord.ChannelIDs = body.ChannelIDs
	}
	if body.DebounceMs > 0 {
		cfg.Discord.DebounceMs = body.DebounceMs
	}
	if body.JitterMinutes >= 0 {
		cfg.Discord.JitterMinutes = body.JitterMinutes
	}
	if body.MaxUnsolicitedPerDay > 0 {
		cfg.Discord.MaxUnsolicitedPerDay = body.MaxUnsolicitedPerDay
	}

	yamlBytes, err := yaml.Marshal(cfg)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if _, err := s.bots.UpdateFile(id, "bot.yaml", string(yamlBytes)); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if cfg.Discord.Enabled {
		if err := s.discord.ConnectBot(id); err != nil {
			st, _ := s.discord.Status(id)
			writeJSON(w, http.StatusBadGateway, map[string]any{
				"error":  err.Error(),
				"status": st,
			})
			return
		}
	} else {
		_ = s.discord.DisconnectBot(id)
	}

	st, _ := s.discord.Status(id)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleMuteBotDiscord(w http.ResponseWriter, r *http.Request) {
	if s.discord == nil || s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "discord manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "access denied")
		return
	}
	var body struct {
		Muted bool `json:"muted"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	s.discord.SetMuted(id, body.Muted)
	st, err := s.discord.Status(id)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}
