package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/robfig/cron/v3"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

// Harness provides core runtime capabilities: context compaction, FTS5 memory consolidation,
// cost ledger aggregation, session forking, and per-bot workspace sandboxing.
type Harness struct {
	store         *store.Store
	bots          *bot.Manager
	providers     *provider.Registry
	workspacesDir string
}

func New(st *store.Store, bm *bot.Manager, prov *provider.Registry, workspacesDir string) *Harness {
	return &Harness{
		store:         st,
		bots:          bm,
		providers:     prov,
		workspacesDir: workspacesDir,
	}
}

// RegisterBuiltinTools registers `search_archive`, `workspace_list`, `workspace_read`, and `workspace_write`.
func (h *Harness) RegisterBuiltinTools(mm *mcp.Manager) {
	if mm == nil {
		return
	}

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "search_archive",
		Description: "Search this bot's archived long-term memory facts using SQLite FTS5 full-text search.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"query": {"type": "string", "description": "FTS5 search query"},
				"limit": {"type": "integer", "description": "Max results (default 10)"}
			},
			"required": ["query"]
		}`),
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		hits, err := h.store.SearchMemoryArchive(ctx, botID, in.Query, in.Limit)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(hits)
		return string(b), nil
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "workspace_list",
		Description: "List files and subdirectories inside this session's active workspace directory (or the bot's default sandboxed workspace).",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string", "description": "Optional relative subdirectory path (default '.')"}
			}
		}`),
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Path string `json:"path"`
		}
		if len(args) > 0 {
			_ = json.Unmarshal(args, &in)
		}
		return h.ListSessionFiles(ctx, botID, sessionID, in.Path)
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "workspace_read",
		Description: "Read a file inside this session's active workspace directory (or the bot's default sandboxed workspace).",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {"path": {"type": "string"}},
			"required": ["path"]
		}`),
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		data, err := h.ReadSessionFile(ctx, botID, sessionID, in.Path)
		if err != nil {
			return "", err
		}
		return string(data), nil
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "workspace_write",
		Description: "Write a file inside this session's active workspace directory (or the bot's default sandboxed workspace).",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"path": {"type": "string"},
				"content": {"type": "string"}
			},
			"required": ["path", "content"]
		}`),
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Path    string `json:"path"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		if err := h.WriteSessionFile(ctx, botID, sessionID, in.Path, []byte(in.Content)); err != nil {
			return "", err
		}
		return "ok", nil
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "manage_memory",
		Description: "Populate and manage this bot's persistent long-term MEMORY.md across sessions. Use action='add' to save durable facts/preferences/lessons, 'remove' to delete outdated facts, 'replace' to rewrite MEMORY.md, or 'consolidate' to deduplicate and archive older facts into FTS5 search_archive. Automatically hot-reloads and archives overflow facts when MEMORY.md grows beyond 50 items.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"action": {"type": "string", "enum": ["add", "remove", "replace", "consolidate"], "description": "Memory operation to perform (default: add)"},
				"fact": {"type": "string", "description": "Single durable fact to add (used with action='add')"},
				"facts": {"type": "array", "items": {"type": "string"}, "description": "Multiple durable facts to add (used with action='add')"},
				"match": {"type": "string", "description": "Case-insensitive substring of fact(s) to remove (used with action='remove')"},
				"content": {"type": "string", "description": "Full Markdown content (used with action='replace')"},
				"max_active": {"type": "integer", "description": "Max active facts to keep in MEMORY.md before archiving overflow to FTS5 (default 50)"}
			},
			"required": ["action"]
		}`),
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Action    string   `json:"action"`
			Fact      string   `json:"fact"`
			Facts     []string `json:"facts"`
			Match     string   `json:"match"`
			Content   string   `json:"content"`
			MaxActive int      `json:"max_active"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return h.ManageMemory(ctx, botID, in.Action, in.Fact, in.Facts, in.Match, in.Content, in.MaxActive)
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "upgrade_skills",
		Description: "Self-upgrade this bot's SKILLS.md by appending a new reusable playbook/skill or refining the entire SKILLS.md file. Hot-reloads immediately for future turns.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"mode": {"type": "string", "enum": ["append", "replace"], "description": "append (default) adds a new skill section; replace rewrites SKILLS.md"},
				"title": {"type": "string", "description": "Title of the new skill (used in append mode)"},
				"content": {"type": "string", "description": "Markdown playbook content"}
			},
			"required": ["content"]
		}`),
	}, true, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Mode    string `json:"mode"`
			Title   string `json:"title"`
			Content string `json:"content"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return h.UpgradeSkills(botID, in.Mode, in.Title, in.Content)
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "upgrade_heartbeat",
		Description: "Self-upgrade this bot's HEARTBEAT.md by adding a new recurring cron task or replacing HEARTBEAT.md. Validates cron syntax and immediately syncs the live scheduler.",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"mode": {"type": "string", "enum": ["add", "replace"], "description": "add (default) appends a new scheduled task; replace rewrites HEARTBEAT.md"},
				"name": {"type": "string", "description": "Task name (required in add mode)"},
				"schedule": {"type": "string", "description": "5-field cron expression (e.g. '0 9 * * *') or descriptor (e.g. '@every 30m')"},
				"jitter_minutes": {"type": "integer", "description": "Optional randomized jitter in minutes (default 0)"},
				"prompt": {"type": "string", "description": "Instruction to execute when this heartbeat fires"},
				"content": {"type": "string", "description": "Full Markdown content (used only in replace mode)"}
			}
		}`),
	}, true, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Mode          string `json:"mode"`
			Name          string `json:"name"`
			Schedule      string `json:"schedule"`
			JitterMinutes int    `json:"jitter_minutes"`
			Prompt        string `json:"prompt"`
			Content       string `json:"content"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return h.UpgradeHeartbeat(botID, in.Mode, in.Name, in.Schedule, in.JitterMinutes, in.Prompt, in.Content)
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "run_python",
		Description: "Execute a Python snippet inside the session's active workspace directory (requires approval unless YOLO mode is enabled by an admin).",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"code": {"type": "string", "description": "Python code to execute"}
			},
			"required": ["code"]
		}`),
	}, true, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return h.RunPython(ctx, botID, sessionID, in.Code)
	})

	mm.RegisterBuiltin(provider.ToolDefinition{
		Name:        "read_session_history",
		Description: "Read the full transcript of another past session belonging to this bot/team and user (especially useful in Meta Sessions to inspect details from earlier sessions).",
		Parameters: json.RawMessage(`{
			"type": "object",
			"properties": {
				"session_id": {"type": "string", "description": "The ID of the past session to inspect"},
				"max_messages": {"type": "integer", "description": "Maximum number of recent messages to return (default 40)"}
			},
			"required": ["session_id"]
		}`),
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var in struct {
			SessionID   string `json:"session_id"`
			MaxMessages int    `json:"max_messages"`
		}
		if err := json.Unmarshal(args, &in); err != nil {
			return "", err
		}
		return h.ReadPeerSessionHistory(ctx, sessionID, in.SessionID, in.MaxMessages)
	})
}

