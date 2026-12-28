package discord

import (
	"fmt"
	"os"
	"sort"
	"sync"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

// BotDiscordStatus is returned by the REST API for the Discord Connect modal.
type BotDiscordStatus struct {
	BotID                string   `json:"bot_id"`
	Enabled              bool     `json:"enabled"`
	Connected            bool     `json:"connected"`
	Muted                bool     `json:"muted"`
	HasToken             bool     `json:"has_token"`
	TokenEnv             string   `json:"token_env,omitempty"`
	AdminUserIDs         []string `json:"admin_user_ids"`
	ChannelIDs           []string `json:"channel_ids"`
	DebounceMs           int      `json:"debounce_ms"`
	JitterMinutes        int      `json:"jitter_minutes"`
	MaxUnsolicitedPerDay int      `json:"max_unsolicited_per_day"`
	LastError            string   `json:"last_error,omitempty"`
}

// Manager tracks active discordgo BotAdapter connections across all bots.
type Manager struct {
	mu        sync.Mutex
	bots      *bot.Manager
	store     *store.Store
	providers *provider.Registry
	adapters  map[string]*BotAdapter
	lastErr   map[string]string
}

func NewManager(bm *bot.Manager, st *store.Store, prov *provider.Registry) *Manager {
	return &Manager{
		bots:      bm,
		store:     st,
		providers: prov,
		adapters:  make(map[string]*BotAdapter),
		lastErr:   make(map[string]string),
	}
}

// ConnectEnabledBots connects all bots that have discord.enabled = true on startup.
func (m *Manager) ConnectEnabledBots() {
	if m.bots == nil {
		return
	}
	for _, snap := range m.bots.List() {
		if snap.Config.Discord.Enabled {
			_ = m.ConnectBot(snap.ID)
		}
	}
}

// CanUseTool enforces Discord per-user trust tiers for a bot's tool invocation (F-05).
// Fails closed if the bot cannot be resolved.
func (m *Manager) CanUseTool(botID, userID, toolName string) bool {
	m.mu.Lock()
	ad := m.adapters[botID]
	m.mu.Unlock()
	if ad != nil {
		return ad.CanUseTool(userID, toolName)
	}
	if m.bots == nil {
		return false
	}
	rt, ok := m.bots.Get(botID)
	if !ok {
		return false
	}
	temp := &BotAdapter{botRT: rt}
	return temp.CanUseTool(userID, toolName)
}

// ConnectBot opens (or reconnects) a live discordgo gateway session for botID.
func (m *Manager) ConnectBot(botID string) error {
	rt, ok := m.bots.Get(botID)
	if !ok {
		return fmt.Errorf("bot %q not found", botID)
	}

	_ = m.DisconnectBot(botID)

	adapter, err := ConnectLive(rt, m.store, m.providers)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.lastErr[botID] = err.Error()
		return err
	}
	delete(m.lastErr, botID)
	m.adapters[botID] = adapter
	return nil
}

// ConnectedBotIDs returns a sorted list of bot IDs currently connected to Discord.
func (m *Manager) ConnectedBotIDs() []string {
	m.mu.Lock()
	out := make([]string, 0, len(m.adapters))
	for botID, ad := range m.adapters {
		if ad != nil {
			out = append(out, botID)
		}
	}
	m.mu.Unlock()
	sort.Strings(out)
	return out
}

// DisconnectBot closes an active discordgo session for botID if present.
func (m *Manager) DisconnectBot(botID string) error {
	m.mu.Lock()
	adapter, ok := m.adapters[botID]
	if ok {
		delete(m.adapters, botID)
	}
	delete(m.lastErr, botID)
	m.mu.Unlock()
	if ok && adapter != nil {
		return adapter.Close()
	}
	return nil
}

// SetMuted toggles mute on an active Discord bot adapter.
func (m *Manager) SetMuted(botID string, muted bool) {
	m.mu.Lock()
	if adapter, ok := m.adapters[botID]; ok && adapter != nil {
		adapter.SetMuted(muted)
	}
	m.mu.Unlock()
}

// Status returns the current Discord status & non-secret configuration for botID.
func (m *Manager) Status(botID string) (BotDiscordStatus, error) {
	rt, ok := m.bots.Get(botID)
	if !ok {
		return BotDiscordStatus{}, fmt.Errorf("bot %q not found", botID)
	}
	d := rt.Snapshot().Config.Discord
	hasToken := d.Token != ""
	if !hasToken && d.TokenEnv != "" {
		hasToken = os.Getenv(d.TokenEnv) != ""
	}
	admins := d.AdminUserIDs
	if admins == nil {
		admins = []string{}
	}
	channels := d.ChannelIDs
	if channels == nil {
		channels = []string{}
	}
	debounce := d.DebounceMs
	if debounce <= 0 {
		debounce = 2500
	}
	maxUnsol := d.MaxUnsolicitedPerDay
	if maxUnsol <= 0 {
		maxUnsol = 6
	}

	m.mu.Lock()
	adapter, connected := m.adapters[botID]
	muted := d.Muted
	if connected && adapter != nil {
		muted = adapter.IsMuted()
	}
	errStr := m.lastErr[botID]
	m.mu.Unlock()

	return BotDiscordStatus{
		BotID:                botID,
		Enabled:              d.Enabled,
		Connected:            connected,
		Muted:                muted,
		HasToken:             hasToken,
		TokenEnv:             d.TokenEnv,
		AdminUserIDs:         admins,
		ChannelIDs:           channels,
		DebounceMs:           debounce,
		JitterMinutes:        d.JitterMinutes,
		MaxUnsolicitedPerDay: maxUnsol,
		LastError:            errStr,
	}, nil
}

// Close disconnects all active Discord bot sessions.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, adapter := range m.adapters {
		if adapter != nil {
			_ = adapter.Close()
		}
		delete(m.adapters, id)
	}
	return nil
}
