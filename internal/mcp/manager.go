package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	mcpclient "github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	mcptypes "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"tiamat-harness/internal/config"
	"tiamat-harness/internal/provider"
)

// ToolExecutor is the core MCP tool execution contract from the specification.
type ToolExecutor interface {
	ListTools(botID string) []provider.ToolDefinition
	Execute(ctx context.Context, botID, sessionID, toolName string, args json.RawMessage) (string, error)
}

var ErrApprovalDenied = errors.New("tool execution denied by user")

// ApprovalRequest represents a pending HITL tool approval gate.
type ApprovalRequest struct {
	ID         string          `json:"approval_id"`
	SessionID  string          `json:"session_id"`
	BotID      string          `json:"bot_id"`
	ToolName   string          `json:"tool_name"`
	Args       json.RawMessage `json:"args"`
	CreatedAt  time.Time       `json:"created_at"`
	DecisionCh chan bool       `json:"-"`
}

// Execution mode constants for tool / Python authorization.
const (
	ExecModePromptEach   = "prompt_each"   // Request user approval on every tool / Python call
	ExecModeExternalOnly = "external_only" // Request approval only when contacting external resources
	ExecModeYOLO         = "yolo"          // Run fully independently with zero approval prompts
	ExecModeTeamLead     = "team_lead"     // Authorize via Team Leader bot (in teams), else ask user
)

type ctxExecModeKey struct{}

func WithExecutionMode(ctx context.Context, mode string) context.Context {
	return context.WithValue(ctx, ctxExecModeKey{}, mode)
}

func ExecutionModeFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(ctxExecModeKey{}).(string); ok {
		return v
	}
	return ""
}

// LeaderAuthorizerFunc lets a Team Leader bot authorize a tool call in team_lead mode.
// Returns (approved, handled, err). If handled == false (not a team session), falls back to user prompt.
type LeaderAuthorizerFunc func(ctx context.Context, sessionID, botID, toolName string, args json.RawMessage) (bool, bool, error)

// BuiltinHandler handles an in-process built-in tool call.
type BuiltinHandler func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error)

type builtinTool struct {
	def              provider.ToolDefinition
	handler          BuiltinHandler
	requiresApproval bool
}

type managedServer struct {
	name             string
	cfg              config.MCPServerConfig
	client           *mcpclient.Client
	inProcessServer  *mcpserver.MCPServer
	tools            []provider.ToolDefinition
	requiresApproval map[string]bool
	status           string
	lastError        string
}

// ServerStatus is returned by the REST API to show active MCP servers (never exposes secret env/headers).
type ServerStatus struct {
	Name             string   `json:"name"`
	Transport        string   `json:"transport"`
	Command          string   `json:"command,omitempty"`
	Args             []string `json:"args,omitempty"`
	URL              string   `json:"url,omitempty"`
	RequiresApproval []string `json:"requires_approval,omitempty"`
	Status           string   `json:"status"`
	ToolCount        int      `json:"tool_count"`
	Tools            []string `json:"tools,omitempty"`
	LastError        string   `json:"last_error,omitempty"`
}

type ctxChannelActorKey struct{}

type channelActor struct {
	channel string
	actorID string
}

// WithChannelActor attaches an immutable channel & actor identity (e.g. "discord", userID)
// to ctx so Manager.Execute enforces channel trust tiers on every tool call (F-05).
func WithChannelActor(ctx context.Context, channel, actorID string) context.Context {
	return context.WithValue(ctx, ctxChannelActorKey{}, channelActor{channel: channel, actorID: actorID})
}

// ChannelActorFromCtx returns the channel and actor identity attached to ctx, if any.
func ChannelActorFromCtx(ctx context.Context) (string, string) {
	if v, ok := ctx.Value(ctxChannelActorKey{}).(channelActor); ok {
		return v.channel, v.actorID
	}
	return "", ""
}

type ctxUserActorKey struct{}

type userActor struct {
	userID string
	role   string
}

// WithUserContext attaches the authenticated local/web user identity and role to ctx
// so Manager.ListToolsForContext and Manager.Execute enforce per-user MCP server permissions.
func WithUserContext(ctx context.Context, userID, role string) context.Context {
	return context.WithValue(ctx, ctxUserActorKey{}, userActor{userID: userID, role: role})
}

