package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"tiamat-harness/internal/store"
)

const (
	officeStreamTopic    = "__office__"
	maxRecentHandoffs    = 20
	recentHandoffMaxAge  = 60 * time.Second
)

// OfficeStatusResponse is the live snapshot returned by GET /api/office/status for TiamatWork.
type OfficeStatusResponse struct {
	ServerTime       time.Time               `json:"server_time"`
	ActiveTurns      []OfficeActiveTurn      `json:"active_turns"`
	PendingApprovals []OfficePendingApproval `json:"pending_approvals"`
	ActiveSwarms     []OfficeActiveSwarm     `json:"active_swarms"`
	RecentHandoffs   []OfficeHandoff         `json:"recent_handoffs"`
	Discord          OfficeDiscordStatus     `json:"discord"`
	Heartbeats       OfficeHeartbeatsStatus  `json:"heartbeats"`
}

type OfficeActiveTurn struct {
	SessionID    string    `json:"session_id"`
	BotID        string    `json:"bot_id"`
	TeamID       string    `json:"team_id"`
	Kind         string    `json:"kind"`
	WorkspaceDir string    `json:"workspace_dir"`
	Phase        string    `json:"phase"`
	CurrentTool  string    `json:"current_tool"`
	StartedAt    time.Time `json:"started_at"`
}

type OfficePendingApproval struct {
	ApprovalID string          `json:"approval_id"`
	SessionID  string          `json:"session_id"`
	BotID      string          `json:"bot_id"`
	ToolName   string          `json:"tool_name"`
	Args       json.RawMessage `json:"args"`
	CreatedAt  time.Time       `json:"created_at"`
}

type OfficeActiveSwarm struct {
	TraceID     string `json:"trace_id"`
	SessionID   string `json:"session_id"`
	ParentBotID string `json:"parent_bot_id"`
	Role        string `json:"role"`
	Status      string `json:"status"`
	Summary     string `json:"summary"`
}

type OfficeHandoff struct {
	SessionID string    `json:"session_id"`
	TeamID    string    `json:"team_id"`
	FromBot   string    `json:"from_bot"`
	ToBot     string    `json:"to_bot"`
	Brief     string    `json:"brief"`
	At        time.Time `json:"at"`
}

type OfficeDiscordStatus struct {
	ConnectedBots  []string `json:"connected_bots"`
	ActiveSessions []string `json:"active_sessions"`
}

type OfficeHeartbeatsStatus struct {
	ActiveSessions []string   `json:"active_sessions"`
	LastFiredAt    *time.Time `json:"last_fired_at,omitempty"`
	LastBotID      string     `json:"last_bot_id,omitempty"`
}

type officeLaunchToken struct {
	userID    string
	expiresAt time.Time
}

type officeState struct {
	mu                 sync.RWMutex
	activeSwarms       map[string]OfficeActiveSwarm
	recentHandoffs     []OfficeHandoff
	launchTokens       map[string]officeLaunchToken
	lastHeartbeatAt    *time.Time
	lastHeartbeatBotID string
}

func newOfficeState() *officeState {
	return &officeState{
		activeSwarms: make(map[string]OfficeActiveSwarm),
		launchTokens: make(map[string]officeLaunchToken),
	}
}

func (s *Server) isOfficeEnabled() bool {
	if s.cfg == nil {
		return false
	}
	distDir := strings.TrimSpace(s.cfg.Server.OfficeDistDir)
	if distDir == "" {
		return false
	}
	info, err := os.Stat(distDir)
	return err == nil && info.IsDir()
}

