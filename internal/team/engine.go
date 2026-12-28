package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"
	"gopkg.in/yaml.v3"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

// TeamConfig defines a persistent group of 2+ bots collaborating in Leader or Leaderless mode.
type TeamConfig struct {
	ID           string   `yaml:"id" json:"id"`
	Name         string   `yaml:"name" json:"name"`
	OwnerID      string   `yaml:"owner_id,omitempty" json:"owner_id,omitempty"`
	Visibility   string   `yaml:"visibility,omitempty" json:"visibility,omitempty"` // "private" | "public" | "shared"
	SharedWith   []string `yaml:"shared_with,omitempty" json:"shared_with,omitempty"`
	Mode         string   `yaml:"mode" json:"mode"` // "leader" | "leaderless"
	LeaderBotID  string   `yaml:"leader_bot_id,omitempty" json:"leader_bot_id,omitempty"`
	MemberBotIDs []string `yaml:"member_bot_ids" json:"member_bot_ids"`
	MaxTurns     int      `yaml:"max_turns,omitempty" json:"max_turns,omitempty"`
}

// EventPublisher emits SSE events (team_handoff, avatar_state, content_delta, message_saved).
type EventPublisher func(sessionID string, eventType string, data any)

// Engine manages Team definitions and executes multi-bot TeamSessions.
type Engine struct {
	teamsPath string
	mu        sync.RWMutex
	teams     map[string]TeamConfig
	store     *store.Store
	bots      *bot.Manager
	providers *provider.Registry
	mcp       *mcp.Manager
	publish   EventPublisher
}

// TurnInput carries the full hydrated user turn (including attachments and workspace path)
// so both Team Leaders and delegated teammates have full access to session context.
type TurnInput struct {
	Prompt          string
	Parts           []provider.ContentPart
	WorkspaceDir    string
	AttachmentNames []string
}

func NewEngine(homeDir string, st *store.Store, bm *bot.Manager, prov *provider.Registry, publish EventPublisher) (*Engine, error) {
	e := &Engine{
		teamsPath: filepath.Join(homeDir, "teams.yaml"),
		teams:     make(map[string]TeamConfig),
		store:     st,
		bots:      bm,
		providers: prov,
		publish:   publish,
	}
	if err := e.load(); err != nil {
		return nil, err
	}
	return e, nil
}

// SetMCP attaches the shared MCP manager so Team Leaders and delegated teammates can execute
// their authorized built-in (workspace_list, workspace_read, workspace_write, run_python, etc.)
// and external MCP tools inside the session's workspace.
func (e *Engine) SetMCP(mm *mcp.Manager) {
	e.mu.Lock()
	e.mcp = mm
	e.mu.Unlock()
}

