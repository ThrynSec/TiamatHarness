package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"gopkg.in/yaml.v3"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/channel/discord"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/team"
)

// Server wires the Chi HTTP router, SQLite store, provider registry, bots, MCP manager, and SSE hub.
type Server struct {
	cfg       *config.Config
	store     *store.Store
	providers *provider.Registry
	bots      *bot.Manager
	mcp       *mcp.Manager
	teams     *team.Engine
	harness   *harness.Harness
	discord          *discord.Manager
	hub              *Hub
	frontend         fs.FS
	authEnabled      bool
	desktopMu        sync.Mutex
	desktopToken     string
	desktopTokenUsed bool
	loginLimiter     *loginRateLimiter
	router           chi.Router
}

func New(cfg *config.Config, st *store.Store, prov *provider.Registry) *Server {
	s := &Server{
		cfg:          cfg,
		store:        st,
		providers:    prov,
		hub:          NewHub(),
		loginLimiter: newLoginRateLimiter(),
	}
	s.router = s.buildRouter()
	return s
}

func (s *Server) SetBots(bm *bot.Manager) {
	s.bots = bm
	if s.mcp != nil && bm != nil {
		s.mcp.SetBotAllowlistFunc(func(botID string) []string {
			if rt, ok := bm.Get(botID); ok {
				return rt.Snapshot().Config.MCPAllowlist
			}
			return nil
		})
	}
}

func (s *Server) SetMCP(mm *mcp.Manager) {
	s.mcp = mm
	if mm != nil {
		mm.SetDefaultExecutionModeFunc(func() string {
			return s.cfg.Defaults.ExecutionMode
		})
		mm.SetLeaderAuthorizer(func(ctx context.Context, sessionID, botID, toolName string, args json.RawMessage) (bool, bool, error) {
			if s.teams == nil || sessionID == "" {
				return false, false, nil
			}
			sess, err := s.store.GetSession(ctx, sessionID)
			if err != nil || sess.Kind != "team" || sess.TeamID == "" {
				return false, false, nil
			}
			approved, _, authErr := s.teams.AuthorizeToolCall(ctx, sess.TeamID, sessionID, botID, toolName, string(args))
			return approved, true, authErr
		})
		mm.SetOnApprovalRequired(func(req mcp.ApprovalRequest) {
			s.hub.Publish(req.SessionID, Event{
				Type: "approval_required",
				Data: map[string]any{
					"approval_id": req.ID,
					"tool_name":   req.ToolName,
					"args":        json.RawMessage(req.Args),
					"bot_id":      req.BotID,
				},
			})
		})
		if s.bots != nil {
			mm.SetBotAllowlistFunc(func(botID string) []string {
				if rt, ok := s.bots.Get(botID); ok {
					return rt.Snapshot().Config.MCPAllowlist
				}
				return nil
			})
		}
	}
}

func (s *Server) SetTeams(te *team.Engine) {
	s.teams = te
}

func (s *Server) SetHarness(h *harness.Harness) {
	s.harness = h
}

func (s *Server) SetDiscord(dm *discord.Manager) {
	s.discord = dm
}

func (s *Server) SetFrontend(dist fs.FS) {
	s.frontend = dist
	s.router = s.buildRouter()
}

func (s *Server) Router() http.Handler {
	return s.router
}

func (s *Server) Hub() *Hub {
	return s.hub
}