// ReadPeerSessionHistory returns the transcript of targetSessionID if it belongs to the same user
// and bot/team as currentSessionID.
func (h *Harness) ReadPeerSessionHistory(ctx context.Context, currentSessionID, targetSessionID string, maxMessages int) (string, error) {
	if h.store == nil || targetSessionID == "" {
		return "", fmt.Errorf("session_id is required")
	}
	cur, err := h.store.GetSession(ctx, currentSessionID)
	if err != nil {
		return "", fmt.Errorf("current session not found")
	}
	target, err := h.store.GetSession(ctx, targetSessionID)
	if err != nil {
		return "", fmt.Errorf("target session %q not found", targetSessionID)
	}
	// Enforce same-user & same-bot/team isolation.
	curOwner := cur.UserID
	if curOwner == "" {
		curOwner = "superadmin"
	}
	targetOwner := target.UserID
	if targetOwner == "" {
		targetOwner = "superadmin"
	}
	if curOwner != targetOwner {
		return "", fmt.Errorf("access denied to session %q", targetSessionID)
	}
	if cur.BotID != "" && target.BotID != cur.BotID {
		return "", fmt.Errorf("session %q belongs to a different bot", targetSessionID)
	}
	if cur.TeamID != "" && target.TeamID != cur.TeamID {
		return "", fmt.Errorf("session %q belongs to a different team", targetSessionID)
	}

	msgs, err := h.store.ListMessages(ctx, targetSessionID)
	if err != nil {
		return "", err
	}
	if maxMessages <= 0 {
		maxMessages = 40
	}
	if len(msgs) > maxMessages {
		msgs = msgs[len(msgs)-maxMessages:]
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# Session %q (id=%s, kind=%s, updated=%s)\n\n",
		target.Title, target.ID, target.Kind, target.UpdatedAt.Format(time.RFC3339)))
	for _, m := range msgs {
		if m.Role == "tool" {
			continue
		}
		speaker := m.Role
		if m.AuthorName != "" {
			speaker = m.AuthorName
		}
		sb.WriteString(fmt.Sprintf("**%s:** %s\n\n", speaker, m.Content))
	}
	return sb.String(), nil
}