func (s *Server) handleOfficeLaunchToken(w http.ResponseWriter, r *http.Request) {
	if !s.isOfficeEnabled() {
		writeError(w, http.StatusNotFound, "TiamatWork office is not configured")
		return
	}
	caller, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	tok, err := generateToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate launch token")
		return
	}
	now := time.Now().UTC()
	exp := now.Add(60 * time.Second)
	s.office.mu.Lock()
	for k, v := range s.office.launchTokens {
		if now.After(v.expiresAt) {
			delete(s.office.launchTokens, k)
		}
	}
	s.office.launchTokens[tok] = officeLaunchToken{
		userID:    caller.ID,
		expiresAt: exp,
	}
	s.office.mu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"url":        "/office/?office_token=" + tok,
		"expires_in": 60,
	})
}

func (s *Server) consumeOfficeLaunchToken(tok string) (string, bool) {
	if tok == "" || s.office == nil {
		return "", false
	}
	now := time.Now().UTC()
	s.office.mu.Lock()
	entry, ok := s.office.launchTokens[tok]
	if ok {
		delete(s.office.launchTokens, tok)
	}
	s.office.mu.Unlock()
	if !ok || now.After(entry.expiresAt) {
		return "", false
	}
	return entry.userID, true
}

func (s *Server) publishOfficeEvent(evtType string, data map[string]any) {
	if s.hub == nil {
		return
	}
	s.hub.Publish(officeStreamTopic, Event{
		Type: evtType,
		Data: data,
	})
}

func (s *Server) recordTurnPhase(sessionID, phase, currentTool string) {
	s.activeTurnsMu.Lock()
	entry, ok := s.activeTurns[sessionID]
	if ok {
		entry.phase = phase
		entry.currentTool = currentTool
		s.activeTurns[sessionID] = entry
	}
	s.activeTurnsMu.Unlock()

	if ok {
		s.publishOfficeEvent("office_turn_phase", map[string]any{
			"session_id":   sessionID,
			"bot_id":       entry.botID,
			"team_id":      entry.teamID,
			"kind":         entry.kind,
			"phase":        phase,
			"current_tool": currentTool,
		})
	}
}

func (s *Server) recordHeartbeatFired(sessionID, botID string) {
	now := time.Now().UTC()
	if s.office != nil {
		s.office.mu.Lock()
		s.office.lastHeartbeatAt = &now
		s.office.lastHeartbeatBotID = botID
		s.office.mu.Unlock()
	}
	s.publishOfficeEvent("heartbeat_fired", map[string]any{
		"session_id": sessionID,
		"bot_id":     botID,
		"fired_at":   now,
	})
}

func (s *Server) handleHubEventForOffice(sessionID string, evt Event) {
	if sessionID == "" || sessionID == officeStreamTopic || s.office == nil {
		return
	}
	m, ok := evt.Data.(map[string]any)
	if !ok {
		return
	}

	switch evt.Type {
	case "swarm_update":
		traceID, _ := m["trace_id"].(string)
		if traceID == "" {
			return
		}
		parentBotID, _ := m["parent_bot_id"].(string)
		role, _ := m["role"].(string)
		status, _ := m["status"].(string)
		summary, _ := m["summary"].(string)

		if parentBotID == "" {
			s.activeTurnsMu.Lock()
			if entry, exists := s.activeTurns[sessionID]; exists {
				parentBotID = entry.botID
			}
			s.activeTurnsMu.Unlock()
		}

		item := OfficeActiveSwarm{
			TraceID:     traceID,
			SessionID:   sessionID,
			ParentBotID: parentBotID,
			Role:        role,
			Status:      status,
			Summary:     summary,
		}
		s.office.mu.Lock()
		if status == "running" {
			s.office.activeSwarms[traceID] = item
		} else {
			delete(s.office.activeSwarms, traceID)
		}
		s.office.mu.Unlock()

		s.publishOfficeEvent("swarm_update", map[string]any{
			"trace_id":      traceID,
			"session_id":    sessionID,
			"parent_bot_id": parentBotID,
			"role":          role,
			"status":        status,
			"summary":       summary,
		})

	case "team_handoff":
		fromBot, _ := m["from_bot"].(string)
		toBot, _ := m["to_bot"].(string)
		brief, _ := m["brief"].(string)
		teamID, _ := m["team_id"].(string)
		if teamID == "" {
			s.activeTurnsMu.Lock()
			if entry, exists := s.activeTurns[sessionID]; exists {
				teamID = entry.teamID
			}
			s.activeTurnsMu.Unlock()
		}
		if teamID == "" && s.store != nil {
			if sess, err := s.store.GetSession(context.Background(), sessionID); err == nil {
				teamID = sess.TeamID
			}
		}

		now := time.Now().UTC()
		ho := OfficeHandoff{
			SessionID: sessionID,
			TeamID:    teamID,
			FromBot:   fromBot,
			ToBot:     toBot,
			Brief:     brief,
			At:        now,
		}
		s.office.mu.Lock()
		s.office.recentHandoffs = append(s.office.recentHandoffs, ho)
		if len(s.office.recentHandoffs) > maxRecentHandoffs {
			s.office.recentHandoffs = s.office.recentHandoffs[len(s.office.recentHandoffs)-maxRecentHandoffs:]
		}
		s.office.mu.Unlock()

		s.publishOfficeEvent("team_handoff", map[string]any{
			"session_id": sessionID,
			"team_id":    teamID,
			"from_bot":   fromBot,
			"to_bot":     toBot,
			"brief":      brief,
			"at":         now,
		})
	}
}