// RunHeadlessTurn creates a headless session (e.g. for cron heartbeats) and executes one full agentic turn.
func (s *Server) RunHeadlessTurn(ctx context.Context, botID, kind, title, prompt string) (store.Session, error) {
	if kind == "" {
		kind = "heartbeat"
	}
	if title == "" {
		title = "Heartbeat"
	}
	sess, err := s.store.CreateSession(ctx, store.Session{
		Kind:  kind,
		BotID: botID,
		Title: title,
	})
	if err != nil {
		return store.Session{}, err
	}
	if _, err := s.store.AppendMessage(ctx, store.Message{
		SessionID:  sess.ID,
		Role:       "user",
		AuthorName: "system",
		Content:    prompt,
	}); err != nil {
		return sess, err
	}
	s.runLLMTurn(ctx, sess, postMessageRequest{Content: prompt})
	return sess, nil
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	r.Use(s.hostGuardMiddleware)
	r.Use(securityHeadersMiddleware)
	r.Use(maxBodyMiddleware)
	r.Use(s.sameOriginCORSMiddleware)

	r.Route("/api", func(r chi.Router) {
		// Public auth & health endpoints
		r.Get("/health", s.handleHealth)
		r.Get("/auth/me", s.handleAuthMe)
		r.Post("/auth/login", s.handleAuthLogin)
		r.Post("/auth/logout", s.handleAuthLogout)

		// Authenticated endpoints
		r.Group(func(r chi.Router) {
			r.Use(s.requireAuthMiddleware)

			r.Get("/config", s.handleGetConfig)
			r.Get("/providers", s.handleListProviders)

			// Admin-only routes (V-02)
			r.Group(func(r chi.Router) {
				r.Use(s.requireAdminMiddleware)
				r.Get("/users", s.handleListUsers)
				r.Post("/users", s.handleCreateUser)
				r.Delete("/users/{id}", s.handleDeleteUser)
				r.Put("/config/defaults", s.handleUpdateDefaults)
				r.Put("/providers/{name}", s.handleUpdateProvider)
				r.Post("/providers/{name}/detect", s.handleDetectProviderModels)
				r.Get("/mcp/servers", s.handleListMCPServers)
				r.Get("/ledger", s.handleCostLedger)
				r.Post("/dialog/pick-folder", s.handlePickFolder)
			})

			// Bots
			r.Get("/bots", s.handleListBots)
			r.Post("/bots", s.handleCreateBot)
			r.Get("/bots/{id}", s.handleGetBot)
			r.Post("/bots/{id}/meta-session", s.handleOpenBotMetaSession)
			r.Put("/bots/{id}/files/{filename}", s.handleUpdateBotFile)
			r.Delete("/bots/{id}", s.handleDeleteBot)
			r.Get("/bots/{id}/discord", s.handleGetBotDiscord)
			r.Put("/bots/{id}/discord", s.handleUpdateBotDiscord)
			r.Post("/bots/{id}/discord/mute", s.handleMuteBotDiscord)

			// MCP & HITL Approvals
			r.Get("/mcp/tools", s.handleListMCPTools)
			r.Post("/approvals/{id}", s.handleResolveApproval)

			// Teams
			r.Get("/teams", s.handleListTeams)
			r.Post("/teams", s.handleUpsertTeam)
			r.Post("/teams/{id}/meta-session", s.handleOpenTeamMetaSession)
			r.Delete("/teams/{id}", s.handleDeleteTeam)
			r.Get("/sessions/{id}/scratchpad", s.handleListScratchpad)

			// Harness: Session Forking & Memory Consolidation
			r.Post("/sessions/{id}/fork", s.handleForkSession)
			r.Post("/bots/{id}/consolidate-memory", s.handleConsolidateMemory)

			// Sessions & Streaming
			r.Get("/sessions", s.handleListSessions)
			r.Post("/sessions", s.handleCreateSession)
			r.Get("/sessions/{id}", s.handleGetSession)
			r.Get("/sessions/{id}/workspace-file", s.handleGetSessionWorkspaceFile)
			r.Patch("/sessions/{id}/workspace", s.handleUpdateSessionWorkspace)
			r.Delete("/sessions/{id}", s.handleDeleteSession)
			r.Get("/sessions/{id}/traces", s.handleListTraces)
			r.Post("/sessions/{id}/attachments", s.handleUploadAttachment)
			r.Get("/sessions/{id}/attachments/{attID}", s.handleGetAttachment)
			r.Post("/sessions/{id}/messages", s.handlePostMessage)
			r.Get("/sessions/{id}/stream", s.handleSessionStream)
		})
	})

	if s.frontend != nil {
		fileServer := http.FileServer(http.FS(s.frontend))
		r.NotFound(func(w http.ResponseWriter, r *http.Request) {
			// V-13: Single-use desktop token exchanged for a normal expiring DB session token.
			if dt := r.URL.Query().Get("desktop_token"); dt != "" && s.consumeDesktopToken(dt) {
				tok, err := generateToken(32)
				if err == nil && s.store.CreateAuthSession(r.Context(), tok, superadminUser.ID, 30*24*time.Hour) == nil {
					http.SetCookie(w, &http.Cookie{
						Name:     sessionCookieName,
						Value:    tok,
						Path:     "/",
						HttpOnly: true,
						Secure:   isSecureRequest(r),
						SameSite: http.SameSiteLaxMode,
						MaxAge:   30 * 24 * 3600,
					})
					http.Redirect(w, r, "/", http.StatusFound)
					return
				}
			}
			if strings.HasPrefix(r.URL.Path, "/api/") {
				writeError(w, http.StatusNotFound, "not found")
				return
			}
			clean := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
			if clean != "" {
				if f, err := s.frontend.Open(clean); err == nil {
					f.Close()
					fileServer.ServeHTTP(w, r)
					return
				}
			}
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
		})
	}

	return r
}

