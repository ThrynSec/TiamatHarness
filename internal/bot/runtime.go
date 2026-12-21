package bot

import (
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"gopkg.in/yaml.v3"

	"tiamat-harness/internal/config"
	"tiamat-harness/internal/secrets"
)

var (
	AvatarPalettes = []string{
		"warm_sage", "slate_mist", "soft_terracotta", "muted_lavender", "sand_ochre",
		"dusty_rose", "muted_teal", "tiamat_crimson", "warm_pebble", "moss_olive",
	}
	AvatarHeads = []string{
		"horned", "crowned", "frilled", "wyrm", "hatchling",
		"drake", "serpent", "gargoyle", "hydra", "crystal",
	}
	AvatarEyes = []string{
		"dots", "arcs", "pills", "stars", "halfmoons",
		"hearts", "wink", "cat",
	}
)

// DefaultAvatarForID deterministically derives a palette, dragon head shape, and eye shape from hash(botID).
func DefaultAvatarForID(botID string) config.AvatarConfig {
	h := fnv.New32a()
	_, _ = h.Write([]byte(botID))
	sum := h.Sum32()
	pLen := uint32(len(AvatarPalettes))
	hLen := uint32(len(AvatarHeads))
	return config.AvatarConfig{
		Palette: AvatarPalettes[int(sum%pLen)],
		Head:    AvatarHeads[int((sum/pLen)%hLen)],
		Eyes:    AvatarEyes[int((sum/(pLen*hLen))%uint32(len(AvatarEyes)))],
	}
}

// PromptOptions configures dynamic system prompt compilation.
type PromptOptions struct {
	Channel            string   // e.g. "web", "discord", "heartbeat", "team"
	ActiveTools        []string // namespaced tools available to this bot
	ExtraInstructions  string
	Now                time.Time
}

// BotRuntime holds a persistent bot's parsed Markdown brain and config in memory.
type BotRuntime struct {
	mu       sync.RWMutex
	memoryMu sync.Mutex

	ID        string
	Dir       string
	Config    config.BotConfig
	Soul      string
	Heartbeat string
	Memory    string
	Skills    string
	UpdatedAt time.Time
}

// BotSnapshot is an immutable JSON-safe view of a BotRuntime.
type BotSnapshot struct {
	ID        string           `json:"id"`
	Config    config.BotConfig `json:"config"`
	Soul      string           `json:"soul"`
	Heartbeat string           `json:"heartbeat"`
	Memory    string           `json:"memory"`
	Skills    string           `json:"skills"`
	UpdatedAt time.Time        `json:"updated_at"`
}

func (b *BotRuntime) Snapshot() BotSnapshot {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return BotSnapshot{
		ID:        b.ID,
		Config:    b.Config,
		Soul:      b.Soul,
		Heartbeat: b.Heartbeat,
		Memory:    b.Memory,
		Skills:    b.Skills,
		UpdatedAt: b.UpdatedAt,
	}
}

// CompileSystemPrompt assembles the 100% STATIC prefix (SOUL.md, SKILLS.md, static rules)
// for maximum LLM prompt-cache hit rates. Volatile per-turn data (timestamp, live MEMORY.md)
// is emitted separately by CompileDynamicContext and attached to the latest user turn.
func (b *BotRuntime) CompileSystemPrompt(opts PromptOptions) string {
	b.mu.RLock()
	cfg := b.Config
	soul := strings.TrimSpace(b.Soul)
	skills := strings.TrimSpace(b.Skills)
	b.mu.RUnlock()

	var sb strings.Builder
	if soul != "" {
		sb.WriteString("# Identity & Soul\n")
		sb.WriteString(soul)
		sb.WriteString("\n\n")
	} else {
		sb.WriteString(fmt.Sprintf("# Identity\nYou are %s (%s), an AI assistant running inside Tiamat Harness.\n\n", cfg.Name, b.ID))
	}

	if skills != "" {
		sb.WriteString("# Skills & Playbooks\n")
		sb.WriteString(skills)
		sb.WriteString("\n\n")
	}

	sb.WriteString("# Rules & Capabilities\n")
	if opts.Channel != "" {
		sb.WriteString(fmt.Sprintf("- Channel: %s\n", opts.Channel))
	}
	if opts.Channel == "discord" {
		sb.WriteString("- Formatting: Keep responses natural, concise, and Discord-friendly. Avoid overly long essays unless asked.\n")
	}
	if len(opts.ActiveTools) > 0 {
		sortedTools := append([]string(nil), opts.ActiveTools...)
		sort.Strings(sortedTools)
		sb.WriteString(fmt.Sprintf("- Available Tools: %s\n", strings.Join(sortedTools, ", ")))
		hasSkillUpgrade := false
		hasHbUpgrade := false
		for _, t := range sortedTools {
			if t == "upgrade_skills" {
				hasSkillUpgrade = true
			}
			if t == "upgrade_heartbeat" {
				hasHbUpgrade = true
			}
		}
		if hasSkillUpgrade || hasHbUpgrade {
			sb.WriteString("- Self-Upgrade: You can autonomously evolve your own SKILLS.md (`upgrade_skills`) and recurring HEARTBEAT.md cron schedules (`upgrade_heartbeat`) whenever you learn a reusable workflow or the user asks you to schedule recurring checks.\n")
		}
	}
	if strings.TrimSpace(opts.ExtraInstructions) != "" {
		sb.WriteString("\n")
		sb.WriteString(strings.TrimSpace(opts.ExtraInstructions))
		sb.WriteString("\n")
	}
	return strings.TrimSpace(sb.String())
}

