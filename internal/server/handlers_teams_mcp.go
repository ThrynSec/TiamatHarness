package server

import (
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/team"
)

var validMCPServerName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}$`)

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeJSON(w, http.StatusOK, map[string]any{"servers": []any{}, "user_permissions": map[string]bool{}})
		return
	}
	u, _ := currentUser(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"servers":          s.mcp.ListServers(),
		"user_permissions": s.effectiveUserMCPPermissions(u.ID, u.Role),
	})
}

func (s *Server) handleUpsertMCPServer(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "mcp manager not initialized")
		return
	}
	var body struct {
		Name             string            `json:"name"`
		Transport        string            `json:"transport"`
		Command          string            `json:"command"`
		Args             []string          `json:"args"`
		Env              map[string]string `json:"env"`
		URL              string            `json:"url"`
		Headers          map[string]string `json:"headers"`
		RequiresApproval []string          `json:"requires_approval"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	name := strings.TrimSpace(body.Name)
	if !validMCPServerName.MatchString(name) {
		writeError(w, http.StatusBadRequest, "server name must use letters, digits, hyphens, or underscores (max 48 chars)")
		return
	}
	tr := strings.ToLower(strings.TrimSpace(body.Transport))
	if tr == "" {
		tr = "stdio"
	}
	cfg := config.MCPServerConfig{
		Transport:        tr,
		RequiresApproval: body.RequiresApproval,
	}
	switch tr {
	case "stdio":
		cmd := strings.TrimSpace(body.Command)
		if cmd == "" {
			writeError(w, http.StatusBadRequest, "command is required for stdio transport")
			return
		}
		cfg.Command = cmd
		cfg.Args = body.Args
		cfg.Env = body.Env
	case "http", "streamable_http", "sse":
		rawURL := strings.TrimSpace(body.URL)
		u, err := url.Parse(rawURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			writeError(w, http.StatusBadRequest, "a valid http:// or https:// URL is required for "+tr+" transport")
			return
		}
		cfg.URL = rawURL
		cfg.Headers = body.Headers
	default:
		writeError(w, http.StatusBadRequest, "unsupported transport (expected stdio, http, or sse)")
		return
	}

	if s.cfg.MCPServers == nil {
		s.cfg.MCPServers = make(map[string]config.MCPServerConfig)
	}
	s.cfg.MCPServers[name] = cfg
	if err := config.Save(s.cfg); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save config: "+err.Error())
		return
	}

	connectErr := s.mcp.AddServer(r.Context(), name, cfg)
	resp := map[string]any{
		"servers": s.mcp.ListServers(),
	}
	if connectErr != nil {
		resp["warning"] = connectErr.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleReconnectMCPServer(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "mcp manager not initialized")
		return
	}
	name := chi.URLParam(r, "name")
	err := s.mcp.ReconnectServer(r.Context(), name)
	resp := map[string]any{
		"servers": s.mcp.ListServers(),
	}
	if err != nil {
		resp["warning"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDeleteMCPServer(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "mcp manager not initialized")
		return
	}
	name := chi.URLParam(r, "name")
	if s.cfg.MCPServers != nil {
		prev, existed := s.cfg.MCPServers[name]
		if existed {
			delete(s.cfg.MCPServers, name)
			if err := config.Save(s.cfg); err != nil {
				s.cfg.MCPServers[name] = prev
				writeError(w, http.StatusInternalServerError, "failed to persist MCP server deletion: "+err.Error())
				return
			}
		}
	}
	s.mcp.RemoveServer(name)
	writeJSON(w, http.StatusOK, map[string]any{"servers": s.mcp.ListServers()})
}