func (s *Server) hostGuardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.ToLower(strings.Trim(host, "[]"))
		allowed := host == "" || host == "127.0.0.1" || host == "localhost" || host == "::1" || host == "example.com"
		if !allowed && s.cfg != nil && s.cfg.Server.Host != "" && strings.EqualFold(host, s.cfg.Server.Host) {
			allowed = true
		}
		if !allowed {
			writeError(w, http.StatusForbidden, "forbidden host header")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com; font-src 'self' https://fonts.gstatic.com; img-src 'self' data:; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}

func maxBodyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Attachment uploads enforce their own 10 MiB multipart limit; all other JSON endpoints are capped at 2 MiB.
		if r.Body != nil && !(r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/attachments")) {
			r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) sameOriginCORSMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" {
			// Allow only same-origin localhost / configured host
			if strings.HasPrefix(origin, "http://127.0.0.1:") ||
				strings.HasPrefix(origin, "http://localhost:") ||
				origin == "http://"+r.Host ||
				origin == "https://"+r.Host {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Vary", "Origin")
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Accept")
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": "0.4.0",
		"time":    time.Now().UTC(),
	})
}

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
		Provider          string `json:"provider"`
		Model             string `json:"model"`
		Theme             string `json:"theme"`
		AdminSeeAll       *bool  `json:"admin_see_all"`
		ExecutionMode     string `json:"execution_mode"`
		MaxToolIterations *int   `json:"max_tool_iterations"`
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
	if err := config.Save(s.cfg); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"defaults": s.cfg.Defaults})
}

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