// CompileDynamicContext returns volatile per-turn context (current UTC timestamp + live MEMORY.md)
// meant to be appended to the latest user turn so the system prompt + conversation prefix remain cacheable.
func (b *BotRuntime) CompileDynamicContext(opts PromptOptions) string {
	b.mu.RLock()
	memory := strings.TrimSpace(b.Memory)
	b.mu.RUnlock()

	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	var sb strings.Builder
	sb.WriteString("<runtime_context>\n")
	sb.WriteString(fmt.Sprintf("Current Time (UTC): %s\n", now.Format(time.RFC3339)))
	if memory != "" {
		sb.WriteString("\nLong-Term Memory:\n")
		sb.WriteString(memory)
		sb.WriteString("\n")
	}
	sb.WriteString("</runtime_context>")
	return sb.String()
}

// AppendMemory safely appends a curated fact to MEMORY.md on disk and in memory.
func (b *BotRuntime) AppendMemory(fact string) error {
	fact = strings.TrimSpace(fact)
	if fact == "" {
		return nil
	}
	b.memoryMu.Lock()
	defer b.memoryMu.Unlock()

	memPath := filepath.Join(b.Dir, "MEMORY.md")
	existing, _ := os.ReadFile(memPath)
	content := strings.TrimRight(string(existing), "\r\n")
	line := fmt.Sprintf("- [%s] %s", time.Now().UTC().Format("2006-01-02"), fact)
	if content == "" {
		content = "# Memory\n\n" + line + "\n"
	} else {
		content = content + "\n" + line + "\n"
	}
	if err := os.WriteFile(memPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write MEMORY.md: %w", err)
	}
	b.mu.Lock()
	b.Memory = content
	b.UpdatedAt = time.Now().UTC()
	b.mu.Unlock()
	return nil
}

// Reload reads bot.yaml and the 4 Markdown brain files from disk.
func (b *BotRuntime) Reload() error {
	cfgBytes, err := os.ReadFile(filepath.Join(b.Dir, "bot.yaml"))
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read bot.yaml for %s: %w", b.ID, err)
	}

	var cfg config.BotConfig
	if len(cfgBytes) > 0 {
		if err := yaml.Unmarshal(cfgBytes, &cfg); err != nil {
			return fmt.Errorf("parse bot.yaml for %s: %w", b.ID, err)
		}
	}
	if cfg.ID == "" {
		cfg.ID = b.ID
	}
	if cfg.Name == "" {
		cfg.Name = b.ID
	}
	defAvatar := DefaultAvatarForID(b.ID)
	if cfg.Avatar.Palette == "" {
		cfg.Avatar.Palette = defAvatar.Palette
	}
	if cfg.Avatar.Head == "" {
		cfg.Avatar.Head = defAvatar.Head
	}
	if cfg.Avatar.Eyes == "" {
		cfg.Avatar.Eyes = defAvatar.Eyes
	}

	// Decrypt Discord bot token into memory and auto-migrate legacy plaintext tokens on disk.
	if tok := cfg.Discord.Token; tok != "" {
		if secrets.IsEncrypted(tok) {
			if dec, decErr := secrets.Decrypt(tok); decErr == nil {
				cfg.Discord.Token = dec
			}
		} else {
			if enc, encErr := secrets.Encrypt(tok); encErr == nil {
				diskCfg := cfg
				diskCfg.Discord.Token = enc
				if out, mErr := yaml.Marshal(diskCfg); mErr == nil {
					_ = os.WriteFile(filepath.Join(b.Dir, "bot.yaml"), out, 0o600)
				}
			}
		}
	}

	soul := readOptionalFile(filepath.Join(b.Dir, "SOUL.md"))
	hb := readOptionalFile(filepath.Join(b.Dir, "HEARTBEAT.md"))
	mem := readOptionalFile(filepath.Join(b.Dir, "MEMORY.md"))
	skills := readOptionalFile(filepath.Join(b.Dir, "SKILLS.md"))

	b.mu.Lock()
	b.Config = cfg
	b.Soul = soul
	b.Heartbeat = hb
	b.Memory = mem
	b.Skills = skills
	b.UpdatedAt = time.Now().UTC()
	b.mu.Unlock()
	return nil
}

func readOptionalFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}

// Manager loads, creates, and hot-reloads all bots under ~/.tiamat/bots/.
type Manager struct {
	botsDir    string
	workDir    string
	mu         sync.RWMutex
	bots       map[string]*BotRuntime
	watcher    *fsnotify.Watcher
	stopCh     chan struct{}
	onReload   func(b *BotRuntime)
}

func NewManager(botsDir, workspacesDir string) (*Manager, error) {
	if err := os.MkdirAll(botsDir, 0o700); err != nil {
		return nil, fmt.Errorf("create bots dir: %w", err)
	}
	if workspacesDir != "" {
		if err := os.MkdirAll(workspacesDir, 0o700); err != nil {
			return nil, fmt.Errorf("create workspaces dir: %w", err)
		}
	}
	m := &Manager{
		botsDir: botsDir,
		workDir: workspacesDir,
		bots:    make(map[string]*BotRuntime),
		stopCh:  make(chan struct{}),
	}
	if err := m.LoadAll(); err != nil {
		return nil, err
	}
	return m, nil
}

// SetOnReload registers a callback invoked whenever a bot is loaded or hot-reloaded.
func (m *Manager) SetOnReload(fn func(b *BotRuntime)) {
	m.mu.Lock()
	m.onReload = fn
	m.mu.Unlock()
}

func (m *Manager) LoadAll() error {
	entries, err := os.ReadDir(m.botsDir)
	if err != nil {
		return fmt.Errorf("read bots dir: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := m.loadBotDir(entry.Name()); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) loadBotDir(id string) (*BotRuntime, error) {
	dir := filepath.Join(m.botsDir, id)
	m.mu.Lock()
	rt, ok := m.bots[id]
	if !ok {
		rt = &BotRuntime{ID: id, Dir: dir}
		m.bots[id] = rt
	}
	cb := m.onReload
	m.mu.Unlock()

	if err := rt.Reload(); err != nil {
		return nil, err
	}
	if m.workDir != "" {
		_ = os.MkdirAll(filepath.Join(m.workDir, id), 0o755)
	}
	if m.watcher != nil {
		_ = m.watcher.Add(dir)
	}
	if cb != nil {
		cb(rt)
	}
	return rt, nil
}

// StartWatching starts the fsnotify hot-reload loop for ~/.tiamat/bots/.
func (m *Manager) StartWatching() error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("create fsnotify watcher: %w", err)
	}
	if err := w.Add(m.botsDir); err != nil {
		w.Close()
		return fmt.Errorf("watch bots dir: %w", err)
	}

	m.mu.Lock()
	m.watcher = w
	for _, b := range m.bots {
		_ = w.Add(b.Dir)
	}
	m.mu.Unlock()

	go m.watchLoop()
	return nil
}

