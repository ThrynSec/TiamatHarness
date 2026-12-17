package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

type mockTransport struct {
	mu       sync.Mutex
	typed    int
	replies  []string
	sent     []string
	unread   []IncomingMessage
}

func (m *mockTransport) SendTyping(channelID string) error {
	m.mu.Lock()
	m.typed++
	m.mu.Unlock()
	return nil
}
func (m *mockTransport) SendMessage(channelID, content string) error {
	m.mu.Lock()
	m.sent = append(m.sent, content)
	m.mu.Unlock()
	return nil
}
func (m *mockTransport) ReplyMessage(channelID, messageID, content string) error {
	m.mu.Lock()
	m.replies = append(m.replies, content)
	m.mu.Unlock()
	return nil
}
func (m *mockTransport) AddReaction(channelID, messageID, emoji string) error { return nil }
func (m *mockTransport) CreateThread(channelID, messageID, name string) (string, error) {
	return "thread-1", nil
}
func (m *mockTransport) FetchMessagesAfter(channelID, afterID string, limit int) ([]IncomingMessage, error) {
	return m.unread, nil
}
func (m *mockTransport) Close() error { return nil }

func TestDiscordReactiveAmbientAndTrustTiers(t *testing.T) {
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		last := body.Messages[len(body.Messages)-1].Content

		reply := "Organic reply to: " + last
		if strings.Contains(last, "Recent unread Discord messages") {
			reply = `{"action":"pass"}`
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\n", reply)
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer mockLLM.Close()

	dir := t.TempDir()
	st, _ := store.Open(filepath.Join(dir, "tiamat.db"))
	defer st.Close()

	bm, _ := bot.NewManager(filepath.Join(dir, "bots"), filepath.Join(dir, "workspaces"))
	defer bm.Close()
	rt, _ := bm.CreateBot(bot.CreateBotInput{ID: "disc-bot", Name: "Discord Bot"})

	// Configure discord trust tiers & fast debounce for test
	bcfg := rt.Snapshot().Config
	bcfg.Discord = config.DiscordBotConfig{
		Enabled:       true,
		AdminUserIDs:  []string{"admin-42"},
		DebounceMs:    80,
		DiscordTools:  []string{"create_thread"},
		LocalMCPTools: []string{"fs", "shell"},
	}
	yamlBytes, _ := yaml.Marshal(bcfg)
	rt, _ = bm.UpdateFile("disc-bot", "bot.yaml", string(yamlBytes))

	reg, _ := provider.NewRegistry(&config.Config{
		HomeDir:   dir,
		Defaults:  config.DefaultsConfig{Provider: "mock", Model: "m1"},
		Providers: []config.ProviderConfig{{Name: "mock", Protocol: "openai", BaseURL: mockLLM.URL}},
	})

	tr := &mockTransport{
		unread: []IncomingMessage{
			{ID: "m100", GuildID: "g1", ChannelID: "c1", AuthorID: "u9", AuthorName: "alex", Content: "hey everyone"},
		},
	}
	adapter := NewBotAdapter(rt, st, reg, tr)

	// 1. Trust Tiers: admin allowed, non-admin blocked from local MCP tools
	if !adapter.CanUseTool("admin-42", "fs__read_file") {
		t.Fatal("expected admin to access fs__read_file")
	}
	if adapter.CanUseTool("random-user", "fs__read_file") {
		t.Fatal("expected non-admin to be blocked from fs__read_file")
	}
	if !adapter.CanUseTool("random-user", "create_thread") {
		t.Fatal("expected non-admin to access safe discord_tools (create_thread)")
	}

	// 2. Reactive mode: coalesce 2 rapid messages from same user
	adapter.HandleReactiveMessage(IncomingMessage{ID: "1", GuildID: "g1", ChannelID: "c1", AuthorID: "u1", AuthorName: "sam", Content: "Hello", IsMention: true})
	adapter.HandleReactiveMessage(IncomingMessage{ID: "2", GuildID: "g1", ChannelID: "c1", AuthorID: "u1", AuthorName: "sam", Content: "how are you?", IsMention: true})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tr.mu.Lock()
		n := len(tr.replies)
		tr.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	tr.mu.Lock()
	if tr.typed == 0 || len(tr.replies) != 1 || !strings.Contains(tr.replies[0], "Hello\nhow are you?") {
		t.Fatalf("expected coalesced reply with typing, got typed=%d replies=%v", tr.typed, tr.replies)
	}
	tr.mu.Unlock()

	// 3. Ambient periodic read: defaults to silent pass() and logs discord_read trace
	act, err := adapter.RunAmbientRead(context.Background(), "g1", "c1")
	if err != nil || act.Action != "pass" {
		t.Fatalf("expected ambient pass, got %+v (err=%v)", act, err)
	}
	sessions, _ := st.ListSessions(context.Background(), "disc-bot", "discord")
	if len(sessions) != 1 {
		t.Fatalf("expected 1 mirrored discord session, got %d", len(sessions))
	}
	traces, _ := st.ListTraces(context.Background(), sessions[0].ID)
	if len(traces) != 1 || traces[0].Kind != "discord_read" {
		t.Fatalf("expected 1 discord_read trace, got %+v", traces)
	}
}