func (e *Engine) load() error {
	data, err := os.ReadFile(e.teamsPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var list []TeamConfig
	if err := yaml.Unmarshal(data, &list); err != nil {
		return err
	}
	e.mu.Lock()
	for _, t := range list {
		e.teams[t.ID] = t
	}
	e.mu.Unlock()
	return nil
}

func (e *Engine) saveLocked() error {
	list := make([]TeamConfig, 0, len(e.teams))
	for _, t := range e.teams {
		list = append(list, t)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	data, err := yaml.Marshal(list)
	if err != nil {
		return err
	}
	return os.WriteFile(e.teamsPath, data, 0o600)
}

func (e *Engine) List() []TeamConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]TeamConfig, 0, len(e.teams))
	for _, t := range e.teams {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (e *Engine) Get(id string) (TeamConfig, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	t, ok := e.teams[id]
	return t, ok
}

func (e *Engine) Upsert(cfg TeamConfig) (TeamConfig, error) {
	cfg.ID = strings.TrimSpace(cfg.ID)
	if cfg.ID == "" {
		return TeamConfig{}, fmt.Errorf("team id is required")
	}
	if cfg.Name == "" {
		cfg.Name = cfg.ID
	}
	if cfg.Mode != "leader" && cfg.Mode != "leaderless" {
		cfg.Mode = "leader"
	}
	if len(cfg.MemberBotIDs) < 2 {
		return TeamConfig{}, fmt.Errorf("a team requires at least 2 member bots")
	}
	if cfg.Mode == "leader" && cfg.LeaderBotID == "" {
		cfg.LeaderBotID = cfg.MemberBotIDs[0]
	}
	if cfg.MaxTurns <= 0 {
		cfg.MaxTurns = 12
	}
	if cfg.Visibility != "public" && cfg.Visibility != "shared" {
		cfg.Visibility = "private"
	}

	e.mu.Lock()
	e.teams[cfg.ID] = cfg
	err := e.saveLocked()
	e.mu.Unlock()
	return cfg, err
}

func (e *Engine) Delete(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.teams[id]; !ok {
		return fmt.Errorf("team %q not found", id)
	}
	delete(e.teams, id)
	return e.saveLocked()
}

// RunTurn executes a user prompt on a TeamSession in either Leader or Leaderless mode.
func (e *Engine) RunTurn(ctx context.Context, sess store.Session, prompt string) (string, error) {
	return e.RunTurnWithInput(ctx, sess, TurnInput{
		Prompt:       prompt,
		WorkspaceDir: sess.WorkspaceDir,
	})
}

// RunTurnWithInput executes a user turn with full attachment and workspace context propagated
// to both the Team Leader and all delegated teammates.
func (e *Engine) RunTurnWithInput(ctx context.Context, sess store.Session, in TurnInput) (string, error) {
	teamCfg, ok := e.Get(sess.TeamID)
	if !ok {
		return "", fmt.Errorf("team %q not found", sess.TeamID)
	}
	if in.WorkspaceDir == "" {
		in.WorkspaceDir = sess.WorkspaceDir
	}
	if teamCfg.Mode == "leaderless" {
		return e.runLeaderless(ctx, sess, teamCfg, in)
	}
	return e.runLeader(ctx, sess, teamCfg, in)
}

func (e *Engine) botTools(ctx context.Context, botID string) []provider.ToolDefinition {
	e.mu.RLock()
	mm := e.mcp
	e.mu.RUnlock()
	if mm == nil {
		return nil
	}
	return mm.ListToolsForContext(ctx, botID)
}

func (e *Engine) executeBotTool(ctx context.Context, sessionID, botID string, tc provider.ToolCall) string {
	e.mu.RLock()
	mm := e.mcp
	e.mu.RUnlock()
	if mm == nil {
		return "Tool execution error: MCP manager unavailable"
	}
	e.emit(sessionID, "tool_start", map[string]any{
		"call_id": tc.ID,
		"name":    tc.Name,
		"args":    tc.Arguments,
	})
	tStart := time.Now()
	result, toolErr := mm.Execute(ctx, botID, sessionID, tc.Name, json.RawMessage(tc.Arguments))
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
	if e.store != nil {
		_, _ = e.store.InsertTrace(ctx, store.Trace{
			SessionID:   sessionID,
			Kind:        "mcp_tool",
			BotID:       botID,
			LatencyMs:   time.Since(tStart).Milliseconds(),
			Status:      status,
			PayloadJSON: string(payloadBytes),
		})
	}
	e.emit(sessionID, "tool_end", map[string]any{
		"call_id": tc.ID,
		"name":    tc.Name,
		"args":    tc.Arguments,
		"result":  result,
		"status":  status,
	})
	return result
}

func workspaceAndAttachmentContext(in TurnInput) string {
	var parts []string
	if strings.TrimSpace(in.WorkspaceDir) != "" {
		parts = append(parts, fmt.Sprintf("Active Session Workspace: %s (use workspace_list, workspace_read, and workspace_write with relative paths inside this workspace).", in.WorkspaceDir))
	}
	if len(in.AttachmentNames) > 0 {
		parts = append(parts, "User attachments provided in this turn: "+strings.Join(in.AttachmentNames, ", "))
	}
	return strings.Join(parts, "\n")
}

// extractInlineAttachments extracts any <attached_file ...>...</attached_file> blocks from the lead prompt
// so delegated teammates can read attached text specs directly alongside their task brief.
func extractInlineAttachments(prompt string) string {
	const openTag = "<attached_file "
	const closeTag = "</attached_file>"
	var blocks []string
	rest := prompt
	for {
		start := strings.Index(rest, openTag)
		if start < 0 {
			break
		}
		rest = rest[start:]
		end := strings.Index(rest, closeTag)
		if end < 0 {
			break
		}
		blocks = append(blocks, rest[:end+len(closeTag)])
		rest = rest[end+len(closeTag):]
	}
	return strings.Join(blocks, "\n\n")
}

// Mode A: Hierarchical Leader with parallel delegate_task, shared Scratchpad, and full workspace/MCP tools.
func (e *Engine) runLeader(ctx context.Context, sess store.Session, teamCfg TeamConfig, in TurnInput) (string, error) {
	leaderID := teamCfg.LeaderBotID
	var teammates []string
	for _, id := range teamCfg.MemberBotIDs {
		if id != leaderID {
			teammates = append(teammates, id)
		}
	}

	delegateTool := provider.ToolDefinition{
		Name:        "delegate_task",
		Description: fmt.Sprintf("Delegate a subtask to a teammate bot (%s). You may call this multiple times in parallel.", strings.Join(teammates, ", ")),
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"bot_id": {"type": "string"},
				"brief": {"type": "string"},
				"context_keys": {"type": "array", "items": {"type": "string"}}
			},
			"required": ["bot_id", "brief"]
		}`),
	}
	scratchpadTool := provider.ToolDefinition{
		Name:        "update_scratchpad",
		Description: "Write or update a key-value entry on the Team's shared Markdown Scratchpad.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"key": {"type": "string"},
				"value": {"type": "string"}
			},
			"required": ["key", "value"]
		}`),
	}

	leaderExtra := fmt.Sprintf(
		"You are the Leader of Team %q. Teammates available for delegation: %s. "+
			"Use delegate_task to assign work (in parallel when possible), update_scratchpad to record shared state, and synthesize a clear final response.",
		teamCfg.Name, strings.Join(teammates, ", "),
	)
	if wsCtx := workspaceAndAttachmentContext(in); wsCtx != "" {
		leaderExtra += "\n\n" + wsCtx
	}

	tools := []provider.ToolDefinition{delegateTool, scratchpadTool}
	seenTools := map[string]bool{"delegate_task": true, "update_scratchpad": true}
	for _, t := range e.botTools(ctx, leaderID) {
		if !seenTools[t.Name] {
			seenTools[t.Name] = true
			tools = append(tools, t)
		}
	}
	toolNames := make([]string, 0, len(tools))
	for _, t := range tools {
		toolNames = append(toolNames, t.Name)
	}
	leaderSys := e.buildBotSystem(leaderID, leaderExtra, toolNames)

	initialUserMsg := provider.Message{Role: "user", Content: in.Prompt, Parts: in.Parts}
	msgs := []provider.Message{initialUserMsg}

	const maxLeaderSteps = 10
	var finalAnswer string

	for step := 0; step < maxLeaderSteps; step++ {
		e.emitAvatar(sess.ID, leaderID, "thinking")
		content, toolCalls, err := e.callBotLLM(ctx, sess.ID, leaderID, leaderSys, msgs, tools, true)
		if err != nil {
			e.emitAvatar(sess.ID, leaderID, "error")
			return "", err
		}
		msgs = append(msgs, provider.Message{Role: "assistant", Content: content, ToolCalls: toolCalls})
		finalAnswer = content

		if len(toolCalls) == 0 {
			break
		}

		// Execute all delegated tasks and workspace/MCP tools in parallel using errgroup!
		toolResults := make([]provider.Message, len(toolCalls))
		g, gctx := errgroup.WithContext(ctx)

		for i, tc := range toolCalls {
			idx := i
			call := tc
			g.Go(func() error {
				switch call.Name {
				case "delegate_task":
					var args struct {
						BotID       string   `json:"bot_id"`
						Brief       string   `json:"brief"`
						ContextKeys []string `json:"context_keys"`
					}
					if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
						toolResults[idx] = provider.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: "invalid args: " + err.Error()}
						return nil
					}
					isMember := false
					for _, mid := range teamCfg.MemberBotIDs {
						if mid == args.BotID {
							isMember = true
							break
						}
					}
					if !isMember {
						toolResults[idx] = provider.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: fmt.Sprintf("error: bot %q is not a member of team %q", args.BotID, teamCfg.ID)}
						return nil
					}
					e.emit(sess.ID, "team_handoff", map[string]any{
						"team_id":  teamCfg.ID,
						"from_bot": leaderID,
						"to_bot":   args.BotID,
						"brief":    args.Brief,
					})
					res, err := e.runTeammateBrief(gctx, sess.ID, args.BotID, args.Brief, args.ContextKeys, in)
					if err != nil {
						res = "Error: " + err.Error()
					}
					toolResults[idx] = provider.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: res}
				case "update_scratchpad":
					var args struct {
						Key   string `json:"key"`
						Value string `json:"value"`
					}
					_ = json.Unmarshal([]byte(call.Arguments), &args)
					_ = e.store.UpsertScratchpad(gctx, store.ScratchpadEntry{
						TeamSessionID: sess.ID,
						Key:           args.Key,
						Value:         args.Value,
						UpdatedBy:     leaderID,
					})
					toolResults[idx] = provider.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: fmt.Sprintf("Scratchpad key %q updated.", args.Key)}
				default:
					res := e.executeBotTool(gctx, sess.ID, leaderID, call)
					toolResults[idx] = provider.Message{Role: "tool", ToolCallID: call.ID, Name: call.Name, Content: res}
				}
				return nil
			})
		}
		_ = g.Wait()
		msgs = append(msgs, toolResults...)
	}

	saved, err := e.store.AppendMessage(ctx, store.Message{
		SessionID:  sess.ID,
		Role:       "assistant",
		AuthorName: leaderID,
		Content:    finalAnswer,
	})
	if err != nil {
		return "", err
	}
	e.emitAvatar(sess.ID, leaderID, "idle")
	e.emit(sess.ID, "message_saved", map[string]any{"message": saved})
	return finalAnswer, nil
}