func (s *Server) handleListMCPTools(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeJSON(w, http.StatusOK, map[string]any{"tools": []any{}})
		return
	}
	botID := r.URL.Query().Get("bot_id")
	ctx := r.Context()
	if u, ok := currentUser(ctx); ok {
		ctx = mcp.WithUserContext(ctx, u.ID, u.Role)
	}
	tools := s.mcp.ListToolsForContext(ctx, botID)
	if tools == nil {
		tools = []provider.ToolDefinition{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tools": tools})
}

func (s *Server) handleResolveApproval(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeError(w, http.StatusServiceUnavailable, "mcp manager not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	// V-07: Verify caller owns the session associated with this pending HITL approval.
	sessID, ok := s.mcp.GetPendingApprovalSession(id)
	if !ok {
		writeError(w, http.StatusNotFound, "approval not found or already resolved")
		return
	}
	sess, err := s.store.GetSession(r.Context(), sessID)
	caller, hasUser := currentUser(r.Context())
	if err != nil || !hasUser || !s.canManageSession(caller, sess) {
		writeError(w, http.StatusForbidden, "access denied to approval")
		return
	}
	var body struct {
		Approved bool `json:"approved"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.mcp.ResolveApproval(id, body.Approved); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	s.publishOfficeEvent("approval_resolved", map[string]any{
		"approval_id": id,
		"session_id":  sessID,
		"approved":    body.Approved,
	})
	writeJSON(w, http.StatusOK, map[string]any{"approval_id": id, "approved": body.Approved})
}

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		writeJSON(w, http.StatusOK, map[string]any{"teams": []any{}})
		return
	}
	u, _ := currentUser(r.Context())
	all := s.teams.List()
	visible := make([]team.TeamConfig, 0, len(all))
	for _, t := range all {
		if s.canAccessTeam(u, t) {
			visible = append(visible, t)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"teams": visible})
}

func (s *Server) handleUpsertTeam(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		writeError(w, http.StatusServiceUnavailable, "team engine not initialized")
		return
	}
	u, hasU := currentUser(r.Context())
	if !hasU {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var cfg team.TeamConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if existing, ok := s.teams.Get(cfg.ID); ok {
		if !s.canManageTeam(u, existing) {
			writeError(w, http.StatusForbidden, "only the team owner or an authorized admin can modify this team")
			return
		}
		cfg.OwnerID = existing.OwnerID
	} else {
		if !isAdminRole(u.Role) || cfg.OwnerID == "" {
			cfg.OwnerID = u.ID
		}
	}
	saved, err := s.teams.Upsert(cfg)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if s.teams == nil {
		writeError(w, http.StatusServiceUnavailable, "team engine not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	existing, ok := s.teams.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "team not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageTeam(u, existing) {
		writeError(w, http.StatusForbidden, "only the team owner or an authorized admin can delete this team")
		return
	}
	if err := s.teams.Delete(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListScratchpad(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	entries, err := s.store.ListScratchpad(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if entries == nil {
		entries = []store.ScratchpadEntry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (s *Server) handleCostLedger(w http.ResponseWriter, r *http.Request) {
	if s.harness == nil {
		writeJSON(w, http.StatusOK, map[string]any{"rows": []any{}})
		return
	}
	rows, err := s.harness.CostLedger(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rows == nil {
		rows = []harness.LedgerRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rows": rows})
}

func (s *Server) handleForkSession(w http.ResponseWriter, r *http.Request) {
	if s.harness == nil {
		writeError(w, http.StatusServiceUnavailable, "harness not initialized")
		return
	}
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	u, ok := currentUser(r.Context())
	if !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	var body struct {
		UpToMessageID string `json:"up_to_message_id"`
		Title         string `json:"title"`
	}
	if r.Body != nil && r.ContentLength != 0 {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	forked, err := s.harness.ForkSession(r.Context(), id, body.UpToMessageID, body.Title, u.ID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, forked)
}

func (s *Server) handleConsolidateMemory(w http.ResponseWriter, r *http.Request) {
	if s.harness == nil || s.bots == nil {
		writeError(w, http.StatusServiceUnavailable, "harness not initialized")
		return
	}
	botID := chi.URLParam(r, "id")
	rt, ok := s.bots.Get(botID)
	if !ok {
		writeError(w, http.StatusNotFound, "bot not found")
		return
	}
	if u, hasU := currentUser(r.Context()); !hasU || !s.canManageBot(u, rt.Snapshot()) {
		writeError(w, http.StatusForbidden, "access denied")
		return
	}
	archived, err := s.harness.ConsolidateMemory(r.Context(), botID, 50)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bot_id": botID, "archived_count": archived})
}