func (m *Manager) watchLoop() {
	timers := make(map[string]*time.Timer)
	var tMu sync.Mutex

	scheduleReload := func(botID string) {
		tMu.Lock()
		if existing, ok := timers[botID]; ok {
			existing.Stop()
		}
		timers[botID] = time.AfterFunc(250*time.Millisecond, func() {
			_, _ = m.loadBotDir(botID)
		})
		tMu.Unlock()
	}

	for {
		select {
		case <-m.stopCh:
			tMu.Lock()
			for _, t := range timers {
				t.Stop()
			}
			tMu.Unlock()
			return
		case evt, ok := <-m.watcher.Events:
			if !ok {
				return
			}
			rel, err := filepath.Rel(m.botsDir, evt.Name)
			if err != nil || strings.HasPrefix(rel, "..") {
				continue
			}
			parts := strings.Split(rel, string(filepath.Separator))
			if len(parts) == 0 || parts[0] == "" {
				continue
			}
			botID := parts[0]
			botPath := filepath.Join(m.botsDir, botID)
			info, statErr := os.Stat(botPath)
			if statErr != nil || !info.IsDir() {
				continue
			}
			if evt.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename) != 0 {
				scheduleReload(botID)
			}
		case _, ok := <-m.watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

func (m *Manager) Close() error {
	select {
	case <-m.stopCh:
	default:
		close(m.stopCh)
	}
	if m.watcher != nil {
		return m.watcher.Close()
	}
	return nil
}

func (m *Manager) Get(id string) (*BotRuntime, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.bots[id]
	return b, ok
}

func (m *Manager) List() []BotSnapshot {
	m.mu.RLock()
	out := make([]BotSnapshot, 0, len(m.bots))
	for _, b := range m.bots {
		out = append(out, b.Snapshot())
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

type CreateBotInput struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	OwnerID    string              `json:"owner_id,omitempty"`
	Visibility string              `json:"visibility,omitempty"`
	SharedWith []string            `json:"shared_with,omitempty"`
	Provider   string              `json:"provider,omitempty"`
	Model      string              `json:"model,omitempty"`
	Avatar     config.AvatarConfig `json:"avatar,omitempty"`
	Soul       string              `json:"soul,omitempty"`
	Heartbeat  string              `json:"heartbeat,omitempty"`
	Memory     string              `json:"memory,omitempty"`
	Skills     string              `json:"skills,omitempty"`
}

var allowedBotFiles = map[string]bool{
	"bot.yaml":     true,
	"SOUL.md":      true,
	"HEARTBEAT.md": true,
	"MEMORY.md":    true,
	"SKILLS.md":    true,
}

func (m *Manager) CreateBot(in CreateBotInput) (*BotRuntime, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" || strings.ContainsAny(id, `/\..`) {
		return nil, fmt.Errorf("invalid bot id %q", in.ID)
	}
	dir := filepath.Join(m.botsDir, id)
	if _, err := os.Stat(dir); err == nil {
		return nil, fmt.Errorf("bot %q already exists", id)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	av := in.Avatar
	defAv := DefaultAvatarForID(id)
	if av.Palette == "" {
		av.Palette = defAv.Palette
	}
	if av.Head == "" {
		av.Head = defAv.Head
	}
	if av.Eyes == "" {
		av.Eyes = defAv.Eyes
	}

	vis := strings.ToLower(strings.TrimSpace(in.Visibility))
	if vis != "public" && vis != "shared" {
		vis = "private"
	}
	cfg := config.BotConfig{
		ID:         id,
		Name:       name,
		OwnerID:    in.OwnerID,
		Visibility: vis,
		SharedWith: in.SharedWith,
		Provider:   in.Provider,
		Model:      in.Model,
		Avatar:     av,
	}
	cfgBytes, err := yaml.Marshal(cfg)
	if err != nil {
		return nil, err
	}

	soul := in.Soul
	if soul == "" {
		soul = fmt.Sprintf("# %s\n\nYou are %s, a thoughtful, calm, and capable AI companion.\n", name, name)
	}
	hb := in.Heartbeat
	if hb == "" {
		hb = "# Heartbeat\n\n<!-- Define recurring cron tasks here -->\n"
	}
	mem := in.Memory
	if mem == "" {
		mem = "# Memory\n\n"
	}
	skills := in.Skills
	if skills == "" {
		skills = "# Skills\n\n"
	}

	files := map[string][]byte{
		"bot.yaml":     cfgBytes,
		"SOUL.md":      []byte(soul),
		"HEARTBEAT.md": []byte(hb),
		"MEMORY.md":    []byte(mem),
		"SKILLS.md":    []byte(skills),
	}
	for fname, data := range files {
		if err := os.WriteFile(filepath.Join(dir, fname), data, 0o600); err != nil {
			return nil, err
		}
	}
	return m.loadBotDir(id)
}

func (m *Manager) UpdateFile(botID, filename, content string) (*BotRuntime, error) {
	if !allowedBotFiles[filename] {
		return nil, fmt.Errorf("file %q is not an editable bot brain file", filename)
	}
	rt, ok := m.Get(botID)
	if !ok {
		return nil, fmt.Errorf("bot %q not found", botID)
	}
	toWrite := []byte(content)
	if filename == "bot.yaml" {
		var parsed config.BotConfig
		if err := yaml.Unmarshal(toWrite, &parsed); err != nil {
			return nil, fmt.Errorf("invalid bot.yaml: %w", err)
		}
		if parsed.Discord.Token != "" && !secrets.IsEncrypted(parsed.Discord.Token) {
			enc, err := secrets.Encrypt(parsed.Discord.Token)
			if err != nil {
				return nil, fmt.Errorf("encrypt discord token: %w", err)
			}
			parsed.Discord.Token = enc
			marshaled, err := yaml.Marshal(parsed)
			if err != nil {
				return nil, err
			}
			toWrite = marshaled
		}
	}
	if err := os.WriteFile(filepath.Join(rt.Dir, filename), toWrite, 0o600); err != nil {
		return nil, err
	}
	return m.loadBotDir(botID)
}

func (m *Manager) DeleteBot(botID string) error {
	m.mu.Lock()
	rt, ok := m.bots[botID]
	if ok {
		delete(m.bots, botID)
	}
	m.mu.Unlock()
	if !ok {
		return fmt.Errorf("bot %q not found", botID)
	}
	return os.RemoveAll(rt.Dir)
}