func (e *Engine) runTeammateBrief(ctx context.Context, sessionID, botID, brief string, contextKeys []string, in TurnInput) (string, error) {
	e.emitAvatar(sessionID, botID, "thinking")
	defer e.emitAvatar(sessionID, botID, "idle")

	var spContext strings.Builder
	if entries, err := e.store.ListScratchpad(ctx, sessionID); err == nil && len(entries) > 0 {
		wanted := make(map[string]bool, len(contextKeys))
		for _, k := range contextKeys {
			wanted[k] = true
		}
		for _, entry := range entries {
			if len(wanted) == 0 || wanted[entry.Key] {
				spContext.WriteString(fmt.Sprintf("## %s\n%s\n\n", entry.Key, entry.Value))
			}
		}
	}

	var promptParts []string
	if spContext.Len() > 0 {
		promptParts = append(promptParts, "Shared Scratchpad:\n"+spContext.String())
	}
	if inlineAtts := extractInlineAttachments(in.Prompt); inlineAtts != "" {
		promptParts = append(promptParts, "Lead Session Attachments:\n"+inlineAtts)
	}
	promptParts = append(promptParts, "Task Brief:\n"+brief)
	userPrompt := strings.Join(promptParts, "\n\n")

	tools := e.botTools(ctx, botID)
	toolNames := make([]string, 0, len(tools))
	for _, t := range tools {
		toolNames = append(toolNames, t.Name)
	}

	extra := "You are contributing to a Team task delegated by your Team Leader. Return a concise, high-signal artifact."
	if wsCtx := workspaceAndAttachmentContext(in); wsCtx != "" {
		extra += "\n\n" + wsCtx
	}
	sys := e.buildBotSystem(botID, extra, toolNames)

	// Forward any image attachments alongside the brief text so delegates can inspect images too.
	var msgParts []provider.ContentPart
	for _, p := range in.Parts {
		if p.Type == "image_url" {
			msgParts = append(msgParts, p)
		}
	}
	userMsg := provider.Message{Role: "user", Content: userPrompt}
	if len(msgParts) > 0 {
		userMsg.Parts = append([]provider.ContentPart{{Type: "text", Text: userPrompt}}, msgParts...)
	}

	msgs := []provider.Message{userMsg}
	const maxDelegateSteps = 10
	var finalContent string

	for step := 0; step < maxDelegateSteps; step++ {
		content, toolCalls, err := e.callBotLLM(ctx, sessionID, botID, sys, msgs, tools, false)
		if err != nil {
			return "", err
		}
		finalContent = content
		msgs = append(msgs, provider.Message{Role: "assistant", Content: content, ToolCalls: toolCalls})
		if len(toolCalls) == 0 || e.mcp == nil {
			break
		}
		for _, tc := range toolCalls {
			res := e.executeBotTool(ctx, sessionID, botID, tc)
			msgs = append(msgs, provider.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				Name:       tc.Name,
				Content:    res,
			})
		}
	}

	_, _ = e.store.AppendMessage(ctx, store.Message{
		SessionID:  sessionID,
		Role:       "assistant",
		AuthorName: botID,
		Content:    finalContent,
	})
	return finalContent, nil
}