// UserFromCtx returns the authenticated userID and role attached to ctx, if any.
func UserFromCtx(ctx context.Context) (string, string) {
	if v, ok := ctx.Value(ctxUserActorKey{}).(userActor); ok {
		return v.userID, v.role
	}
	return "", ""
}

// Manager coordinates MCP servers (stdio, Streamable HTTP/SSE, in-process), built-in tools,
// per-bot allowlists, per-user MCP permissions, and Human-in-the-Loop (HITL) approval gates.
type Manager struct {
	mu                     sync.RWMutex
	servers                map[string]*managedServer
	builtins               map[string]*builtinTool
	pendingApprovals       map[string]*ApprovalRequest
	botAllowlistFn         func(botID string) []string
	botBuiltinAllowlistFn  func(botID string) ([]string, bool)
	userMCPAuthorizerFn    func(userID, role, serverName string) bool
	channelAuthorizerFn    func(botID, channel, actorID, toolName string) bool
	onApprovalRequired     func(req ApprovalRequest)
	defaultExecutionModeFn func() string
	leaderAuthorizer       LeaderAuthorizerFunc
}

func NewManager() *Manager {
	return &Manager{
		servers:          make(map[string]*managedServer),
		builtins:         make(map[string]*builtinTool),
		pendingApprovals: make(map[string]*ApprovalRequest),
	}
}

func (m *Manager) SetBotAllowlistFunc(fn func(botID string) []string) {
	m.mu.Lock()
	m.botAllowlistFn = fn
	m.mu.Unlock()
}

// SetBotBuiltinAllowlistFunc sets a resolver for per-bot built-in tool allowlists (F-04).
// Returning configured=true strictly enforces the returned slice in both ListTools and Execute.
func (m *Manager) SetBotBuiltinAllowlistFunc(fn func(botID string) ([]string, bool)) {
	m.mu.Lock()
	m.botBuiltinAllowlistFn = fn
	m.mu.Unlock()
}

// SetChannelAuthorizer sets a callback enforced on every tool call when ctx carries a channel actor (F-05).
func (m *Manager) SetChannelAuthorizer(fn func(botID, channel, actorID, toolName string) bool) {
	m.mu.Lock()
	m.channelAuthorizerFn = fn
	m.mu.Unlock()
}

// SetUserMCPAuthorizer sets a callback enforced in ListToolsForContext and Execute
// to check whether userID/role is permitted by an admin to use a given external MCP server.
func (m *Manager) SetUserMCPAuthorizer(fn func(userID, role, serverName string) bool) {
	m.mu.Lock()
	m.userMCPAuthorizerFn = fn
	m.mu.Unlock()
}

func (m *Manager) SetOnApprovalRequired(fn func(req ApprovalRequest)) {
	m.mu.Lock()
	m.onApprovalRequired = fn
	m.mu.Unlock()
}

func (m *Manager) SetDefaultExecutionModeFunc(fn func() string) {
	m.mu.Lock()
	m.defaultExecutionModeFn = fn
	m.mu.Unlock()
}

func (m *Manager) SetLeaderAuthorizer(fn LeaderAuthorizerFunc) {
	m.mu.Lock()
	m.leaderAuthorizer = fn
	m.mu.Unlock()
}

// RegisterBuiltin registers a built-in harness tool (e.g., search_archive, spawn_swarm_agent).
func (m *Manager) RegisterBuiltin(def provider.ToolDefinition, requiresApproval bool, handler BuiltinHandler) {
	m.mu.Lock()
	m.builtins[def.Name] = &builtinTool{
		def:              def,
		handler:          handler,
		requiresApproval: requiresApproval,
	}
	m.mu.Unlock()
}

// ConnectConfigured connects all MCP servers declared in config.yaml.
func (m *Manager) ConnectConfigured(ctx context.Context, servers map[string]config.MCPServerConfig) {
	for name, cfg := range servers {
		_ = m.AddServer(ctx, name, cfg)
	}
}

// AddServer connects a stdio, http (Streamable HTTP), or sse MCP server and discovers its tools.
// If a server with the same name already exists, its previous connection is closed cleanly first.
func (m *Manager) AddServer(ctx context.Context, name string, cfg config.MCPServerConfig) error {
	ms := &managedServer{
		name:             name,
		cfg:              cfg,
		requiresApproval: make(map[string]bool),
		status:           "connecting",
	}
	for _, t := range cfg.RequiresApproval {
		ms.requiresApproval[t] = true
	}

	m.mu.Lock()
	if prev, exists := m.servers[name]; exists && prev.client != nil {
		_ = prev.client.Close()
	}
	m.servers[name] = ms
	m.mu.Unlock()

	if err := m.connectManagedServer(ctx, ms); err != nil {
		m.mu.Lock()
		ms.status = "error"
		ms.lastError = err.Error()
		m.mu.Unlock()
		return err
	}
	return nil
}