func (s *Server) canAccessSessionIDCached(ctx context.Context, u store.User, sessionID string, cache map[string]bool) bool {
	if sessionID == "" {
		return false
	}
	if allowed, ok := cache[sessionID]; ok {
		return allowed
	}
	if s.store == nil {
		cache[sessionID] = false
		return false
	}
	sess, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		cache[sessionID] = false
		return false
	}
	allowed := s.canAccessSession(u, sess)
	cache[sessionID] = allowed
	return allowed
}

func (s *Server) handleOfficeStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	now := time.Now().UTC()
	accessCache := make(map[string]bool)

	// 1. Active turns
	activeTurns := []OfficeActiveTurn{}
	discordActiveSessions := []string{}
	heartbeatActiveSessions := []string{}

	s.activeTurnsMu.Lock()
	turnSnapshot := make([]OfficeActiveTurn, 0, len(s.activeTurns))
	for sid, entry := range s.activeTurns {
		turnSnapshot = append(turnSnapshot, OfficeActiveTurn{
			SessionID:    sid,
			BotID:        entry.botID,
			TeamID:       entry.teamID,
			Kind:         entry.kind,
			WorkspaceDir: entry.workspaceDir,
			Phase:        entry.phase,
			CurrentTool:  entry.currentTool,
			StartedAt:    entry.startedAt,
		})
	}
	s.activeTurnsMu.Unlock()

	sort.Slice(turnSnapshot, func(i, j int) bool {
		if !turnSnapshot[i].StartedAt.Equal(turnSnapshot[j].StartedAt) {
			return turnSnapshot[i].StartedAt.Before(turnSnapshot[j].StartedAt)
		}
		return turnSnapshot[i].SessionID < turnSnapshot[j].SessionID
	})
	for _, t := range turnSnapshot {
		if !s.canAccessSessionIDCached(r.Context(), u, t.SessionID, accessCache) {
			continue
		}
		activeTurns = append(activeTurns, t)
		if t.Kind == "discord" {
			discordActiveSessions = append(discordActiveSessions, t.SessionID)
		}
		if t.Kind == "heartbeat" {
			heartbeatActiveSessions = append(heartbeatActiveSessions, t.SessionID)
		}
	}

	// 2. Pending HITL approvals
	pendingApprovals := []OfficePendingApproval{}
	if s.mcp != nil {
		for _, req := range s.mcp.ListPendingApprovals() {
			if !s.canAccessSessionIDCached(r.Context(), u, req.SessionID, accessCache) {
				continue
			}
			args := req.Args
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			pendingApprovals = append(pendingApprovals, OfficePendingApproval{
				ApprovalID: req.ID,
				SessionID:  req.SessionID,
				BotID:      req.BotID,
				ToolName:   req.ToolName,
				Args:       args,
				CreatedAt:  req.CreatedAt,
			})
		}
	}

	// 3. Active swarms & recent handoffs (last 60s) + last heartbeat metadata
	activeSwarms := []OfficeActiveSwarm{}
	recentHandoffs := []OfficeHandoff{}
	var lastHBAt *time.Time
	var lastHBBot string

	if s.office != nil {
		s.office.mu.RLock()
		swarmSnap := make([]OfficeActiveSwarm, 0, len(s.office.activeSwarms))
		for _, sw := range s.office.activeSwarms {
			swarmSnap = append(swarmSnap, sw)
		}
		handoffSnap := make([]OfficeHandoff, len(s.office.recentHandoffs))
		copy(handoffSnap, s.office.recentHandoffs)
		if s.office.lastHeartbeatAt != nil {
			tCopy := *s.office.lastHeartbeatAt
			lastHBAt = &tCopy
		}
		lastHBBot = s.office.lastHeartbeatBotID
		s.office.mu.RUnlock()

		sort.Slice(swarmSnap, func(i, j int) bool { return swarmSnap[i].TraceID < swarmSnap[j].TraceID })
		for _, sw := range swarmSnap {
			if s.canAccessSessionIDCached(r.Context(), u, sw.SessionID, accessCache) {
				activeSwarms = append(activeSwarms, sw)
			}
		}

		cutoff := now.Add(-recentHandoffMaxAge)
		for _, ho := range handoffSnap {
			if ho.At.Before(cutoff) {
				continue
			}
			if s.canAccessSessionIDCached(r.Context(), u, ho.SessionID, accessCache) {
				recentHandoffs = append(recentHandoffs, ho)
			}
		}
	}

	// 4. Connected Discord bots (filtered by bot visibility)
	connectedBots := []string{}
	if s.discord != nil {
		for _, botID := range s.discord.ConnectedBotIDs() {
			if s.bots != nil {
				if rt, ok := s.bots.Get(botID); ok && !s.canAccessBot(u, rt.Snapshot()) {
					continue
				}
			}
			connectedBots = append(connectedBots, botID)
		}
	}

	// Hide last heartbeat bot if user cannot access that bot
	if lastHBBot != "" && s.bots != nil {
		if rt, ok := s.bots.Get(lastHBBot); ok && !s.canAccessBot(u, rt.Snapshot()) {
			lastHBAt = nil
			lastHBBot = ""
		}
	}

	writeJSON(w, http.StatusOK, OfficeStatusResponse{
		ServerTime:       now,
		ActiveTurns:      activeTurns,
		PendingApprovals: pendingApprovals,
		ActiveSwarms:     activeSwarms,
		RecentHandoffs:   recentHandoffs,
		Discord: OfficeDiscordStatus{
			ConnectedBots:  connectedBots,
			ActiveSessions: discordActiveSessions,
		},
		Heartbeats: OfficeHeartbeatsStatus{
			ActiveSessions: heartbeatActiveSessions,
			LastFiredAt:    lastHBAt,
			LastBotID:      lastHBBot,
		},
	})
}