var mentionRe = regexp.MustCompile(`@([a-zA-Z0-9_-]+)`)

// Mode B: Decentralized Leaderless turn-based collaboration with max_turns + per-bot cooldown + workspace/MCP tools.
func (e *Engine) runLeaderless(ctx context.Context, sess store.Session, teamCfg TeamConfig, in TurnInput) (string, error) {
	maxTurns := teamCfg.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 12
	}

	memberSet := make(map[string]bool, len(teamCfg.MemberBotIDs))
	for _, m := range teamCfg.MemberBotIDs {
		memberSet[m] = true
	}

	var transcript []string
	transcript = append(transcript, "User: "+in.Prompt)

	lastSpeaker := ""
	nextIdx := 0
	var lastSaved store.Message
	wsCtx := workspaceAndAttachmentContext(in)

	for turn := 0; turn < maxTurns; turn++ {
		speaker := teamCfg.MemberBotIDs[nextIdx%len(teamCfg.MemberBotIDs)]
		// Cooldown: avoid picking the same speaker twice in a row.
		if speaker == lastSpeaker && len(teamCfg.MemberBotIDs) > 1 {
			nextIdx++
			speaker = teamCfg.MemberBotIDs[nextIdx%len(teamCfg.MemberBotIDs)]
		}

		if lastSpeaker != "" {
			e.emit(sess.ID, "team_handoff", map[string]any{
				"team_id":  teamCfg.ID,
				"from_bot": lastSpeaker,
				"to_bot":   speaker,
				"brief":    fmt.Sprintf("Turn %d", turn+1),
			})
		}

		e.emitAvatar(sess.ID, speaker, "thinking")
		tools := e.botTools(ctx, speaker)
		toolNames := make([]string, 0, len(tools))
		for _, t := range tools {
			toolNames = append(toolNames, t.Name)
		}
		extra := fmt.Sprintf(
			"You are collaborating in decentralized Team %q with members: %s. "+
				"Address a teammate using @bot_id to pass the turn, or include CONSENSUS_REACHED when the team has a complete final answer.",
			teamCfg.Name, strings.Join(teamCfg.MemberBotIDs, ", "),
		)
		if wsCtx != "" {
			extra += "\n\n" + wsCtx
		}
		sys := e.buildBotSystem(speaker, extra, toolNames)

		turnText := strings.Join(transcript, "\n\n")
		turnMsg := provider.Message{Role: "user", Content: turnText}
		if turn == 0 && len(in.Parts) > 0 {
			var imgs []provider.ContentPart
			for _, p := range in.Parts {
				if p.Type == "image_url" {
					imgs = append(imgs, p)
				}
			}
			if len(imgs) > 0 {
				turnMsg.Parts = append([]provider.ContentPart{{Type: "text", Text: turnText}}, imgs...)
			}
		}

		turnMsgs := []provider.Message{turnMsg}
		var content string
		for step := 0; step < 8; step++ {
			stepContent, toolCalls, err := e.callBotLLM(ctx, sess.ID, speaker, sys, turnMsgs, tools, true)
			if err != nil {
				e.emitAvatar(sess.ID, speaker, "error")
				return "", err
			}
			content = stepContent
			turnMsgs = append(turnMsgs, provider.Message{Role: "assistant", Content: stepContent, ToolCalls: toolCalls})
			if len(toolCalls) == 0 || e.mcp == nil {
				break
			}
			for _, tc := range toolCalls {
				res := e.executeBotTool(ctx, sess.ID, speaker, tc)
				turnMsgs = append(turnMsgs, provider.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Name,
					Content:    res,
				})
			}
		}
		e.emitAvatar(sess.ID, speaker, "idle")

		saved, err := e.store.AppendMessage(ctx, store.Message{
			SessionID:  sess.ID,
			Role:       "assistant",
			AuthorName: speaker,
			Content:    content,
		})
		if err != nil {
			return "", err
		}
		lastSaved = saved
		transcript = append(transcript, fmt.Sprintf("%s: %s", speaker, content))
		lastSpeaker = speaker

		if strings.Contains(content, "CONSENSUS_REACHED") {
			break
		}

		// Route to @mentioned teammate if valid and not the current speaker; otherwise round-robin.
		routed := false
		for _, match := range mentionRe.FindAllStringSubmatch(content, -1) {
			candidate := match[1]
			if memberSet[candidate] && candidate != speaker {
				for idx, id := range teamCfg.MemberBotIDs {
					if id == candidate {
						nextIdx = idx
						routed = true
						break
					}
				}
				if routed {
					break
				}
			}
		}
		if !routed {
			nextIdx++
		}
	}

	e.emit(sess.ID, "message_saved", map[string]any{"message": lastSaved})
	return lastSaved.Content, nil
}