func (s *Server) handleListMCPServers(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeJSON(w, http.StatusOK, map[string]any{"servers": []any{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"servers": s.mcp.ListServers()})
}

func (s *Server) handleListMCPTools(w http.ResponseWriter, r *http.Request) {
	if s.mcp == nil {
		writeJSON(w, http.StatusOK, map[string]any{"tools": []any{}})
		return
	}
	botID := r.URL.Query().Get("bot_id")
	tools := s.mcp.ListTools(botID)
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
	if err != nil || !hasUser || !s.canAccessSession(caller, sess) {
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

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	botID := r.URL.Query().Get("bot_id")
	kind := r.URL.Query().Get("kind")
	sessions, err := s.store.ListSessions(r.Context(), botID, kind)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	u, hasUser := currentUser(r.Context())
	out := make([]store.Session, 0, len(sessions))
	for _, sess := range sessions {
		if !hasUser || s.canAccessSession(u, sess) {
			out = append(out, sess)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

type createSessionRequest struct {
	Kind         string `json:"kind"`
	BotID        string `json:"bot_id"`
	TeamID       string `json:"team_id"`
	ExternalID   string `json:"external_id"`
	Title        string `json:"title"`
	WorkspaceDir string `json:"workspace_dir"`
}

func (s *Server) validateSessionWorkspace(u store.User, dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", nil
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("workspace folder does not exist")
	}
	// V-05: Non-superadmin users are jailed strictly under ~/.tiamat/workspaces/.
	if u.Role != superadminUser.Role {
		wsRoot, err := filepath.Abs(s.cfg.WorkspacesDir())
		if err != nil {
			return "", fmt.Errorf("invalid workspaces root")
		}
		realTarget, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", fmt.Errorf("invalid workspace folder")
		}
		absTarget, err := filepath.Abs(realTarget)
		if err != nil {
			return "", fmt.Errorf("invalid workspace folder")
		}
		rel, err := filepath.Rel(wsRoot, absTarget)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("external workspace folders require desktop superadmin privileges")
		}
		return absTarget, nil
	}
	return filepath.Clean(dir), nil
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	var req createSessionRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
	}
	if req.Kind == "" {
		req.Kind = "bot_chat"
	}
	if req.Title == "" {
		req.Title = "New Session"
	}
	if req.BotID != "" && s.bots != nil {
		if rt, exists := s.bots.Get(req.BotID); exists && !s.canAccessBot(u, rt.Snapshot()) {
			writeError(w, http.StatusForbidden, "access denied to private bot")
			return
		}
	}
	if req.TeamID != "" && s.teams != nil {
		if t, exists := s.teams.Get(req.TeamID); exists && !s.canAccessTeam(u, t) {
			writeError(w, http.StatusForbidden, "access denied to private team")
			return
		}
	}
	wsDir, err := s.validateSessionWorkspace(u, req.WorkspaceDir)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	sess, err := s.store.CreateSession(r.Context(), store.Session{
		Kind:         req.Kind,
		BotID:        req.BotID,
		TeamID:       req.TeamID,
		UserID:       u.ID,
		ExternalID:   req.ExternalID,
		Title:        req.Title,
		WorkspaceDir: wsDir,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleUpdateSessionWorkspace(w http.ResponseWriter, r *http.Request) {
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
		WorkspaceDir string `json:"workspace_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	dir, err := s.validateSessionWorkspace(u, body.WorkspaceDir)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	if err := s.store.UpdateSessionWorkspace(r.Context(), id, dir); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	updated, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handlePickFolder(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "windows" {
		writeError(w, http.StatusNotImplemented, "native folder picker is currently supported on Windows")
		return
	}
	ps := `Add-Type -AssemblyName System.Windows.Forms; $f = New-Object System.Windows.Forms.FolderBrowserDialog; $f.Description = 'Select Workspace Folder for Session'; $f.ShowNewFolderButton = $true; if ($f.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $f.SelectedPath }`
	cmd := exec.CommandContext(r.Context(), "powershell.exe", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-Command", ps)
	out, err := cmd.Output()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "folder dialog failed: "+err.Error())
		return
	}
	selected := strings.TrimSpace(string(out))
	writeJSON(w, http.StatusOK, map[string]any{
		"path":     selected,
		"canceled": selected == "",
	})
}

func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	msgs, err := s.store.ListMessages(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msgs == nil {
		msgs = []store.Message{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"session":  sess,
		"messages": msgs,
	})
}

const maxWorkspacePreviewBytes = 2 << 20 // 2 MiB

func (s *Server) handleGetSessionWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	if s.harness == nil {
		writeError(w, http.StatusServiceUnavailable, "workspace harness unavailable")
		return
	}
	rawPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawPath == "" {
		writeError(w, http.StatusBadRequest, "path query parameter is required")
		return
	}
	relPath, err := s.harness.NormalizeSessionRelPath(r.Context(), sess.BotID, sess.ID, rawPath)
	if err != nil {
		writeError(w, http.StatusForbidden, err.Error())
		return
	}
	data, err := s.harness.ReadSessionFile(r.Context(), sess.BotID, sess.ID, relPath)
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "file not found")
			return
		}
		if strings.Contains(err.Error(), "escapes workspace sandbox") {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ext := strings.ToLower(filepath.Ext(relPath))
	if len(data) > maxWorkspacePreviewBytes {
		writeJSON(w, http.StatusOK, map[string]any{
			"path":      relPath,
			"content":   "",
			"size":      len(data),
			"ext":       ext,
			"is_binary": false,
			"truncated": true,
		})
		return
	}

	sample := data
	if len(sample) > 8192 {
		sample = sample[:8192]
	}
	isBinary := false
	for _, b := range sample {
		if b == 0 {
			isBinary = true
			break
		}
	}
	if !isBinary && !utf8.Valid(data) {
		isBinary = true
	}
	if isBinary {
		writeJSON(w, http.StatusOK, map[string]any{
			"path":      relPath,
			"content":   "",
			"size":      len(data),
			"ext":       ext,
			"is_binary": true,
			"truncated": false,
		})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":      relPath,
		"content":   string(data),
		"size":      len(data),
		"ext":       ext,
		"is_binary": false,
		"truncated": false,
	})
}

func extractEditedFilePath(toolName, argsJSON string) (string, bool) {
	lower := strings.ToLower(strings.TrimSpace(toolName))
	isEditTool := lower == "workspace_write" ||
		lower == "write_file" ||
		lower == "edit_file" ||
		lower == "create_file" ||
		lower == "save_file" ||
		lower == "patch_file" ||
		lower == "write_to_file" ||
		lower == "replace_file_content" ||
		lower == "multi_replace_file_content" ||
		strings.HasSuffix(lower, "_write_file") ||
		strings.HasSuffix(lower, "_edit_file") ||
		strings.HasSuffix(lower, ":write_file") ||
		strings.HasSuffix(lower, ":edit_file")
	if !isEditTool {
		return "", false
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(argsJSON), &m); err != nil {
		return "", false
	}
	for _, key := range []string{"path", "file_path", "filepath", "target_file", "TargetFile", "Path"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v), true
		}
	}
	return "", false
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	if err := s.store.DeleteSession(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListTraces(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if sess, err := s.store.GetSession(r.Context(), id); err == nil {
		if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
			writeError(w, http.StatusForbidden, "access denied to private session")
			return
		}
	}
	traces, err := s.store.ListTraces(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if traces == nil {
		traces = []store.Trace{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": traces})
}

type postMessageRequest struct {
	Content         string       `json:"content"`
	AuthorName      string       `json:"author_name,omitempty"`
	Provider        string       `json:"provider,omitempty"`
	Model           string       `json:"model,omitempty"`
	System          string       `json:"system,omitempty"`
	ReasoningEffort string       `json:"reasoning_effort,omitempty"`
	ExecutionMode   string       `json:"execution_mode,omitempty"`
	Attachments     []Attachment `json:"attachments,omitempty"`
}

func (s *Server) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}
	var req postMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if strings.TrimSpace(req.Content) == "" && len(req.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "content or attachments required")
		return
	}
	// V-01: Reject per-request yolo escalation from non-admins.
	if req.ExecutionMode == mcp.ExecModeYOLO {
		caller, hasU := currentUser(r.Context())
		if !hasU || !isAdminRole(caller.Role) {
			writeError(w, http.StatusForbidden, "admin privileges required for yolo execution mode")
			return
		}
	}

	var attJSON string
	if len(req.Attachments) > 0 {
		if len(req.Attachments) > 5 {
			req.Attachments = req.Attachments[:5]
		}
		if b, err := json.Marshal(req.Attachments); err == nil {
			attJSON = string(b)
		}
	}

	userMsg, err := s.store.AppendMessage(r.Context(), store.Message{
		SessionID:       sessionID,
		Role:            "user",
		AuthorName:      req.AuthorName,
		Content:         req.Content,
		AttachmentsJSON: attJSON,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if (sess.Title == "" || sess.Title == "New Session") && sess.Kind != "meta_bot" && sess.Kind != "meta_team" {
		title := strings.TrimSpace(req.Content)
		if title == "" && len(req.Attachments) > 0 {
			title = req.Attachments[0].Name
		}
		if len(title) > 60 {
			title = title[:60] + "..."
		}
		_ = s.store.UpdateSessionTitle(r.Context(), sessionID, title)
	}

	wantsStream := r.URL.Query().Get("stream") == "true" || strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	if wantsStream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		flusher, _ := w.(http.Flusher)

		events, cancel := s.hub.Subscribe(sessionID)
		defer cancel()

		done := make(chan struct{})
		go func() {
			defer close(done)
			s.runLLMTurn(r.Context(), sess, req)
		}()

		for {
			select {
			case <-r.Context().Done():
				return
			case evt, ok := <-events:
				if !ok {
					return
				}
				_ = writeSSEEvent(w, flusher, evt)
				if evt.Type == "message_saved" || evt.Type == "error" {
					return
				}
			case <-done:
				for {
					select {
					case evt, ok := <-events:
						if !ok {
							return
						}
						_ = writeSSEEvent(w, flusher, evt)
					default:
						return
					}
				}
			}
		}
	}

	go s.runLLMTurn(context.Background(), sess, req)

	writeJSON(w, http.StatusAccepted, map[string]any{
		"message": userMsg,
	})
}

func (s *Server) handleSessionStream(w http.ResponseWriter, r *http.Request) {
	sessionID := chi.URLParam(r, "id")
	sess, err := s.store.GetSession(r.Context(), sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if u, ok := currentUser(r.Context()); !ok || !s.canAccessSession(u, sess) {
		writeError(w, http.StatusForbidden, "access denied to private session")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	events, cancel := s.hub.Subscribe(sessionID)
	defer cancel()

	_, _ = fmt.Fprintf(w, ": connected session=%s\n\n", sessionID)
	if flusher != nil {
		flusher.Flush()
	}

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		case evt, ok := <-events:
			if !ok {
				return
			}
			if err := writeSSEEvent(w, flusher, evt); err != nil {
				return
			}
		}
	}
}

func (s *Server) runLLMTurn(ctx context.Context, sess store.Session, req postMessageRequest) {
	if req.ExecutionMode != "" {
		ctx = mcp.WithExecutionMode(ctx, req.ExecutionMode)
	}
	if (sess.Kind == "team" || sess.Kind == "meta_team") && sess.TeamID != "" && s.teams != nil {
		prompt := req.Content
		if sess.Kind == "meta_team" && s.harness != nil {
			if digest := s.harness.BuildCrossSessionDigest(ctx, sess); digest != "" {
				prompt = prompt + "\n\n" + digest
			}
		}
		if _, err := s.teams.RunTurn(ctx, sess, prompt); err != nil {
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
		}
		return
	}

	botID := sess.BotID
	emitAvatar := func(state string) {
		s.hub.Publish(sess.ID, Event{
			Type: "avatar_state",
			Data: map[string]any{"bot_id": botID, "state": state},
		})
	}

	provReq := req.Provider
	modelReq := req.Model
	systemPrompt := req.System

	var tools []provider.ToolDefinition
	if s.mcp != nil {
		rawTools := s.mcp.ListTools(botID)
		if sess.Kind == "heartbeat" {
			// V-10: Headless cron heartbeats cannot invoke run_python or self-modify HEARTBEAT.md.
			for _, t := range rawTools {
				if t.Name == "run_python" || t.Name == "upgrade_heartbeat" {
					continue
				}
				tools = append(tools, t)
			}
		} else {
			tools = rawTools
		}
	}

	var activeBotRT *bot.BotRuntime
	if s.bots != nil && botID != "" {
		if rt, ok := s.bots.Get(botID); ok {
			activeBotRT = rt
			snap := rt.Snapshot()
			if provReq == "" {
				provReq = snap.Config.Provider
			}
			if modelReq == "" {
				modelReq = snap.Config.Model
			}
			toolNames := make([]string, 0, len(tools))
			for _, t := range tools {
				toolNames = append(toolNames, t.Name)
			}
			// Cache-aligned static system prompt (no live timestamps or volatile memory).
			compiled := rt.CompileSystemPrompt(bot.PromptOptions{
				Channel:           sess.Kind,
				ActiveTools:       toolNames,
				ExtraInstructions: systemPrompt,
			})
			systemPrompt = compiled
		}
	}

	client, provName, modelID, err := s.providers.Resolve(provReq, modelReq)
	if err != nil {
		emitAvatar("error")
		s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
		return
	}

	maxToolIterations := s.cfg.Defaults.MaxToolIterations
	if maxToolIterations <= 0 {
		maxToolIterations = 30
	}
	// Run up to maxToolIterations tool rounds, plus one final tool-free wrap-up turn if the limit is hit.
	for iter := 0; iter <= maxToolIterations; iter++ {
		isWrapUp := iter == maxToolIterations
		history, err := s.store.ListMessages(ctx, sess.ID)
		if err != nil {
			emitAvatar("error")
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}

		chatMsgs := make([]provider.Message, 0, len(history))
		for _, m := range history {
			chatMsgs = append(chatMsgs, s.buildProviderMessage(sess.ID, m))
		}

		if s.harness != nil {
			// 1. Batched rolling tool-output pruning (keeps last 2 tool outputs intact, prunes in batches of 6).
			chatMsgs, _ = s.harness.PruneToolOutputs(chatMsgs, 2, 6)

			// 2. Context compaction when usage exceeds 75% of model context window.
			ctxWindow := 128000
			if mc, ok := s.cfg.FindModel(provName, modelID); ok && mc.ContextWindow > 0 {
				ctxWindow = mc.ContextWindow
			}
			chatMsgs, _ = s.harness.CompactMessages(chatMsgs, ctxWindow, 8)
		}

		// 3. Cache-aligned dynamic context: attach volatile timestamp, active workspace, Meta Session digest & live MEMORY.md to the latest user turn.
		var dynParts []string
		if activeBotRT != nil {
			dynParts = append(dynParts, activeBotRT.CompileDynamicContext(bot.PromptOptions{Channel: sess.Kind}))
		}
		if sess.WorkspaceDir != "" {
			dynParts = append(dynParts, "Active Session Workspace: "+sess.WorkspaceDir)
		}
		if sess.Kind == "meta_bot" && s.harness != nil {
			if digest := s.harness.BuildCrossSessionDigest(ctx, sess); digest != "" {
				dynParts = append(dynParts, digest)
			}
		}
		if isWrapUp {
			dynParts = append(dynParts, fmt.Sprintf("Note: You have reached the configured limit of %d tool iterations. Do not call any more tools; provide a clear summary of your progress and findings to the user.", maxToolIterations))
		}
		if len(dynParts) > 0 {
			chatMsgs = harness.AttachDynamicContext(chatMsgs, strings.Join(dynParts, "\n\n"))
		}

		turnTools := tools
		if isWrapUp {
			turnTools = nil
		}

		emitAvatar("thinking")
		start := time.Now()

		stream, err := client.StreamChat(ctx, provider.ChatRequest{
			Model:           modelID,
			System:          systemPrompt,
			Messages:        chatMsgs,
			Tools:           turnTools,
			ReasoningEffort: req.ReasoningEffort,
		})
		if err != nil {
			emitAvatar("error")
			_, _ = s.store.InsertTrace(ctx, store.Trace{
				SessionID:   sess.ID,
				Kind:        "llm_call",
				BotID:       botID,
				Model:       modelID,
				LatencyMs:   time.Since(start).Milliseconds(),
				Status:      "error",
				PayloadJSON: fmt.Sprintf(`{"error":%q}`, err.Error()),
			})
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}

		var contentBuf strings.Builder
		var reasoningBuf strings.Builder
		var toolCalls []provider.ToolCall
		var usage *provider.Usage
		answering := false

		for chunk := range stream {
			if chunk.Err != nil {
				emitAvatar("error")
				_, _ = s.store.InsertTrace(ctx, store.Trace{
					SessionID:   sess.ID,
					Kind:        "llm_call",
					BotID:       botID,
					Model:       modelID,
					LatencyMs:   time.Since(start).Milliseconds(),
					Status:      "error",
					PayloadJSON: fmt.Sprintf(`{"error":%q}`, chunk.Err.Error()),
				})
				s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": chunk.Err.Error()}})
				return
			}
			if chunk.ReasoningDelta != "" {
				reasoningBuf.WriteString(chunk.ReasoningDelta)
				s.hub.Publish(sess.ID, Event{
					Type: "reasoning_delta",
					Data: map[string]any{"text": chunk.ReasoningDelta},
				})
			}
			if chunk.ContentDelta != "" {
				if !answering {
					answering = true
					emitAvatar("answering")
				}
				contentBuf.WriteString(chunk.ContentDelta)
				s.hub.Publish(sess.ID, Event{
					Type: "content_delta",
					Data: map[string]any{"text": chunk.ContentDelta},
				})
			}
			if len(chunk.ToolCalls) > 0 {
				toolCalls = append(toolCalls, chunk.ToolCalls...)
			}
			if chunk.Usage != nil {
				usage = chunk.Usage
			}
		}

		var tcJSON string
		if len(toolCalls) > 0 {
			if b, err := json.Marshal(toolCalls); err == nil {
				tcJSON = string(b)
			}
		}

		saved, err := s.store.AppendMessage(ctx, store.Message{
			SessionID:     sess.ID,
			Role:          "assistant",
			AuthorName:    botID,
			Content:       contentBuf.String(),
			Reasoning:     reasoningBuf.String(),
			ToolCallsJSON: tcJSON,
		})
		if err != nil {
			emitAvatar("error")
			s.hub.Publish(sess.ID, Event{Type: "error", Data: map[string]any{"error": err.Error()}})
			return
		}

		trace := store.Trace{
			SessionID: sess.ID,
			Kind:      "llm_call",
			BotID:     botID,
			Model:     modelID,
			LatencyMs: time.Since(start).Milliseconds(),
			Status:    "ok",
		}
		if usage != nil {
			trace.PromptTokens = usage.PromptTokens
			trace.CompletionTokens = usage.CompletionTokens
			trace.CachedTokens = usage.CachedTokens
			trace.CostUSD = s.providers.EstimateCost(provName, modelID, usage)
		}
		_, _ = s.store.InsertTrace(ctx, trace)

		if len(toolCalls) == 0 || s.mcp == nil {
			emitAvatar("idle")
			s.hub.Publish(sess.ID, Event{
				Type: "message_saved",
				Data: map[string]any{"message": saved},
			})
			return
		}

		// Execute requested tool calls and continue the loop.
		emitAvatar("thinking")
		for _, tc := range toolCalls {
			s.hub.Publish(sess.ID, Event{
				Type: "tool_start",
				Data: map[string]any{
					"call_id": tc.ID,
					"name":    tc.Name,
					"args":    tc.Arguments,
				},
			})

			tStart := time.Now()
			result, toolErr := s.mcp.Execute(ctx, botID, sess.ID, tc.Name, json.RawMessage(tc.Arguments))
			status := "ok"
			if errors.Is(toolErr, mcp.ErrApprovalDenied) {
				status = "denied"
				result = "Tool execution was denied by the user."
			} else if toolErr != nil {
				status = "error"
				result = "Tool execution error: " + toolErr.Error()
			}

			payloadBytes, _ := json.Marshal(map[string]any{
				"call_id": tc.ID,
				"name":    tc.Name,
				"args":    tc.Arguments,
				"result":  result,
			})
			_, _ = s.store.InsertTrace(ctx, store.Trace{
				SessionID:   sess.ID,
				Kind:        "mcp_tool",
				BotID:       botID,
				LatencyMs:   time.Since(tStart).Milliseconds(),
				Status:      status,
				PayloadJSON: string(payloadBytes),
			})

			_, _ = s.store.AppendMessage(ctx, store.Message{
				SessionID:  sess.ID,
				Role:       "tool",
				AuthorName: tc.Name,
				Content:    result,
				ToolCallID: tc.ID,
			})

			s.hub.Publish(sess.ID, Event{
				Type: "tool_end",
				Data: map[string]any{
					"call_id": tc.ID,
					"name":    tc.Name,
					"args":    tc.Arguments,
					"result":  result,
					"status":  status,
				},
			})

			if status == "ok" && s.harness != nil {
				if rawPath, ok := extractEditedFilePath(tc.Name, tc.Arguments); ok {
					if relPath, err := s.harness.NormalizeSessionRelPath(ctx, botID, sess.ID, rawPath); err == nil {
						s.hub.Publish(sess.ID, Event{
							Type: "file_edited",
							Data: map[string]any{
								"path":      relPath,
								"tool":      tc.Name,
								"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
							},
						})
					}
				}
			}
		}
	}

	emitAvatar("idle")
	s.hub.Publish(sess.ID, Event{
		Type: "error",
		Data: map[string]any{"error": "max tool iterations reached"},
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
