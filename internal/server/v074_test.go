package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mcptypes "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
	"golang.org/x/crypto/bcrypt"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func createTestUserCookie(t *testing.T, st *store.Store, username, role string) (store.User, *http.Cookie) {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("very-secret-password-1234"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	u, err := st.CreateUser(context.Background(), store.User{
		Username:     username,
		PasswordHash: string(hash),
		Role:         role,
	})
	if err != nil {
		t.Fatalf("CreateUser %s: %v", username, err)
	}
	tok := "tok-" + username
	if err := st.CreateAuthSession(context.Background(), tok, u.ID, time.Hour); err != nil {
		t.Fatalf("CreateAuthSession: %v", err)
	}
	return u, &http.Cookie{Name: sessionCookieName, Value: tok}
}

func TestV074PerUserFavoritesAndMCPPermissions(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{HomeDir: dir}
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	reg, _ := provider.NewRegistry(cfg)
	bm, _ := bot.NewManager(cfg.BotsDir(), cfg.WorkspacesDir())
	defer bm.Close()
	_, err = bm.CreateBot(bot.CreateBotInput{
		ID:         "helper",
		Name:       "Helper",
		Visibility: "public",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	if _, err := bm.UpdateFile("helper", "bot.yaml", "id: helper\nname: Helper\nvisibility: public\nmcp_allowlist:\n  - toolsrv\n"); err != nil {
		t.Fatalf("UpdateFile bot.yaml: %v", err)
	}

	mm := mcp.NewManager()
	defer mm.Close()
	srvMCP := mcpserver.NewMCPServer("toolsrv", "1.0.0")
	srvMCP.AddTool(
		mcptypes.NewTool("hello", mcptypes.WithDescription("Says hi")),
		func(ctx context.Context, req mcptypes.CallToolRequest) (*mcptypes.CallToolResult, error) {
			return mcptypes.NewToolResultText("hi"), nil
		},
	)
	if err := mm.AddInProcessServer(context.Background(), "toolsrv", srvMCP, nil); err != nil {
		t.Fatalf("AddInProcessServer: %v", err)
	}

	s := New(cfg, st, reg)
	s.SetBots(bm)
	s.SetMCP(mm)
	s.EnableAuth("desktop-secret")

	adminUser, adminCookie := createTestUserCookie(t, st, "alice-admin", "admin")
	_ = adminUser
	userA, cookieA := createTestUserCookie(t, st, "bob-user", "user")
	_, cookieB := createTestUserCookie(t, st, "carol-user", "user")

	// 1. Per-user favorites: non-admin users can save independent favorites without 403.
	doJSON := func(method, target string, cookie *http.Cookie, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		s.Router().ServeHTTP(rec, req)
		return rec
	}

	if rec := doJSON(http.MethodPut, "/api/me/favorites", cookieA, map[string]any{"favorite_models": []string{"openai::gpt-4o"}}); rec.Code != http.StatusOK {
		t.Fatalf("user A PUT /api/me/favorites expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(http.MethodPut, "/api/me/favorites", cookieB, map[string]any{"favorite_models": []string{"mistral::devstral"}}); rec.Code != http.StatusOK {
		t.Fatalf("user B PUT /api/me/favorites expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	recA := doJSON(http.MethodGet, "/api/me/favorites", cookieA, nil)
	recB := doJSON(http.MethodGet, "/api/me/favorites", cookieB, nil)
	if !strings.Contains(recA.Body.String(), "openai::gpt-4o") || strings.Contains(recA.Body.String(), "mistral::devstral") {
		t.Fatalf("user A favorites leaked or wrong: %s", recA.Body.String())
	}
	if !strings.Contains(recB.Body.String(), "mistral::devstral") || strings.Contains(recB.Body.String(), "openai::gpt-4o") {
		t.Fatalf("user B favorites leaked or wrong: %s", recB.Body.String())
	}

	// 2. Per-user MCP permissions: regular user denied by default, cannot self-grant, admin grants & revokes.
	if rec := doJSON(http.MethodPut, "/api/users/"+userA.ID+"/mcp", cookieA, map[string]any{"permissions": map[string]bool{"toolsrv": true}}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin must not modify MCP permissions, got %d", rec.Code)
	}
	toolsBefore := doJSON(http.MethodGet, "/api/mcp/tools?bot_id=helper", cookieA, nil)
	if strings.Contains(toolsBefore.Body.String(), "toolsrv__hello") {
		t.Fatalf("regular user should not see toolsrv__hello before admin allows it: %s", toolsBefore.Body.String())
	}

	// Admin grants toolsrv to userA
	if rec := doJSON(http.MethodPut, "/api/users/"+userA.ID+"/mcp", adminCookie, map[string]any{"permissions": map[string]bool{"toolsrv": true}}); rec.Code != http.StatusOK {
		t.Fatalf("admin PUT /api/users/{id}/mcp failed: %d %s", rec.Code, rec.Body.String())
	}
	toolsAfterGrant := doJSON(http.MethodGet, "/api/mcp/tools?bot_id=helper", cookieA, nil)
	if !strings.Contains(toolsAfterGrant.Body.String(), "toolsrv__hello") {
		t.Fatalf("expected userA to see toolsrv__hello after admin grant: %s", toolsAfterGrant.Body.String())
	}
	// userB still denied
	toolsUserB := doJSON(http.MethodGet, "/api/mcp/tools?bot_id=helper", cookieB, nil)
	if strings.Contains(toolsUserB.Body.String(), "toolsrv__hello") {
		t.Fatalf("userB should remain denied: %s", toolsUserB.Body.String())
	}

	// Admin revokes toolsrv from userA
	if rec := doJSON(http.MethodPut, "/api/users/"+userA.ID+"/mcp", adminCookie, map[string]any{"permissions": map[string]bool{"toolsrv": false}}); rec.Code != http.StatusOK {
		t.Fatalf("admin revoke failed: %d", rec.Code)
	}
	toolsAfterRevoke := doJSON(http.MethodGet, "/api/mcp/tools?bot_id=helper", cookieA, nil)
	if strings.Contains(toolsAfterRevoke.Body.String(), "toolsrv__hello") {
		t.Fatalf("expected userA to lose toolsrv__hello after revoke: %s", toolsAfterRevoke.Body.String())
	}
}

func TestV074BotSettingsPreservesYAMLFieldsN01N02(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{HomeDir: dir}
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	reg, _ := provider.NewRegistry(cfg)
	bm, _ := bot.NewManager(cfg.BotsDir(), cfg.WorkspacesDir())
	defer bm.Close()

	_, err = bm.CreateBot(bot.CreateBotInput{
		ID:   "tricky-bot",
		Name: "Note : été #1",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	// Add builtin_allowlist and discord token directly to bot.yaml
	origYAML := `id: tricky-bot
name: "Note : été #1"
owner_id: superadmin
visibility: private
avatar:
  palette: warm_sage
  head: horned
  eyes: dots
builtin_allowlist:
  - workspace_read
discord:
  enabled: false
  token: "discord-secret-keep-me"
`
	if _, err := bm.UpdateFile("tricky-bot", "bot.yaml", origYAML); err != nil {
		t.Fatalf("seed bot.yaml: %v", err)
	}

	s := New(cfg, st, reg)
	s.SetBots(bm)

	body := `{"avatar":{"palette":"tiamat_crimson","head":"crystal","eyes":"stars"},"visibility":"public"}`
	req := httptest.NewRequest(http.MethodPatch, "/api/bots/tricky-bot/settings", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /api/bots/tricky-bot/settings failed: %d %s", rec.Code, rec.Body.String())
	}

	rt, ok := bm.Get("tricky-bot")
	if !ok {
		t.Fatal("bot disappeared after PATCH settings")
	}
	snap := rt.Snapshot()
	if snap.Config.Name != "Note : été #1" {
		t.Fatalf("N02 breach: name corrupted: %q", snap.Config.Name)
	}
	if snap.Config.Avatar.Palette != "tiamat_crimson" || snap.Config.Visibility != "public" {
		t.Fatalf("settings not applied: %+v", snap.Config)
	}
	if snap.Config.BuiltinAllowlist == nil || len(*snap.Config.BuiltinAllowlist) != 1 || (*snap.Config.BuiltinAllowlist)[0] != "workspace_read" {
		t.Fatalf("N01 breach: builtin_allowlist dropped: %+v", snap.Config.BuiltinAllowlist)
	}
	if snap.Config.Discord.Token != "discord-secret-keep-me" {
		t.Fatalf("N01 breach: discord config dropped: %+v", snap.Config.Discord)
	}
}

func TestV074NonDestructiveRegenerateD04AndForkAttachmentsK04N14(t *testing.T) {
	var failLLM atomic.Bool
	failLLM.Store(true)

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failLLM.Load() {
			http.Error(w, "upstream outage", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Brand new regenerated answer"},"finish_reason":"stop"}]}`+"\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer mockLLM.Close()

	dir := t.TempDir()
	cfg := &config.Config{HomeDir: dir}
	cfg.Defaults.Provider = "mock"
	cfg.Defaults.Model = "m1"
	cfg.Providers = []config.ProviderConfig{{
		Name:     "mock",
		Protocol: "openai",
		BaseURL:  mockLLM.URL,
		Enabled:  true,
		Models:   []config.ModelConfig{{ID: "m1"}},
	}}
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	reg, _ := provider.NewRegistry(cfg)
	bm, _ := bot.NewManager(cfg.BotsDir(), cfg.WorkspacesDir())
	defer bm.Close()
	h := harness.New(st, bm, reg, cfg.WorkspacesDir())

	s := New(cfg, st, reg)
	s.SetBots(bm)
	s.SetHarness(h)

	ctx := context.Background()
	sess, _ := st.CreateSession(ctx, store.Session{Kind: "bot_chat", Title: "Regen test", UserID: "superadmin"})
	uMsg, _ := st.AppendMessage(ctx, store.Message{SessionID: sess.ID, Role: "user", Content: "Hello?"})
	_, _ = st.AppendMessage(ctx, store.Message{SessionID: sess.ID, Role: "assistant", Content: "Original preserved reply"})

	// 1. Failing regenerate must preserve the previous assistant reply in SQLite!
	events, cancelSub := s.hub.Subscribe(sess.ID)
	defer cancelSub()

	req := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sess.ID+"/regenerate", strings.NewReader(`{"provider":"mock","model":"m1"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("regenerate expected 202, got %d: %s", rec.Code, rec.Body.String())
	}

	deadline := time.After(3 * time.Second)
waitErr:
	for {
		select {
		case evt := <-events:
			if evt.Type == "error" {
				break waitErr
			}
		case <-deadline:
			t.Fatal("timed out waiting for regenerate error event")
		}
	}
	msgsAfterFail, _ := st.ListMessages(ctx, sess.ID)
	if len(msgsAfterFail) != 2 || msgsAfterFail[1].Content != "Original preserved reply" {
		t.Fatalf("D04 breach: previous assistant reply was lost on failed regenerate: %+v", msgsAfterFail)
	}

	// 2. Successful regenerate atomically swaps in the new answer!
	failLLM.Store(false)
	req2 := httptest.NewRequest(http.MethodPost, "/api/sessions/"+sess.ID+"/regenerate", strings.NewReader(`{"provider":"mock","model":"m1"}`))
	req2.Header.Set("Content-Type", "application/json")
	rec2 := httptest.NewRecorder()
	s.Router().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusAccepted {
		t.Fatalf("second regenerate expected 202, got %d", rec2.Code)
	}
	deadline2 := time.After(3 * time.Second)
waitSaved:
	for {
		select {
		case evt := <-events:
			if evt.Type == "message_saved" {
				break waitSaved
			}
		case <-deadline2:
			t.Fatal("timed out waiting for message_saved event")
		}
	}
	msgsAfterSuccess, _ := st.ListMessages(ctx, sess.ID)
	if len(msgsAfterSuccess) != 2 || msgsAfterSuccess[1].Content != "Brand new regenerated answer" {
		t.Fatalf("expected atomic swap to new reply, got: %+v", msgsAfterSuccess)
	}

	// 3. K04 & N14: ForkSession copies attachments, rewrites URLs, and rejects invalid upToMessageID.
	if _, err := h.ForkSession(ctx, sess.ID, "nonexistent-msg-id", "", "superadmin"); err == nil {
		t.Fatalf("N14 breach: ForkSession accepted nonexistent upToMessageID")
	}

	attDir := filepath.Join(dir, "attachments", sess.ID)
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		t.Fatalf("mkdir attDir: %v", err)
	}
	attID := "sample-123.txt"
	if err := os.WriteFile(filepath.Join(attDir, attID), []byte("attached-bytes"), 0o600); err != nil {
		t.Fatalf("write att: %v", err)
	}
	attJSON, _ := json.Marshal([]Attachment{{
		ID:       attID,
		Name:     "notes.txt",
		MimeType: "text/plain",
		Size:     14,
		Kind:     "text",
		URL:      fmt.Sprintf("/api/sessions/%s/attachments/%s", sess.ID, attID),
	}})
	attMsg, _ := st.AppendMessage(ctx, store.Message{
		SessionID:       sess.ID,
		Role:            "user",
		Content:         "Check this file",
		AttachmentsJSON: string(attJSON),
	})
	_ = uMsg

	forked, err := h.ForkSession(ctx, sess.ID, attMsg.ID, "With Attachment", "superadmin")
	if err != nil {
		t.Fatalf("ForkSession with attachment failed: %v", err)
	}
	copiedBytes, err := os.ReadFile(filepath.Join(dir, "attachments", forked.ID, attID))
	if err != nil || string(copiedBytes) != "attached-bytes" {
		t.Fatalf("K04 breach: attachment file not copied to forked session: err=%v bytes=%q", err, string(copiedBytes))
	}
	forkedMsgs, _ := st.ListMessages(ctx, forked.ID)
	lastForked := forkedMsgs[len(forkedMsgs)-1]
	expectedURL := fmt.Sprintf("/api/sessions/%s/attachments/%s", forked.ID, attID)
	if !strings.Contains(lastForked.AttachmentsJSON, expectedURL) {
		t.Fatalf("K04 breach: attachment URL not rewritten to forked session: %s", lastForked.AttachmentsJSON)
	}
}
