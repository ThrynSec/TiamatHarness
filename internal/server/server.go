package server

import (
	"context"
	"encoding/json"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/channel/discord"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/remote"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/team"
	"time"
)

// Server wires the Chi HTTP router, SQLite store, provider registry, bots, MCP manager, and SSE hub.
type Server struct {
	cfg              *config.Config
	store            *store.Store
	providers        *provider.Registry
	bots             *bot.Manager
	mcp              *mcp.Manager
	teams            *team.Engine
	harness          *harness.Harness
	discord          *discord.Manager
	remotes          *remote.Manager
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
			r.Put("/bots/{id}/swarm-models", s.handleUpdateBotSwarmModels)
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

			// Remote Tiamat Servers & Unified Proxy
			s.registerRemoteRoutes(r)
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
		"version": "0.5.0",
		"time":    time.Now().UTC(),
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