func (s *Server) handleOfficeStream(w http.ResponseWriter, r *http.Request) {
	u, ok := currentUser(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)

	events, cancel := s.hub.Subscribe(officeStreamTopic)
	defer cancel()

	_, _ = fmt.Fprint(w, ": connected office\n\n")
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
			if m, isMap := evt.Data.(map[string]any); isMap {
				if sid, _ := m["session_id"].(string); sid != "" {
					if sess, err := s.store.GetSession(r.Context(), sid); err == nil && !s.canAccessSession(u, sess) {
						continue
					}
				}
			}
			if err := writeSSEEvent(w, flusher, evt); err != nil {
				return
			}
		}
	}
}

// isOriginAllowed validates an HTTP Origin header against the exact serving host and any
// explicitly configured server.cors_allowed_origins entries in config.yaml.
func (s *Server) isOriginAllowed(origin, reqHost string) bool {
	u, err := url.Parse(origin)
	if err != nil ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil ||
		(u.Path != "" && u.Path != "/") ||
		u.RawQuery != "" ||
		u.Fragment != "" ||
		u.Host == "" {
		return false
	}

	if strings.EqualFold(u.Host, reqHost) {
		return true
	}

	if s.cfg == nil || len(s.cfg.Server.CORSAllowedOrigins) == 0 {
		return false
	}

	originHost := strings.ToLower(u.Hostname())
	originPort := effectivePort(u)

	for _, rawAllowed := range s.cfg.Server.CORSAllowedOrigins {
		allowed := strings.TrimSpace(rawAllowed)
		if allowed == "" {
			continue
		}
		// Support explicit localhost wildcard entries like "http://localhost:*" or "http://127.0.0.1:*"
		if strings.HasSuffix(allowed, ":*") {
			prefix := strings.TrimSuffix(allowed, ":*")
			au, aErr := url.Parse(prefix)
			if aErr == nil && strings.EqualFold(au.Scheme, u.Scheme) && au.Port() == "" {
				ah := strings.ToLower(au.Hostname())
				if (ah == "localhost" || ah == "127.0.0.1") && originHost == ah {
					return true
				}
			}
			continue
		}
		au, aErr := url.Parse(allowed)
		if aErr != nil || au.Host == "" || (au.Scheme != "http" && au.Scheme != "https") {
			continue
		}
		if strings.EqualFold(au.Scheme, u.Scheme) &&
			strings.EqualFold(au.Hostname(), originHost) &&
			effectivePort(au) == originPort {
			return true
		}
	}
	return false
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if _, p, err := net.SplitHostPort(u.Host); err == nil && p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// officeStaticHandler serves an optional mounted TiamatWork web/dist directory under /office/
// with SPA fallback to index.html and single-use ?office_token= session cookie exchange.
func (s *Server) officeStaticHandler(distDir string) http.Handler {
	cleanRoot := filepath.Clean(distDir)
	fsys := os.DirFS(cleanRoot)
	fileServer := http.StripPrefix("/office", http.FileServer(http.FS(fsys)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok := strings.TrimSpace(r.URL.Query().Get("office_token")); tok != "" {
			if userID, ok := s.consumeOfficeLaunchToken(tok); ok {
				if sessionTok, err := generateToken(32); err == nil && s.store != nil {
					if s.store.CreateAuthSession(r.Context(), sessionTok, userID, 30*24*time.Hour) == nil {
						http.SetCookie(w, &http.Cookie{
							Name:     sessionCookieName,
							Value:    sessionTok,
							Path:     "/",
							HttpOnly: true,
							Secure:   isSecureRequest(r),
							SameSite: http.SameSiteLaxMode,
							MaxAge:   30 * 24 * 3600,
						})
					}
				}
			}
			http.Redirect(w, r, "/office/", http.StatusFound)
			return
		}
		if r.URL.Path == "/office" {
			http.Redirect(w, r, "/office/", http.StatusFound)
			return
		}
		rel := strings.TrimPrefix(path.Clean(strings.TrimPrefix(r.URL.Path, "/office")), "/")
		if rel != "" && rel != "." {
			if f, err := fsys.Open(rel); err == nil {
				info, statErr := f.Stat()
				_ = f.Close()
				if statErr == nil && !info.IsDir() {
					fileServer.ServeHTTP(w, r)
					return
				}
			}
		}
		// SPA fallback to index.html
		indexPath := filepath.Join(cleanRoot, "index.html")
		if _, err := os.Stat(indexPath); err != nil {
			writeError(w, http.StatusNotFound, "office frontend not found")
			return
		}
		http.ServeFile(w, r, indexPath)
	})
}