// BuildCrossSessionDigest compiles a concise, cache-aligned overview of all other sessions
// the user has had with the same bot or team, for injection into Meta Sessions.
func (h *Harness) BuildCrossSessionDigest(ctx context.Context, metaSess store.Session) string {
	if h.store == nil {
		return ""
	}
	allSessions, err := h.store.ListSessions(ctx, metaSess.BotID, "")
	if err != nil {
		return ""
	}

	metaOwner := metaSess.UserID
	if metaOwner == "" {
		metaOwner = "superadmin"
	}

	var peers []store.Session
	for _, s := range allSessions {
		if s.ID == metaSess.ID {
			continue
		}
		sOwner := s.UserID
		if sOwner == "" {
			sOwner = "superadmin"
		}
		if sOwner != metaOwner {
			continue
		}
		if metaSess.TeamID != "" && s.TeamID != metaSess.TeamID {
			continue
		}
		peers = append(peers, s)
		if len(peers) >= 20 {
			break
		}
	}

	if len(peers) == 0 {
		return "<meta_session_context>\nYou are in the Meta Session. There are no other past sessions with this user yet.\n</meta_session_context>"
	}

	const maxDigestBytes = 12000
	var sb strings.Builder
	sb.WriteString("<meta_session_context>\n")
	sb.WriteString("You are in the Meta Session, which has awareness of ALL other sessions this user has had with you.\n")
	sb.WriteString("Use `read_session_history(session_id)` if you need the full verbatim transcript of any session below.\n\n")

	for _, p := range peers {
		if sb.Len() >= maxDigestBytes {
			sb.WriteString("... (older sessions omitted; call read_session_history for details)\n")
			break
		}
		sb.WriteString(fmt.Sprintf("## Session %q (id: %s | kind: %s | updated: %s)\n",
			p.Title, p.ID, p.Kind, p.UpdatedAt.Format("2006-01-02 15:04 UTC")))
		msgs, err := h.store.ListMessages(ctx, p.ID)
		if err != nil || len(msgs) == 0 {
			sb.WriteString("  (empty session)\n")
			continue
		}
		// Include up to the last 6 non-tool messages per peer session as a digest.
		var filtered []store.Message
		for _, m := range msgs {
			if m.Role == "user" || m.Role == "assistant" {
				filtered = append(filtered, m)
			}
		}
		if len(filtered) > 6 {
			filtered = filtered[len(filtered)-6:]
		}
		for _, m := range filtered {
			snippet := strings.TrimSpace(m.Content)
			if len(snippet) > 220 {
				snippet = snippet[:220] + "..."
			}
			speaker := m.Role
			if m.AuthorName != "" {
				speaker = m.AuthorName
			}
			sb.WriteString(fmt.Sprintf("  - %s: %s\n", speaker, snippet))
		}
	}
	sb.WriteString("</meta_session_context>")
	return sb.String()
}

