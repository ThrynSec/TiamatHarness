package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

// IncomingMessage represents a Discord message (used by both live discordgo events and tests).
type IncomingMessage struct {
	ID         string
	GuildID    string
	ChannelID  string
	AuthorID   string
	AuthorName string
	Content    string
	IsMention  bool
	IsReply    bool
	IsDM       bool
}

// AmbientAction represents the 4 low-friction actions available during periodic ambient reads.
type AmbientAction struct {
	Action    string `json:"action"` // "pass" | "react_emoji" | "reply_or_chime_in" | "update_memory"
	MessageID string `json:"message_id,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	Emoji     string `json:"emoji,omitempty"`
	Content   string `json:"content,omitempty"`
	Fact      string `json:"fact,omitempty"`
}

// Transport abstracts Discord API calls so the adapter works both with live discordgo and mock tests.
type Transport interface {
	SendTyping(channelID string) error
	SendMessage(channelID, content string) error
	ReplyMessage(channelID, messageID, content string) error
	AddReaction(channelID, messageID, emoji string) error
	CreateThread(channelID, messageID, name string) (string, error)
	FetchMessagesAfter(channelID, afterID string, limit int) ([]IncomingMessage, error)
	Close() error
}

type discordGoTransport struct {
	dg *discordgo.Session
}

func (t *discordGoTransport) SendTyping(channelID string) error {
	return t.dg.ChannelTyping(channelID)
}

func (t *discordGoTransport) SendMessage(channelID, content string) error {
	_, err := t.dg.ChannelMessageSend(channelID, content)
	return err
}

func (t *discordGoTransport) ReplyMessage(channelID, messageID, content string) error {
	_, err := t.dg.ChannelMessageSendReply(channelID, content, &discordgo.MessageReference{
		MessageID: messageID,
		ChannelID: channelID,
	})
	return err
}

func (t *discordGoTransport) AddReaction(channelID, messageID, emoji string) error {
	return t.dg.MessageReactionAdd(channelID, messageID, emoji)
}

func (t *discordGoTransport) CreateThread(channelID, messageID, name string) (string, error) {
	ch, err := t.dg.MessageThreadStart(channelID, messageID, name, 1440)
	if err != nil {
		return "", err
	}
	return ch.ID, nil
}

func (t *discordGoTransport) FetchMessagesAfter(channelID, afterID string, limit int) ([]IncomingMessage, error) {
	msgs, err := t.dg.ChannelMessages(channelID, limit, "", afterID, "")
	if err != nil {
		return nil, err
	}
	out := make([]IncomingMessage, 0, len(msgs))
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Author == nil || m.Author.Bot {
			continue
		}
		out = append(out, IncomingMessage{
			ID:         m.ID,
			GuildID:    m.GuildID,
			ChannelID:  m.ChannelID,
			AuthorID:   m.Author.ID,
			AuthorName: m.Author.Username,
			Content:    m.Content,
		})
	}
	return out, nil
}

func (t *discordGoTransport) Close() error {
	return t.dg.Close()
}

type debounceBucket struct {
	timer    *time.Timer
	messages []IncomingMessage
}

// BotAdapter manages one persistent Bot's organic Discord presence (Reactive + Ambient + Trust Tiers).
type BotAdapter struct {
	mu          sync.Mutex
	botRT       *bot.BotRuntime
	store       *store.Store
	providers   *provider.Registry
	transport   Transport
	muted       bool
	buckets     map[string]*debounceBucket // key: channelID:authorID
	lastReadID  map[string]string          // channelID -> last_read_message_id
	dailyCount  int
	dailyReset  time.Time
}

func NewBotAdapter(rt *bot.BotRuntime, st *store.Store, prov *provider.Registry, tr Transport) *BotAdapter {
	cfg := rt.Snapshot().Config.Discord
	return &BotAdapter{
		botRT:      rt,
		store:      st,
		providers:  prov,
		transport:  tr,
		muted:      cfg.Muted,
		buckets:    make(map[string]*debounceBucket),
		lastReadID: make(map[string]string),
		dailyReset: time.Now().UTC().Truncate(24 * time.Hour),
	}
}

// ConnectLive opens a live discordgo WebSocket session for the bot using bot.yaml token_env/token.
func ConnectLive(rt *bot.BotRuntime, st *store.Store, prov *provider.Registry) (*BotAdapter, error) {
	cfg := rt.Snapshot().Config.Discord
	token := cfg.Token
	if cfg.TokenEnv != "" {
		if v := os.Getenv(cfg.TokenEnv); v != "" {
			token = v
		}
	}
	if token == "" {
		return nil, fmt.Errorf("discord token not configured for bot %q", rt.ID)
	}
	dg, err := discordgo.New("Bot " + token)
	if err != nil {
		return nil, fmt.Errorf("create discordgo session: %w", err)
	}
	dg.Identify.Intents = discordgo.IntentsGuildMessages |
		discordgo.IntentsDirectMessages |
		discordgo.IntentsGuildMessageReactions |
		discordgo.IntentsMessageContent

	adapter := NewBotAdapter(rt, st, prov, &discordGoTransport{dg: dg})
	dg.AddHandler(func(s *discordgo.Session, m *discordgo.MessageCreate) {
		if m.Author == nil || m.Author.Bot {
			return
		}
		isMention := false
		for _, u := range m.Mentions {
			if s.State != nil && s.State.User != nil && u.ID == s.State.User.ID {
				isMention = true
				break
			}
		}
		isReply := m.ReferencedMessage != nil && m.ReferencedMessage.Author != nil &&
			s.State != nil && s.State.User != nil && m.ReferencedMessage.Author.ID == s.State.User.ID
		isDM := m.GuildID == ""

		if isMention || isReply || isDM {
			adapter.HandleReactiveMessage(IncomingMessage{
				ID:         m.ID,
				GuildID:    m.GuildID,
				ChannelID:  m.ChannelID,
				AuthorID:   m.Author.ID,
				AuthorName: m.Author.Username,
				Content:    m.Content,
				IsMention:  isMention,
				IsReply:    isReply,
				IsDM:       isDM,
			})
		}
	})

	if err := dg.Open(); err != nil {
		return nil, fmt.Errorf("open discord gateway: %w", err)
	}
	return adapter, nil
}

func (a *BotAdapter) SetMuted(muted bool) {
	a.mu.Lock()
	a.muted = muted
	a.mu.Unlock()
}

func (a *BotAdapter) IsMuted() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.muted
}

func (a *BotAdapter) Close() error {
	if a.transport != nil {
		return a.transport.Close()
	}
	return nil
}

// IsAdmin checks whether a Discord user ID is listed in bot.yaml discord.admin_user_ids.
func (a *BotAdapter) IsAdmin(userID string) bool {
	cfg := a.botRT.Snapshot().Config.Discord
	for _, id := range cfg.AdminUserIDs {
		if id == userID {
			return true
		}
	}
	return false
}

var discordPrivilegedBuiltins = map[string]bool{
	"run_python":        true,
	"workspace_write":   true,
	"upgrade_skills":    true,
	"upgrade_heartbeat": true,
	"spawn_swarm_agent": true,
}

// CanUseTool enforces Discord Security Trust Tiers:
// Non-admin Discord users are blocked from privileged local_mcp_tools and high-risk built-ins,
// and restricted to safe discord_tools.
func (a *BotAdapter) CanUseTool(userID, toolName string) bool {
	if a.IsAdmin(userID) {
		return true
	}
	cfg := a.botRT.Snapshot().Config.Discord
	for _, local := range cfg.LocalMCPTools {
		if local == toolName || local == "*" || strings.HasPrefix(toolName, local+"__") {
			return false
		}
	}
	if len(cfg.DiscordTools) > 0 {
		for _, safe := range cfg.DiscordTools {
			if safe == toolName || safe == "*" {
				return true
			}
		}
		return false
	}
	// Default-deny namespaced local MCP tools and high-risk host built-ins for non-admin Discord users.
	if discordPrivilegedBuiltins[toolName] {
		return false
	}
	return !strings.Contains(toolName, "__")
}

// HandleReactiveMessage coalesces rapid bursts from the same user before invoking the LLM.
func (a *BotAdapter) HandleReactiveMessage(msg IncomingMessage) {
	if a.IsMuted() {
		return
	}
	cfg := a.botRT.Snapshot().Config.Discord
	debounce := time.Duration(cfg.DebounceMs) * time.Millisecond
	if debounce <= 0 {
		debounce = 2500 * time.Millisecond
	}

	key := msg.ChannelID + ":" + msg.AuthorID
	a.mu.Lock()
	b, ok := a.buckets[key]
	if !ok {
		b = &debounceBucket{}
		a.buckets[key] = b
	}
	b.messages = append(b.messages, msg)
	if b.timer != nil {
		b.timer.Stop()
	}
	b.timer = time.AfterFunc(debounce, func() {
		a.flushBucket(key)
	})
	a.mu.Unlock()
}

func (a *BotAdapter) flushBucket(key string) {
	a.mu.Lock()
	b, ok := a.buckets[key]
	if !ok {
		a.mu.Unlock()
		return
	}
	msgs := b.messages
	delete(a.buckets, key)
	a.mu.Unlock()

	if len(msgs) == 0 || a.IsMuted() {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = a.processReactiveBatch(ctx, msgs)
}

func (a *BotAdapter) processReactiveBatch(ctx context.Context, batch []IncomingMessage) error {
	last := batch[len(batch)-1]
	if a.transport != nil {
		_ = a.transport.SendTyping(last.ChannelID)
	}

	var combined strings.Builder
	for i, m := range batch {
		if i > 0 {
			combined.WriteString("\n")
		}
		combined.WriteString(m.Content)
	}

	sess, err := a.ensureDiscordSession(ctx, last.GuildID, last.ChannelID)
	if err != nil {
		return err
	}

	_, _ = a.store.AppendMessage(ctx, store.Message{
		SessionID:  sess.ID,
		Role:       "user",
		AuthorName: last.AuthorName,
		Content:    combined.String(),
	})

	snap := a.botRT.Snapshot()
	client, _, modelID, err := a.providers.Resolve(snap.Config.Provider, snap.Config.Model)
	if err != nil {
		return err
	}

	history, _ := a.store.ListMessages(ctx, sess.ID)
	chatMsgs := make([]provider.Message, 0, len(history))
	for _, m := range history {
		chatMsgs = append(chatMsgs, provider.Message{Role: m.Role, Content: m.Content, Name: m.AuthorName})
	}

	sys := a.botRT.CompileSystemPrompt(bot.PromptOptions{Channel: "discord"})
	stream, err := client.StreamChat(ctx, provider.ChatRequest{
		Model:    modelID,
		System:   sys,
		Messages: chatMsgs,
	})
	if err != nil {
		return err
	}

	var reply strings.Builder
	for chunk := range stream {
		if chunk.Err != nil {
			return chunk.Err
		}
		reply.WriteString(chunk.ContentDelta)
	}

	replyText := strings.TrimSpace(reply.String())
	if replyText == "" {
		return nil
	}

	_, _ = a.store.AppendMessage(ctx, store.Message{
		SessionID:  sess.ID,
		Role:       "assistant",
		AuthorName: a.botRT.ID,
		Content:    replyText,
	})

	if a.transport != nil {
		chunks := ChunkDiscordMessage(replyText, 1900)
		for i, ch := range chunks {
			if i == 0 && last.ID != "" {
				_ = a.transport.ReplyMessage(last.ChannelID, last.ID, ch)
			} else {
				_ = a.transport.SendMessage(last.ChannelID, ch)
			}
		}
	}
	return nil
}

// RunAmbientRead performs one periodic ambient read of unread messages in channelID.
// Defaults to `pass()` (silent read) and logs a `discord_read` trace visible in the Web UI.
func (a *BotAdapter) RunAmbientRead(ctx context.Context, guildID, channelID string) (AmbientAction, error) {
	if a.IsMuted() || a.transport == nil {
		return AmbientAction{Action: "pass"}, nil
	}

	a.mu.Lock()
	afterID := a.lastReadID[channelID]
	a.mu.Unlock()

	unread, err := a.transport.FetchMessagesAfter(channelID, afterID, 20)
	if err != nil {
		return AmbientAction{}, err
	}
	if len(unread) == 0 {
		return AmbientAction{Action: "pass"}, nil
	}

	a.mu.Lock()
	a.lastReadID[channelID] = unread[len(unread)-1].ID
	a.mu.Unlock()

	sess, err := a.ensureDiscordSession(ctx, guildID, channelID)
	if err != nil {
		return AmbientAction{}, err
	}

	var digest strings.Builder
	digest.WriteString("Recent unread Discord messages:\n")
	for _, m := range unread {
		digest.WriteString(fmt.Sprintf("- [%s] %s: %s\n", m.ID, m.AuthorName, m.Content))
	}
	digest.WriteString("\nChoose ONE JSON action (default to pass if nothing needs your input):\n")
	digest.WriteString(`{"action":"pass"} | {"action":"react_emoji","message_id":"...","emoji":"..."} | {"action":"reply_or_chime_in","message_id":"...","content":"..."} | {"action":"update_memory","fact":"..."}`)

	snap := a.botRT.Snapshot()
	client, _, modelID, err := a.providers.Resolve(snap.Config.Provider, snap.Config.Model)
	if err != nil {
		return AmbientAction{}, err
	}

	stream, err := client.StreamChat(ctx, provider.ChatRequest{
		Model:    modelID,
		System:   a.botRT.CompileSystemPrompt(bot.PromptOptions{Channel: "discord"}),
		Messages: []provider.Message{{Role: "user", Content: digest.String()}},
	})
	if err != nil {
		return AmbientAction{}, err
	}
	var raw strings.Builder
	for chunk := range stream {
		if chunk.Err != nil {
			return AmbientAction{}, chunk.Err
		}
		raw.WriteString(chunk.ContentDelta)
	}

	act := AmbientAction{Action: "pass"}
	trimmed := strings.TrimSpace(raw.String())
	if start := strings.Index(trimmed, "{"); start >= 0 {
		if end := strings.LastIndex(trimmed, "}"); end > start {
			_ = json.Unmarshal([]byte(trimmed[start:end+1]), &act)
		}
	}
	if act.Action == "" {
		act.Action = "pass"
	}

	switch act.Action {
	case "react_emoji":
		if act.MessageID != "" && act.Emoji != "" {
			_ = a.transport.AddReaction(channelID, act.MessageID, act.Emoji)
		}
	case "reply_or_chime_in":
		if a.allowUnsolicited(snap.Config.Discord) && strings.TrimSpace(act.Content) != "" {
			if act.MessageID != "" {
				_ = a.transport.ReplyMessage(channelID, act.MessageID, act.Content)
			} else {
				_ = a.transport.SendMessage(channelID, act.Content)
			}
		} else {
			act.Action = "pass"
		}
	case "update_memory":
		// V-19: Only allow ambient memory writes if an admin participated in the unread batch.
		hasAdmin := false
		for _, m := range unread {
			if a.IsAdmin(m.AuthorID) {
				hasAdmin = true
				break
			}
		}
		if hasAdmin && strings.TrimSpace(act.Fact) != "" {
			_ = a.botRT.AppendMemory(act.Fact)
		} else {
			act.Action = "pass"
		}
	default:
		act.Action = "pass"
	}

	payload, _ := json.Marshal(map[string]any{
		"action":       act.Action,
		"unread_count": len(unread),
		"channel_id":   channelID,
	})
	_, _ = a.store.InsertTrace(ctx, store.Trace{
		SessionID:   sess.ID,
		Kind:        "discord_read",
		BotID:       a.botRT.ID,
		Model:       modelID,
		Status:      "ok",
		PayloadJSON: string(payload),
	})

	return act, nil
}

func (a *BotAdapter) allowUnsolicited(cfg config.DiscordBotConfig) bool {
	maxPerDay := cfg.MaxUnsolicitedPerDay
	if maxPerDay <= 0 {
		maxPerDay = 6
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	today := time.Now().UTC().Truncate(24 * time.Hour)
	if today.After(a.dailyReset) {
		a.dailyReset = today
		a.dailyCount = 0
	}
	if a.dailyCount >= maxPerDay {
		return false
	}
	a.dailyCount++
	return true
}

func (a *BotAdapter) ensureDiscordSession(ctx context.Context, guildID, channelID string) (store.Session, error) {
	extID := fmt.Sprintf("discord:%s:%s", guildID, channelID)
	existing, err := a.store.ListSessions(ctx, a.botRT.ID, "discord")
	if err == nil {
		for _, s := range existing {
			if s.ExternalID == extID {
				return s, nil
			}
		}
	}
	return a.store.CreateSession(ctx, store.Session{
		Kind:       "discord",
		BotID:      a.botRT.ID,
		ExternalID: extID,
		Title:      "Discord #" + channelID,
	})
}

// ChunkDiscordMessage splits long responses cleanly at newline/space boundaries <= maxLen.
func ChunkDiscordMessage(text string, maxLen int) []string {
	if maxLen <= 0 {
		maxLen = 1900
	}
	if len(text) <= maxLen {
		return []string{text}
	}
	var chunks []string
	for len(text) > maxLen {
		cut := strings.LastIndex(text[:maxLen], "\n")
		if cut < maxLen/2 {
			cut = strings.LastIndex(text[:maxLen], " ")
		}
		if cut <= 0 {
			cut = maxLen
		}
		chunks = append(chunks, strings.TrimSpace(text[:cut]))
		text = strings.TrimSpace(text[cut:])
	}
	if text != "" {
		chunks = append(chunks, text)
	}
	return chunks
}