func (e *Engine) buildBotSystem(botID, extra string, activeTools []string) string {
	if e.bots != nil {
		if rt, ok := e.bots.Get(botID); ok {
			return rt.CompileSystemPrompt(bot.PromptOptions{
				Channel:           "team",
				ActiveTools:       activeTools,
				ExtraInstructions: extra,
			})
		}
	}
	return fmt.Sprintf("You are %s.\n%s", botID, extra)
}

func (e *Engine) callBotLLM(
	ctx context.Context,
	sessionID, botID, system string,
	msgs []provider.Message,
	tools []provider.ToolDefinition,
	streamDeltas bool,
) (string, []provider.ToolCall, error) {
	var provReq, modelReq string
	if e.bots != nil {
		if rt, ok := e.bots.Get(botID); ok {
			snap := rt.Snapshot()
			provReq = snap.Config.Provider
			modelReq = snap.Config.Model
		}
	}
	client, provName, modelID, err := e.providers.Resolve(provReq, modelReq)
	if err != nil {
		return "", nil, err
	}

	start := time.Now()
	stream, err := client.StreamChat(ctx, provider.ChatRequest{
		Model:    modelID,
		System:   system,
		Messages: msgs,
		Tools:    tools,
	})
	if err != nil {
		return "", nil, err
	}

	var buf strings.Builder
	var toolCalls []provider.ToolCall
	var usage *provider.Usage
	answering := false

	for chunk := range stream {
		if chunk.Err != nil {
			return "", nil, chunk.Err
		}
		if chunk.ContentDelta != "" {
			if streamDeltas && !answering {
				answering = true
				e.emitAvatar(sessionID, botID, "answering")
			}
			buf.WriteString(chunk.ContentDelta)
			if streamDeltas {
				e.emit(sessionID, "content_delta", map[string]any{"text": chunk.ContentDelta})
			}
		}
		if len(chunk.ToolCalls) > 0 {
			toolCalls = append(toolCalls, chunk.ToolCalls...)
		}
		if chunk.Usage != nil {
			usage = chunk.Usage
		}
	}

	trace := store.Trace{
		SessionID: sessionID,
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
		trace.CostUSD = e.providers.EstimateCost(provName, modelID, usage)
	}
	_, _ = e.store.InsertTrace(ctx, trace)

	return buf.String(), toolCalls, nil
}