// RunPython executes a Python script inside an OS-level sandbox (Windows AppContainer with zero
// network/profile capabilities, or Linux bubblewrap when available) strictly scoped to the
// session's active workspace directory with a 30s timeout.
func (h *Harness) RunPython(ctx context.Context, botID, sessionID, code string) (string, error) {
	if strings.TrimSpace(code) == "" {
		return "", fmt.Errorf("code is required")
	}
	workDir := h.sessionWorkspaceRoot(ctx, botID, sessionID)
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", err
	}
	pyBin, err := exec.LookPath("python")
	if err != nil {
		pyBin, err = exec.LookPath("python3")
		if err != nil {
			return "", fmt.Errorf("python interpreter not found in PATH")
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	return h.runPythonSandboxed(runCtx, botID, workDir, pyBin, code)
}

var heartbeatCronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// ManageMemory lets a bot autonomously add, remove, replace, or consolidate facts in its
// persistent MEMORY.md, automatically archiving overflow facts into SQLite FTS5.
func (h *Harness) ManageMemory(ctx context.Context, botID, action, fact string, facts []string, match, fullContent string, maxActive int) (string, error) {
	if h.bots == nil || botID == "" {
		return "", fmt.Errorf("manage_memory requires a persistent bot")
	}
	rt, ok := h.bots.Get(botID)
	if !ok {
		return "", fmt.Errorf("bot %q not found", botID)
	}
	if maxActive <= 0 {
		maxActive = 50
	}
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		action = "add"
	}

	switch action {
	case "add":
		var incoming []string
		if s := strings.TrimSpace(fact); s != "" {
			incoming = append(incoming, s)
		}
		for _, f := range facts {
			if s := strings.TrimSpace(f); s != "" {
				incoming = append(incoming, s)
			}
		}
		if len(incoming) == 0 {
			return "", fmt.Errorf("fact or facts is required for action='add'")
		}

		existingLines := strings.Split(rt.Snapshot().Memory, "\n")
		seen := make(map[string]bool)
		var active []string
		for _, raw := range existingLines {
			trimmed := strings.TrimSpace(raw)
			if !strings.HasPrefix(trimmed, "- ") {
				continue
			}
			norm := strings.ToLower(trimmed)
			if !seen[norm] {
				seen[norm] = true
				active = append(active, trimmed)
			}
		}

		added := 0
		for _, item := range incoming {
			clean := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(item), "- "))
			clean = strings.ReplaceAll(clean, "\r", " ")
			clean = strings.ReplaceAll(clean, "\n", " ")
			if clean == "" {
				continue
			}
			bullet := "- " + clean
			norm := strings.ToLower(bullet)
			if seen[norm] {
				continue
			}
			seen[norm] = true
			active = append(active, bullet)
			added++
		}

		updated := "# Memory\n\n" + strings.Join(active, "\n") + "\n"
		if _, err := h.bots.UpdateFile(botID, "MEMORY.md", updated); err != nil {
			return "", err
		}

		archived := 0
		if len(active) > maxActive && h.store != nil {
			if n, err := h.ConsolidateMemory(ctx, botID, maxActive); err == nil {
				archived = n
			}
		}
		return fmt.Sprintf("Saved %d new fact(s) to MEMORY.md for bot %q (active: %d, archived to FTS5: %d).", added, botID, min(len(active), maxActive), archived), nil

	case "remove":
		needle := strings.ToLower(strings.TrimSpace(match))
		if needle == "" {
			return "", fmt.Errorf("match is required for action='remove'")
		}
		existingLines := strings.Split(rt.Snapshot().Memory, "\n")
		var kept []string
		removed := 0
		for _, raw := range existingLines {
			trimmed := strings.TrimSpace(raw)
			if !strings.HasPrefix(trimmed, "- ") {
				continue
			}
			if strings.Contains(strings.ToLower(trimmed), needle) {
				removed++
				continue
			}
			kept = append(kept, trimmed)
		}
		updated := "# Memory\n\n"
		if len(kept) > 0 {
			updated += strings.Join(kept, "\n") + "\n"
		}
		if _, err := h.bots.UpdateFile(botID, "MEMORY.md", updated); err != nil {
			return "", err
		}
		return fmt.Sprintf("Removed %d matching fact(s) from MEMORY.md for bot %q (remaining: %d).", removed, botID, len(kept)), nil

	case "replace":
		body := strings.TrimSpace(fullContent)
		if body == "" {
			return "", fmt.Errorf("content is required for action='replace'")
		}
		if _, err := h.bots.UpdateFile(botID, "MEMORY.md", body+"\n"); err != nil {
			return "", err
		}
		return fmt.Sprintf("Replaced MEMORY.md and hot-reloaded for bot %q.", botID), nil

	case "consolidate":
		archived, err := h.ConsolidateMemory(ctx, botID, maxActive)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("Consolidated MEMORY.md for bot %q (%d older fact(s) archived to FTS5).", botID, archived), nil

	default:
		return "", fmt.Errorf("unsupported action %q (expected add, remove, replace, or consolidate)", action)
	}
}

// UpgradeSkills lets a bot autonomously append or refine its own SKILLS.md and hot-reload immediately.
func (h *Harness) UpgradeSkills(botID, mode, title, content string) (string, error) {
	if h.bots == nil || botID == "" {
		return "", fmt.Errorf("upgrade_skills requires a persistent bot")
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return "", fmt.Errorf("content is required")
	}
	rt, ok := h.bots.Get(botID)
	if !ok {
		return "", fmt.Errorf("bot %q not found", botID)
	}

	var updated string
	if strings.EqualFold(mode, "replace") {
		updated = content + "\n"
	} else {
		existing := strings.TrimRight(rt.Snapshot().Skills, "\r\n")
		if existing == "" {
			existing = "# Skills"
		}
		heading := strings.TrimSpace(title)
		if heading == "" {
			heading = "Learned Skill (" + time.Now().UTC().Format("2006-01-02") + ")"
		}
		updated = fmt.Sprintf("%s\n\n## %s\n%s\n", existing, heading, content)
	}

	if _, err := h.bots.UpdateFile(botID, "SKILLS.md", updated); err != nil {
		return "", err
	}
	return fmt.Sprintf("SKILLS.md upgraded and hot-reloaded for bot %q.", botID), nil
}