// RemoveServer closes and unregisters an MCP server by name.
func (m *Manager) RemoveServer(name string) bool {
	m.mu.Lock()
	ms, exists := m.servers[name]
	if exists {
		delete(m.servers, name)
	}
	m.mu.Unlock()
	if exists && ms.client != nil {
		_ = ms.client.Close()
	}
	return exists
}

// ReconnectServer closes any existing client and re-initializes the named MCP server.
func (m *Manager) ReconnectServer(ctx context.Context, name string) error {
	m.mu.RLock()
	ms, exists := m.servers[name]
	m.mu.RUnlock()
	if !exists {
		return fmt.Errorf("mcp server %q not found", name)
	}
	return m.AddServer(ctx, name, ms.cfg)
}

// AddInProcessServer attaches an in-process mark3labs/mcp-go server (ideal for local tools & testing).
func (m *Manager) AddInProcessServer(ctx context.Context, name string, srv *mcpserver.MCPServer, requiresApproval []string) error {
	c, err := mcpclient.NewInProcessClient(srv)
	if err != nil {
		return fmt.Errorf("create in-process mcp client %q: %w", name, err)
	}
	ms := &managedServer{
		name:             name,
		cfg:              config.MCPServerConfig{Transport: "inprocess", RequiresApproval: requiresApproval},
		client:           c,
		inProcessServer:  srv,
		requiresApproval: make(map[string]bool),
		status:           "connecting",
	}
	for _, t := range requiresApproval {
		ms.requiresApproval[t] = true
	}

	if err := m.initializeAndDiscover(ctx, ms); err != nil {
		_ = c.Close()
		return err
	}

	m.mu.Lock()
	m.servers[name] = ms
	m.mu.Unlock()
	return nil
}

func (m *Manager) connectManagedServer(ctx context.Context, ms *managedServer) error {
	var c *mcpclient.Client
	var err error

	switch strings.ToLower(ms.cfg.Transport) {
	case "stdio", "":
		env := make([]string, 0, len(ms.cfg.Env))
		for k, v := range ms.cfg.Env {
			env = append(env, k+"="+v)
		}
		c, err = mcpclient.NewStdioMCPClient(ms.cfg.Command, env, ms.cfg.Args...)
	case "http", "streamable_http":
		var opts []transport.StreamableHTTPCOption
		if len(ms.cfg.Headers) > 0 {
			opts = append(opts, transport.WithHTTPHeaders(ms.cfg.Headers))
		}
		c, err = mcpclient.NewStreamableHttpClient(ms.cfg.URL, opts...)
		if err == nil {
			err = c.Start(ctx)
		}
	case "sse":
		var opts []transport.ClientOption
		if len(ms.cfg.Headers) > 0 {
			opts = append(opts, mcpclient.WithHeaders(ms.cfg.Headers))
		}
		c, err = mcpclient.NewSSEMCPClient(ms.cfg.URL, opts...)
		if err == nil {
			err = c.Start(ctx)
		}
	default:
		return fmt.Errorf("unsupported mcp transport %q", ms.cfg.Transport)
	}
	if err != nil {
		return fmt.Errorf("connect mcp server %q: %w", ms.name, err)
	}

	ms.client = c
	return m.initializeAndDiscover(ctx, ms)
}