func (e *Engine) emit(sessionID, eventType string, data any) {
	if e.publish != nil && sessionID != "" {
		e.publish(sessionID, eventType, data)
	}
}

func (e *Engine) emitAvatar(sessionID, botID, state string) {
	e.emit(sessionID, "avatar_state", map[string]any{"bot_id": botID, "state": state})
}

// AuthorizeToolCall asks the Team's Leader bot to approve or deny a tool execution
// (used when ExecutionMode == "team_lead").
func (e *Engine) AuthorizeToolCall(ctx context.Context, teamID, sessionID, requestingBotID, toolName, argsJSON string) (bool, string, error) {
	teamCfg, ok := e.Get(teamID)
	if !ok {
		return false, "team not found", fmt.Errorf("team %q not found", teamID)
	}
	leaderID := teamCfg.LeaderBotID
	if leaderID == "" && len(teamCfg.MemberBotIDs) > 0 {
		leaderID = teamCfg.MemberBotIDs[0]
	}
	if leaderID == "" {
		return false, "no team leader configured", fmt.Errorf("no leader for team %q", teamID)
	}

	e.emit(sessionID, "team_handoff", map[string]any{
		"from_bot": requestingBotID,
		"to_bot":   leaderID,
		"brief":    fmt.Sprintf("Requesting authorization for tool %s", toolName),
	})

	sys := e.buildBotSystem(leaderID,
		"You are the Team Leader reviewing a tool execution request from a teammate. "+
			"Respond ONLY with JSON: {\"approved\": true|false, \"reason\": \"short reason\"}. "+
			"Approve safe, task-relevant actions and deny destructive or off-scope actions.", nil)
	prompt := fmt.Sprintf("Teammate %q wants to execute tool %q with arguments:\n%s", requestingBotID, toolName, argsJSON)

	reply, _, err := e.callBotLLM(ctx, sessionID, leaderID, sys, []provider.Message{{Role: "user", Content: prompt}}, nil, false)
	if err != nil {
		return false, err.Error(), err
	}

	var decision struct {
		Approved bool   `json:"approved"`
		Reason   string `json:"reason"`
	}
	trimmed := strings.TrimSpace(reply)
	if s := strings.Index(trimmed, "{"); s >= 0 {
		if end := strings.LastIndex(trimmed, "}"); end > s {
			if err := json.Unmarshal([]byte(trimmed[s:end+1]), &decision); err != nil {
				return false, "invalid leader authorization JSON (fail-closed)", nil
			}
			return decision.Approved, decision.Reason, nil
		}
	}
	return false, "leader authorization response was not valid JSON (fail-closed)", nil
}