// UpgradeHeartbeat lets a bot autonomously add a validated cron task or rewrite its own HEARTBEAT.md.
func (h *Harness) UpgradeHeartbeat(botID, mode, name, schedule string, jitterMinutes int, prompt, fullContent string) (string, error) {
	if h.bots == nil || botID == "" {
		return "", fmt.Errorf("upgrade_heartbeat requires a persistent bot")
	}
	rt, ok := h.bots.Get(botID)
	if !ok {
		return "", fmt.Errorf("bot %q not found", botID)
	}

	var updated string
	if strings.EqualFold(mode, "replace") {
		fullContent = strings.TrimSpace(fullContent)
		if fullContent == "" {
			return "", fmt.Errorf("content is required in replace mode")
		}
		updated = fullContent + "\n"
	} else {
		name = strings.TrimSpace(name)
		schedule = strings.TrimSpace(schedule)
		prompt = strings.TrimSpace(prompt)
		if name == "" || schedule == "" || prompt == "" {
			return "", fmt.Errorf("name, schedule, and prompt are required in add mode")
		}
		if _, err := heartbeatCronParser.Parse(schedule); err != nil {
			return "", fmt.Errorf("invalid cron schedule %q: %w", schedule, err)
		}
		if jitterMinutes < 0 {
			jitterMinutes = 0
		}
		existing := strings.TrimRight(rt.Snapshot().Heartbeat, "\r\n")
		if existing == "" {
			existing = "# Heartbeat"
		}
		block := fmt.Sprintf("## %s\n- schedule: `%s`\n- jitter_minutes: %d\n- prompt: %s", name, schedule, jitterMinutes, prompt)
		updated = existing + "\n\n" + block + "\n"
	}

	if _, err := h.bots.UpdateFile(botID, "HEARTBEAT.md", updated); err != nil {
		return "", err
	}
	return fmt.Sprintf("HEARTBEAT.md upgraded and synced to live cron scheduler for bot %q.", botID), nil
}

// ResolveSandboxedPath jails relPath strictly within ~/.tiamat/workspaces/<botID>/.
func (h *Harness) ResolveSandboxedPath(botID, relPath string) (string, error) {
	if botID == "" {
		botID = "default"
	}
	return resolveUnderRoot(filepath.Join(h.workspacesDir, botID), relPath)
}

func resolveUnderRoot(root, relPath string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(realRoot)
	if err != nil {
		return "", err
	}
	target := filepath.Join(absRoot, filepath.Clean("/"+relPath))
	// Resolve parent symlinks (handles newly-created files whose parent is a symlink)
	parentDir := filepath.Dir(target)
	if resolvedParent, err := filepath.EvalSymlinks(parentDir); err == nil {
		target = filepath.Join(resolvedParent, filepath.Base(target))
	}
	// Resolve target symlink if it already exists
	if resolvedTarget, err := filepath.EvalSymlinks(target); err == nil {
		target = resolvedTarget
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q escapes workspace sandbox", relPath)
	}
	return absTarget, nil
}

func (h *Harness) sessionWorkspaceRoot(ctx context.Context, botID, sessionID string) string {
	if sessionID != "" && h.store != nil {
		if sess, err := h.store.GetSession(ctx, sessionID); err == nil && strings.TrimSpace(sess.WorkspaceDir) != "" {
			return sess.WorkspaceDir
		}
	}
	if botID == "" {
		botID = "default"
	}
	return filepath.Join(h.workspacesDir, botID)
}