func (m *Manager) initializeAndDiscover(ctx context.Context, ms *managedServer) error {
	initCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	initReq := mcptypes.InitializeRequest{}
	initReq.Params.ProtocolVersion = mcptypes.LATEST_PROTOCOL_VERSION
	initReq.Params.ClientInfo = mcptypes.Implementation{
		Name:    "tiamat-harness",
		Version: "0.8.2",
	}
	if _, err := ms.client.Initialize(initCtx, initReq); err != nil {
		return fmt.Errorf("initialize mcp server %q: %w", ms.name, err)
	}

	res, err := ms.client.ListTools(initCtx, mcptypes.ListToolsRequest{})
	if err != nil {
		return fmt.Errorf("list tools for mcp server %q: %w", ms.name, err)
	}

	tools := make([]provider.ToolDefinition, 0, len(res.Tools))
	for _, t := range res.Tools {
		schemaBytes, _ := json.Marshal(t.InputSchema)
		if len(schemaBytes) == 0 || string(schemaBytes) == "null" {
			schemaBytes = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tools = append(tools, provider.ToolDefinition{
			Name:        ms.name + "__" + t.Name,
			Description: t.Description,
			Parameters:  schemaBytes,
		})
	}

	m.mu.Lock()
	ms.tools = tools
	ms.status = "connected"
	ms.lastError = ""
	m.mu.Unlock()
	return nil
}

// ListServers returns status summaries for all configured MCP servers, sorted by name.
func (m *Manager) ListServers() []ServerStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]ServerStatus, 0, len(m.servers))
	for _, s := range m.servers {
		toolNames := make([]string, 0, len(s.tools))
		for _, t := range s.tools {
			toolNames = append(toolNames, t.Name)
		}
		sort.Strings(toolNames)
		out = append(out, ServerStatus{
			Name:             s.name,
			Transport:        s.cfg.Transport,
			Command:          s.cfg.Command,
			Args:             s.cfg.Args,
			URL:              s.cfg.URL,
			RequiresApproval: s.cfg.RequiresApproval,
			Status:           s.status,
			ToolCount:        len(s.tools),
			Tools:            toolNames,
			LastError:        s.lastError,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// ListTools returns all tools accessible to botID, filtered by the bot's builtin_allowlist and mcp_allowlist.
func (m *Manager) ListTools(botID string) []provider.ToolDefinition {
	return m.ListToolsForContext(context.Background(), botID)
}

// ListToolsForContext returns all tools accessible to botID for the user in ctx,
// enforcing builtin_allowlist, per-bot mcp_allowlist (never exposing external MCPs to
// temporary bots with empty botID), and admin-configured per-user MCP server permissions.
func (m *Manager) ListToolsForContext(ctx context.Context, botID string) []provider.ToolDefinition {
	m.mu.RLock()
	allowFn := m.botAllowlistFn
	builtinAllowFn := m.botBuiltinAllowlistFn
	userAuthFn := m.userMCPAuthorizerFn
	var builtins []provider.ToolDefinition
	for _, b := range m.builtins {
		builtins = append(builtins, b.def)
	}
	var externals []provider.ToolDefinition
	for _, s := range m.servers {
		if s.status == "connected" {
			externals = append(externals, s.tools...)
		}
	}
	m.mu.RUnlock()

	var filtered []provider.ToolDefinition
	// 1. Filter built-ins if bot has an explicit builtin_allowlist configured (F-04).
	if botID != "" && builtinAllowFn != nil {
		if bAllow, configured := builtinAllowFn(botID); configured {
			for _, t := range builtins {
				if matchesAllowlist(t.Name, bAllow) {
					filtered = append(filtered, t)
				}
			}
		} else {
			filtered = append(filtered, builtins...)
		}
	} else {
		filtered = append(filtered, builtins...)
	}

	// 2. Filter external MCP tools by per-bot mcp_allowlist and per-user MCP permissions.
	// Temporary bots (botID == "") never receive external MCP servers (N03).
	userID, userRole := UserFromCtx(ctx)
	if botID != "" {
		var allowlist []string
		hasAllowlistCheck := allowFn != nil
		if hasAllowlistCheck {
			allowlist = allowFn(botID)
		}
		for _, t := range externals {
			if hasAllowlistCheck && !matchesAllowlist(t.Name, allowlist) {
				continue
			}
			serverName, _, _ := strings.Cut(t.Name, "__")
			if userAuthFn != nil && userID != "" && !userAuthFn(userID, userRole, serverName) {
				continue
			}
			filtered = append(filtered, t)
		}
	}

	sort.Slice(filtered, func(i, j int) bool { return filtered[i].Name < filtered[j].Name })
	return filtered
}

func (m *Manager) isBuiltin(name string) bool {
	m.mu.RLock()
	_, ok := m.builtins[name]
	m.mu.RUnlock()
	return ok
}

func matchesAllowlist(namespacedTool string, allowlist []string) bool {
	serverName, _, _ := strings.Cut(namespacedTool, "__")
	for _, entry := range allowlist {
		if entry == "*" || entry == namespacedTool || entry == serverName {
			return true
		}
	}
	return false
}

func (m *Manager) effectiveExecutionMode(ctx context.Context) string {
	if mode := ExecutionModeFromCtx(ctx); mode != "" {
		return mode
	}
	m.mu.RLock()
	fn := m.defaultExecutionModeFn
	m.mu.RUnlock()
	if fn != nil {
		if mode := fn(); mode != "" {
			return mode
		}
	}
	return ExecModeExternalOnly
}

var highRiskTools = map[string]bool{
	"run_python":        true,
	"workspace_write":   true,
	"upgrade_skills":    true,
	"upgrade_heartbeat": true,
}

func (m *Manager) enforceExecutionPolicy(ctx context.Context, botID, sessionID, toolName string, explicitlyRequiresApproval, isExternal bool, args json.RawMessage) error {
	mode := m.effectiveExecutionMode(ctx)
	switch mode {
	case ExecModeYOLO:
		return nil
	case ExecModeTeamLead:
		// High-risk host/persistence tools must never be auto-approved solely by an LLM leader; escalate to human.
		if highRiskTools[toolName] {
			return m.waitForApproval(ctx, botID, sessionID, toolName, args)
		}
		m.mu.RLock()
		authFn := m.leaderAuthorizer
		m.mu.RUnlock()
		if authFn != nil {
			approved, handled, err := authFn(ctx, sessionID, botID, toolName, args)
			if err != nil {
				return err
			}
			if handled {
				if !approved {
					return ErrApprovalDenied
				}
				return nil
			}
		}
		return m.waitForApproval(ctx, botID, sessionID, toolName, args)
	case ExecModePromptEach:
		return m.waitForApproval(ctx, botID, sessionID, toolName, args)
	case ExecModeExternalOnly:
		if explicitlyRequiresApproval || isExternal {
			return m.waitForApproval(ctx, botID, sessionID, toolName, args)
		}
		return nil
	default:
		if explicitlyRequiresApproval {
			return m.waitForApproval(ctx, botID, sessionID, toolName, args)
		}
		return nil
	}
}

// Execute invokes a built-in or namespaced MCP tool, enforcing channel trust tiers,
// per-bot allowlists (for both built-ins and external MCP tools), and execution approval policies.
func (m *Manager) Execute(ctx context.Context, botID, sessionID, toolName string, args json.RawMessage) (string, error) {
	// 0. Enforce channel/actor trust-tier authorization (e.g. Discord non-admin restrictions, F-05).
	if ch, actor := ChannelActorFromCtx(ctx); ch != "" {
		m.mu.RLock()
		chAuth := m.channelAuthorizerFn
		m.mu.RUnlock()
		if chAuth == nil || !chAuth(botID, ch, actor, toolName) {
			return "", fmt.Errorf("tool %q is not authorized for %s user %q", toolName, ch, actor)
		}
	}

	// 1. Check built-in tools first (enforcing explicit builtin_allowlist when configured, F-04).
	m.mu.RLock()
	bt, isBuiltin := m.builtins[toolName]
	builtinAllowFn := m.botBuiltinAllowlistFn
	m.mu.RUnlock()
	if isBuiltin {
		if botID != "" && builtinAllowFn != nil {
			if bAllow, configured := builtinAllowFn(botID); configured && !matchesAllowlist(toolName, bAllow) {
				return "", fmt.Errorf("built-in tool %q is not allowlisted for bot %q", toolName, botID)
			}
		}
		if err := m.enforceExecutionPolicy(ctx, botID, sessionID, toolName, bt.requiresApproval, false, args); err != nil {
			return "", err
		}
		return bt.handler(ctx, botID, sessionID, args)
	}

	// 2. Parse <server_name>__<tool_name>.
	serverName, rawToolName, ok := strings.Cut(toolName, "__")
	if !ok {
		return "", fmt.Errorf("unknown tool %q", toolName)
	}

	// Temporary bots (empty botID) are never allowed to invoke external MCP servers (N03).
	if botID == "" {
		return "", fmt.Errorf("external MCP tool %q is not available for temporary bots", toolName)
	}

	m.mu.RLock()
	allowFn := m.botAllowlistFn
	userAuthFn := m.userMCPAuthorizerFn
	ms, exists := m.servers[serverName]
	m.mu.RUnlock()
	if !exists {
		return "", fmt.Errorf("mcp server %q not found", serverName)
	}
	if allowFn != nil {
		if !matchesAllowlist(toolName, allowFn(botID)) {
			return "", fmt.Errorf("tool %q is not allowlisted for bot %q", toolName, botID)
		}
	}
	if userID, userRole := UserFromCtx(ctx); userAuthFn != nil && userID != "" {
		if !userAuthFn(userID, userRole, serverName) {
			return "", fmt.Errorf("mcp server %q is not authorized for this user", serverName)
		}
	}

	// 3. Enforce execution approval policy (prompt_each / external_only / yolo / team_lead).
	explicitApproval := ms.requiresApproval["*"] || ms.requiresApproval[rawToolName] || ms.requiresApproval[toolName]
	tr := strings.ToLower(ms.cfg.Transport)
	isExternal := tr == "http" || tr == "streamable_http" || tr == "sse"
	if err := m.enforceExecutionPolicy(ctx, botID, sessionID, toolName, explicitApproval, isExternal, args); err != nil {
		return "", err
	}

	// 4. Execute against the MCP server without implicit blind retries (N05).
	// Retrying automatically after an arbitrary error risks duplicating non-idempotent side effects;
	// operators can explicitly reconnect a crashed server via Settings -> MCP.
	return m.callMCPTool(ctx, ms, rawToolName, args)
}

func (m *Manager) callMCPTool(ctx context.Context, ms *managedServer, rawToolName string, args json.RawMessage) (string, error) {
	var argMap map[string]any
	if len(args) > 0 {
		if err := json.Unmarshal(args, &argMap); err != nil {
			return "", fmt.Errorf("invalid tool arguments JSON: %w", err)
		}
	}
	req := mcptypes.CallToolRequest{}
	req.Params.Name = rawToolName
	req.Params.Arguments = argMap

	res, err := ms.client.CallTool(ctx, req)
	if err != nil {
		return "", fmt.Errorf("mcp tool %s__%s failed: %w", ms.name, rawToolName, err)
	}

	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(mcptypes.TextContent); ok {
			parts = append(parts, tc.Text)
		} else if b, err := json.Marshal(c); err == nil {
			parts = append(parts, string(b))
		}
	}
	out := strings.Join(parts, "\n")
	if res.IsError {
		return "", fmt.Errorf("mcp tool error: %s", out)
	}
	return out, nil
}

func (m *Manager) waitForApproval(ctx context.Context, botID, sessionID, toolName string, args json.RawMessage) error {
	req := &ApprovalRequest{
		ID:         uuid.NewString(),
		SessionID:  sessionID,
		BotID:      botID,
		ToolName:   toolName,
		Args:       args,
		CreatedAt:  time.Now().UTC(),
		DecisionCh: make(chan bool, 1),
	}

	m.mu.Lock()
	m.pendingApprovals[req.ID] = req
	cb := m.onApprovalRequired
	m.mu.Unlock()

	defer func() {
		m.mu.Lock()
		delete(m.pendingApprovals, req.ID)
		m.mu.Unlock()
	}()

	if cb != nil {
		cb(*req)
	}

	select {
	case approved := <-req.DecisionCh:
		if !approved {
			return ErrApprovalDenied
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// GetPendingApprovalSession returns the sessionID owning a pending HITL approval request.
func (m *Manager) GetPendingApprovalSession(approvalID string) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	req, ok := m.pendingApprovals[approvalID]
	if !ok {
		return "", false
	}
	return req.SessionID, true
}

// ListPendingApprovals returns a snapshot of all currently pending HITL approval requests, sorted by CreatedAt.
func (m *Manager) ListPendingApprovals() []ApprovalRequest {
	m.mu.RLock()
	out := make([]ApprovalRequest, 0, len(m.pendingApprovals))
	for _, req := range m.pendingApprovals {
		cp := *req
		cp.DecisionCh = nil
		out = append(out, cp)
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// ResolveApproval unblocks a waiting HITL approval request.
func (m *Manager) ResolveApproval(approvalID string, approved bool) error {
	m.mu.Lock()
	req, ok := m.pendingApprovals[approvalID]
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("approval %q not found or already resolved", approvalID)
	}
	select {
	case req.DecisionCh <- approved:
	default:
	}
	return nil
}

// Close shuts down all connected MCP clients.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.servers {
		if s.client != nil {
			_ = s.client.Close()
		}
	}
	return nil
}