func (h *Harness) ReadSessionFile(ctx context.Context, botID, sessionID, relPath string) ([]byte, error) {
	p, err := resolveUnderRoot(h.sessionWorkspaceRoot(ctx, botID, sessionID), relPath)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// ListSessionFiles lists files and subdirectories strictly within the session's workspace root.
func (h *Harness) ListSessionFiles(ctx context.Context, botID, sessionID, relPath string) (string, error) {
	relPath = strings.TrimSpace(relPath)
	if relPath == "" {
		relPath = "."
	}
	root := h.sessionWorkspaceRoot(ctx, botID, sessionID)
	target, err := resolveUnderRoot(root, relPath)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return "", err
	}
	type item struct {
		Name  string `json:"name"`
		IsDir bool   `json:"is_dir"`
		Size  int64  `json:"size,omitempty"`
	}
	out := make([]item, 0, len(entries))
	for _, e := range entries {
		if len(out) >= 200 {
			break
		}
		it := item{Name: e.Name(), IsDir: e.IsDir()}
		if !e.IsDir() {
			if info, statErr := e.Info(); statErr == nil {
				it.Size = info.Size()
			}
		}
		out = append(out, it)
	}
	b, _ := json.Marshal(out)
	return string(b), nil
}

// NormalizeSessionRelPath resolves rawPath (relative or absolute) strictly within the session's
// workspace root and returns its clean forward-slash relative path.
func (h *Harness) NormalizeSessionRelPath(ctx context.Context, botID, sessionID, rawPath string) (string, error) {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return "", fmt.Errorf("path is required")
	}
	root := h.sessionWorkspaceRoot(ctx, botID, sessionID)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(realRoot)
	if err != nil {
		return "", err
	}
	relInput := rawPath
	if filepath.IsAbs(rawPath) {
		rel, err := filepath.Rel(absRoot, rawPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("path %q escapes workspace sandbox", rawPath)
		}
		relInput = rel
	}
	resolved, err := resolveUnderRoot(root, relInput)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path %q escapes workspace sandbox", rawPath)
	}
	return filepath.ToSlash(rel), nil
}

func (h *Harness) WriteSessionFile(ctx context.Context, botID, sessionID, relPath string, data []byte) error {
	p, err := resolveUnderRoot(h.sessionWorkspaceRoot(ctx, botID, sessionID), relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

func (h *Harness) WriteSandboxedFile(botID, relPath string, data []byte) error {
	p, err := h.ResolveSandboxedPath(botID, relPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

func (h *Harness) ReadSandboxedFile(botID, relPath string) ([]byte, error) {
	p, err := h.ResolveSandboxedPath(botID, relPath)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// EstimateTokens provides a fast ~4 chars/token heuristic for compaction checks.
func EstimateTokens(msgs []provider.Message) int {
	chars := 0
	for _, m := range msgs {
		chars += len(m.Content)
	}
	return chars / 4
}

// PruneToolOutputs implements Batched Rolling Tool-Output Pruning to minimize token bloat
// while preserving LLM prompt-cache prefix hits across turns.
//
//   - keepRecentTools: number of most-recent tool outputs to keep in full (default 2).
//   - batchInterval: number of tool outputs accumulated before advancing the pruning boundary (default 6).
//
// Between batch boundaries, the pruned prefix remains byte-for-byte identical so providers
// serve cached input tokens; once a full batch accumulates, older tool outputs are swapped
// for compact stubs while leaving all assistant and user messages untouched.
func (h *Harness) PruneToolOutputs(msgs []provider.Message, keepRecentTools, batchInterval int) ([]provider.Message, int) {
	if keepRecentTools <= 0 {
		keepRecentTools = 2
	}
	if batchInterval <= 0 {
		batchInterval = 6
	}

	var toolIndices []int
	for i, m := range msgs {
		if m.Role == "tool" {
			toolIndices = append(toolIndices, i)
		}
	}

	eligible := len(toolIndices) - keepRecentTools
	if eligible < batchInterval {
		return msgs, 0
	}

	// Quantize the pruning boundary to multiples of batchInterval so the prefix stays stable across turns.
	pruneCount := (eligible / batchInterval) * batchInterval
	if pruneCount <= 0 {
		return msgs, 0
	}

	out := make([]provider.Message, len(msgs))
	copy(out, msgs)

	pruned := 0
	for k := 0; k < pruneCount; k++ {
		idx := toolIndices[k]
		raw := out[idx].Content
		if len(raw) <= 200 {
			continue
		}
		lines := strings.Count(raw, "\n") + 1
		out[idx].Content = fmt.Sprintf(
			"[Tool output pruned to optimize tokens — original: %d chars, %d lines. Key facts remain in subsequent assistant messages.]",
			len(raw), lines,
		)
		pruned++
	}
	return out, pruned
}

// AttachDynamicContext appends volatile per-turn context (timestamp, live MEMORY.md)
// to the latest user message in a shallow copy of msgs, keeping the system prompt and
// earlier conversation history 100% static and cache-aligned.
func AttachDynamicContext(msgs []provider.Message, dynamicCtx string) []provider.Message {
	dynamicCtx = strings.TrimSpace(dynamicCtx)
	if dynamicCtx == "" || len(msgs) == 0 {
		return msgs
	}
	out := make([]provider.Message, len(msgs))
	copy(out, msgs)
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role == "user" {
			out[i].Content = out[i].Content + "\n\n" + dynamicCtx
			return out
		}
	}
	return append(out, provider.Message{Role: "user", Content: dynamicCtx})
}

// CompactMessages summarizes older turns when token usage exceeds 75% of contextWindow.
// Keeps the most recent keepRecent messages intact and folds earlier messages into a compact summary.
func (h *Harness) CompactMessages(msgs []provider.Message, contextWindow int, keepRecent int) ([]provider.Message, bool) {
	if contextWindow <= 0 {
		contextWindow = 128000
	}
	if keepRecent <= 0 {
		keepRecent = 6
	}
	threshold := int(float64(contextWindow) * 0.75)
	if EstimateTokens(msgs) <= threshold || len(msgs) <= keepRecent {
		return msgs, false
	}

	cutoff := len(msgs) - keepRecent
	older := msgs[:cutoff]
	recent := msgs[cutoff:]

	var summary strings.Builder
	summary.WriteString("[Compacted Conversation Summary]\n")
	for _, m := range older {
		snippet := strings.TrimSpace(m.Content)
		if len(snippet) > 160 {
			snippet = snippet[:160] + "..."
		}
		summary.WriteString(fmt.Sprintf("- %s: %s\n", m.Role, snippet))
	}

	compacted := make([]provider.Message, 0, len(recent)+1)
	compacted = append(compacted, provider.Message{
		Role:    "system",
		Content: summary.String(),
	})
	compacted = append(compacted, recent...)
	return compacted, true
}

// ConsolidateMemory deduplicates a bot's MEMORY.md and archives excess older facts into SQLite FTS5.
func (h *Harness) ConsolidateMemory(ctx context.Context, botID string, maxActiveFacts int) (archivedCount int, err error) {
	if maxActiveFacts <= 0 {
		maxActiveFacts = 50
	}
	rt, ok := h.bots.Get(botID)
	if !ok {
		return 0, fmt.Errorf("bot %q not found", botID)
	}
	snap := rt.Snapshot()
	lines := strings.Split(snap.Memory, "\n")

	seen := make(map[string]bool)
	var facts []string
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if !strings.HasPrefix(trimmed, "- ") {
			continue
		}
		norm := strings.ToLower(trimmed)
		if seen[norm] {
			continue
		}
		seen[norm] = true
		facts = append(facts, trimmed)
	}

	if len(facts) <= maxActiveFacts {
		// Still write deduplicated memory back if duplicates were removed.
		newMem := "# Memory\n\n" + strings.Join(facts, "\n") + "\n"
		if newMem != snap.Memory && len(facts) > 0 {
			_, err = h.bots.UpdateFile(botID, "MEMORY.md", newMem)
		}
		return 0, err
	}

	toArchive := facts[:len(facts)-maxActiveFacts]
	toKeep := facts[len(facts)-maxActiveFacts:]

	for _, f := range toArchive {
		factText := strings.TrimPrefix(f, "- ")
		if err := h.store.ArchiveMemoryFact(ctx, botID, factText); err != nil {
			return archivedCount, err
		}
		archivedCount++
	}

	newMem := "# Memory\n\n" + strings.Join(toKeep, "\n") + "\n"
	if _, err := h.bots.UpdateFile(botID, "MEMORY.md", newMem); err != nil {
		return archivedCount, err
	}
	return archivedCount, nil
}

// ForkSession creates a new session branched from parentSessionID up to upToMessageID (inclusive).
// It validates upToMessageID if provided (N14) and copies referenced session attachments to the
// forked session directory while rewriting their URLs (K04).
func (h *Harness) ForkSession(ctx context.Context, parentSessionID, upToMessageID, newTitle, ownerUserID string) (store.Session, error) {
	parent, err := h.store.GetSession(ctx, parentSessionID)
	if err != nil {
		return store.Session{}, err
	}
	msgs, err := h.store.ListMessages(ctx, parentSessionID)
	if err != nil {
		return store.Session{}, err
	}

	toCopy := msgs
	if upToMessageID != "" {
		pivotIdx := -1
		for i, m := range msgs {
			if m.ID == upToMessageID {
				pivotIdx = i
				break
			}
		}
		if pivotIdx < 0 {
			return store.Session{}, fmt.Errorf("message %q not found in session %q", upToMessageID, parentSessionID)
		}
		toCopy = msgs[:pivotIdx+1]
	}

	if newTitle == "" {
		baseTitle := strings.TrimSuffix(parent.Title, " — Meta Session")
		newTitle = baseTitle + " (Branch)"
	}
	if ownerUserID == "" {
		ownerUserID = parent.UserID
	}
	// Branched sessions are always regular sessions, never Meta Sessions.
	forkKind := parent.Kind
	switch forkKind {
	case "meta_bot":
		forkKind = "bot_chat"
	case "meta_team":
		forkKind = "team"
	}
	forked, err := h.store.CreateSession(ctx, store.Session{
		Kind:            forkKind,
		BotID:           parent.BotID,
		TeamID:          parent.TeamID,
		UserID:          ownerUserID,
		WorkspaceDir:    parent.WorkspaceDir,
		Title:           newTitle,
		ParentSessionID: parent.ID,
	})
	if err != nil {
		return store.Session{}, err
	}

	attachmentsRoot := filepath.Join(filepath.Dir(h.workspacesDir), "attachments")
	parentAttDir := filepath.Join(attachmentsRoot, parentSessionID)
	forkedAttDir := filepath.Join(attachmentsRoot, forked.ID)
	copiedAtts := make(map[string]bool)

	for _, m := range toCopy {
		attJSON := m.AttachmentsJSON
		if strings.TrimSpace(attJSON) != "" {
			var attList []map[string]any
			if err := json.Unmarshal([]byte(attJSON), &attList); err == nil && len(attList) > 0 {
				changed := false
				for _, entry := range attList {
					attID, _ := entry["id"].(string)
					if attID == "" || strings.ContainsAny(attID, `/\`) || strings.Contains(attID, "..") {
						continue
					}
					if !copiedAtts[attID] {
						srcPath := filepath.Join(parentAttDir, attID)
						if data, readErr := os.ReadFile(srcPath); readErr == nil {
							if mkErr := os.MkdirAll(forkedAttDir, 0o700); mkErr == nil {
								_ = os.WriteFile(filepath.Join(forkedAttDir, attID), data, 0o600)
							}
						}
						copiedAtts[attID] = true
					}
					entry["url"] = fmt.Sprintf("/api/sessions/%s/attachments/%s", forked.ID, attID)
					changed = true
				}
				if changed {
					if rewritten, mErr := json.Marshal(attList); mErr == nil {
						attJSON = string(rewritten)
					}
				}
			}
		}

		_, err := h.store.AppendMessage(ctx, store.Message{
			SessionID:       forked.ID,
			Role:            m.Role,
			AuthorName:      m.AuthorName,
			Content:         m.Content,
			Reasoning:       m.Reasoning,
			ToolCallsJSON:   m.ToolCallsJSON,
			ToolCallID:      m.ToolCallID,
			AttachmentsJSON: attJSON,
		})
		if err != nil {
			return forked, err
		}
	}
	return forked, nil
}

// LedgerRow summarizes token usage and USD cost per bot and model.
type LedgerRow struct {
	BotID            string  `json:"bot_id"`
	Model            string  `json:"model"`
	Calls            int     `json:"calls"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CachedTokens     int     `json:"cached_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	TotalLatencyMs   int64   `json:"total_latency_ms"`
}

// CostLedger returns aggregated cost and usage metrics across all sessions.
func (h *Harness) CostLedger(ctx context.Context) ([]LedgerRow, error) {
	rows, err := h.store.DB().QueryContext(ctx, `
		SELECT COALESCE(bot_id,'default'), COALESCE(model,''), COUNT(*),
		       COALESCE(SUM(prompt_tokens),0), COALESCE(SUM(completion_tokens),0),
		       COALESCE(SUM(cached_tokens),0), COALESCE(SUM(cost_usd),0),
		       COALESCE(SUM(latency_ms),0)
		FROM traces
		WHERE kind IN ('llm_call', 'swarm_agent')
		GROUP BY COALESCE(bot_id,'default'), COALESCE(model,'')
		ORDER BY SUM(cost_usd) DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LedgerRow
	for rows.Next() {
		var r LedgerRow
		if err := rows.Scan(&r.BotID, &r.Model, &r.Calls, &r.PromptTokens,
			&r.CompletionTokens, &r.CachedTokens, &r.CostUSD, &r.TotalLatencyMs); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
