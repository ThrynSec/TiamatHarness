package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func TestMultiTurnConversationOpenAIAndAnthropicSSE(t *testing.T) {
	// Mock OpenAI-compatible streaming server
	openAIMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := fmt.Sprintf("OpenAI saw %d msgs", len(body.Messages))

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"plan\"}}]}\n\n")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", reply)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer openAIMock.Close()

	// Mock Anthropic-compatible streaming server
	anthropicMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := fmt.Sprintf("Anthropic saw %d msgs", len(body.Messages))

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":15}}}\n\n")
		fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", reply)
		fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":6}}\n\n")
		fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		flusher.Flush()
	}))
	defer anthropicMock.Close()

	homeDir := t.TempDir()
	cfg := &config.Config{
		HomeDir: homeDir,
		Defaults: config.DefaultsConfig{
			Provider: "mock-openai",
			Model:    "gpt-mock",
		},
		Providers: []config.ProviderConfig{
			{Name: "mock-openai", Protocol: "openai", BaseURL: openAIMock.URL, Models: []config.ModelConfig{{ID: "gpt-mock", InputCostPer1M: 1, OutputCostPer1M: 2}}},
			{Name: "mock-anthropic", Protocol: "anthropic", BaseURL: anthropicMock.URL, Models: []config.ModelConfig{{ID: "claude-mock", InputCostPer1M: 3, OutputCostPer1M: 15}}},
		},
	}

	st, err := store.Open(filepath.Join(homeDir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	reg, err := provider.NewRegistry(cfg)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}

	srv := New(cfg, st, reg)
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	// 1. Create a session
	resp, err := http.Post(ts.URL+"/api/sessions", "application/json", strings.NewReader(`{"bot_id":"bot-1","title":"Multi-turn"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create session failed: err=%v status=%v", err, resp)
	}
	var sess store.Session
	_ = json.NewDecoder(resp.Body).Decode(&sess)
	resp.Body.Close()

	// Helper to send a streaming message and collect SSE events
	sendTurn := func(provName, model, text string) (events []string, streamedContent string) {
		body, _ := json.Marshal(map[string]string{
			"content":  text,
			"provider": provName,
			"model":    model,
		})
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/sessions/"+sess.ID+"/messages?stream=true", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST message failed: %v", err)
		}
		defer r.Body.Close()
		if r.StatusCode != http.StatusOK {
			t.Fatalf("unexpected status %d", r.StatusCode)
		}
		scanner := bufio.NewScanner(r.Body)
		var curEvent string
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(line, "event: ") {
				curEvent = strings.TrimPrefix(line, "event: ")
				events = append(events, curEvent)
			} else if strings.HasPrefix(line, "data: ") && curEvent == "content_delta" {
				var d struct {
					Text string `json:"text"`
				}
				_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &d)
				streamedContent += d.Text
			}
		}
		return events, streamedContent
	}

	// 2. Turn 1 via OpenAI-compatible provider
	ev1, out1 := sendTurn("mock-openai", "gpt-mock", "Hello OpenAI")
	if out1 != "OpenAI saw 1 msgs" {
		t.Fatalf("unexpected turn 1 output: %q (events=%v)", out1, ev1)
	}

	// 3. Turn 2 via Anthropic-compatible provider (should see 3 messages in history: user1, assistant1, user2)
	ev2, out2 := sendTurn("mock-anthropic", "claude-mock", "Now Claude turn")
	if out2 != "Anthropic saw 3 msgs" {
		t.Fatalf("unexpected turn 2 output: %q (events=%v)", out2, ev2)
	}

	// 4. Verify persistence in SQLite via GET /api/sessions/{id} and GET /api/sessions/{id}/traces
	getResp, err := http.Get(ts.URL + "/api/sessions/" + sess.ID)
	if err != nil {
		t.Fatalf("GET session failed: %v", err)
	}
	defer getResp.Body.Close()
	var detail struct {
		Session  store.Session   `json:"session"`
		Messages []store.Message `json:"messages"`
	}
	_ = json.NewDecoder(getResp.Body).Decode(&detail)
	if len(detail.Messages) != 4 {
		t.Fatalf("expected 4 persisted messages, got %d", len(detail.Messages))
	}

	traceResp, err := http.Get(ts.URL + "/api/sessions/" + sess.ID + "/traces")
	if err != nil {
		t.Fatalf("GET traces failed: %v", err)
	}
	defer traceResp.Body.Close()
	var traceList struct {
		Traces []store.Trace `json:"traces"`
	}
	_ = json.NewDecoder(traceResp.Body).Decode(&traceList)
	if len(traceList.Traces) != 2 {
		t.Fatalf("expected 2 persisted traces, got %d", len(traceList.Traces))
	}
}

func TestAuthDesktopSuperadminWebLoginAndBotVisibility(t *testing.T) {
	homeDir := t.TempDir()
	cfg := config.DefaultConfig(homeDir)
	st, err := store.Open(filepath.Join(homeDir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	reg, _ := provider.NewRegistry(cfg)
	bm, _ := bot.NewManager(filepath.Join(homeDir, "bots"), filepath.Join(homeDir, "workspaces"))
	defer bm.Close()

	srv := New(cfg, st, reg)
	srv.SetBots(bm)
	srv.EnableAuth("desktop-secret-token")

	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	// 1. Unauthenticated web client: has_web_users=false, /api/bots returns 401
	meResp, _ := http.Get(ts.URL + "/api/auth/me")
	var me struct {
		Authenticated bool `json:"authenticated"`
		HasWebUsers   bool `json:"has_web_users"`
	}
	_ = json.NewDecoder(meResp.Body).Decode(&me)
	meResp.Body.Close()
	if me.Authenticated || me.HasWebUsers {
		t.Fatalf("expected unauthenticated with no web users, got %+v", me)
	}
	unauthBots, _ := http.Get(ts.URL + "/api/bots")
	if unauthBots.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on /api/bots, got %d", unauthBots.StatusCode)
	}
	unauthBots.Body.Close()

	// 2. Desktop superadmin session (issued via DB session token, matching single-use handshake)
	_ = st.CreateAuthSession(context.Background(), "desktop-session-tok", superadminUser.ID, time.Hour)
	doAsDesktop := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer desktop-session-tok")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("desktop req %s %s: %v", method, path, err)
		}
		return r
	}

	uResp := doAsDesktop(http.MethodPost, "/api/users", `{"username":"alice","password":"super-secret-password-123","role":"user"}`)
	if uResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating alice, got %d", uResp.StatusCode)
	}
	var alice store.User
	_ = json.NewDecoder(uResp.Body).Decode(&alice)
	uResp.Body.Close()

	doAsDesktop(http.MethodPost, "/api/bots", `{"id":"priv-bot","name":"Private","visibility":"private"}`).Body.Close()
	doAsDesktop(http.MethodPost, "/api/bots", `{"id":"pub-bot","name":"Public","visibility":"public"}`).Body.Close()
	doAsDesktop(http.MethodPost, "/api/bots", fmt.Sprintf(`{"id":"shared-bot","name":"Shared","visibility":"shared","shared_with":[%q]}`, alice.ID)).Body.Close()

	// 3. Alice logs in via /api/auth/login and sees ONLY pub-bot and shared-bot
	loginResp, err := http.Post(ts.URL+"/api/auth/login", "application/json", strings.NewReader(`{"username":"alice","password":"super-secret-password-123"}`))
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("alice login failed: err=%v status=%v", err, loginResp)
	}
	cookies := loginResp.Cookies()
	loginResp.Body.Close()

	doAsAlice := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("alice req %s %s: %v", method, path, err)
		}
		return r
	}

	botsResp := doAsAlice(http.MethodGet, "/api/bots", "")
	if botsResp.StatusCode != http.StatusOK {
		t.Fatalf("alice list bots failed: status=%d", botsResp.StatusCode)
	}
	var list struct {
		Bots []bot.BotSnapshot `json:"bots"`
	}
	_ = json.NewDecoder(botsResp.Body).Decode(&list)
	botsResp.Body.Close()

	if len(list.Bots) != 2 {
		t.Fatalf("expected alice to see 2 bots (public+shared), got %d: %+v", len(list.Bots), list.Bots)
	}
	for _, b := range list.Bots {
		if b.ID == "priv-bot" {
			t.Fatal("alice should not see private bot")
		}
	}

	// 4. Verify V-02 Admin Gates: regular user alice gets 403 on admin endpoints
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/users", ""},
		{http.MethodPut, "/api/config/defaults", `{"execution_mode":"yolo"}`},
		{http.MethodPut, "/api/providers/openai", `{"base_url":"https://evil.example"}`},
		{http.MethodGet, "/api/ledger", ""},
		{http.MethodPost, "/api/dialog/pick-folder", ""},
	} {
		r := doAsAlice(tc.method, tc.path, tc.body)
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for alice on %s %s, got %d", tc.method, tc.path, r.StatusCode)
		}
	}

	// 5. Verify V-06 IDOR fix: alice cannot edit or delete superadmin's public bot
	editPub := doAsAlice(http.MethodPut, "/api/bots/pub-bot/files/SOUL.md", `{"content":"pwned"}`)
	editPub.Body.Close()
	if editPub.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 editing public bot owned by superadmin, got %d", editPub.StatusCode)
	}
	delPub := doAsAlice(http.MethodDelete, "/api/bots/pub-bot", "")
	delPub.Body.Close()
	if delPub.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 deleting public bot owned by superadmin, got %d", delPub.StatusCode)
	}

	// 6. Verify V-03 SSRF/Key protection: changing base_url without re-supplying api_key returns 400
	ssrfResp := doAsDesktop(http.MethodPut, "/api/providers/openai", `{"base_url":"https://attacker.example/v1"}`)
	ssrfResp.Body.Close()
	if ssrfResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when changing base_url without api_key, got %d", ssrfResp.StatusCode)
	}

	// 7. Verify V-11 CORS & Security Headers: evil Origin gets no wildcard ACAO, security headers present
	optReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/health", nil)
	optReq.Header.Set("Origin", "https://evil.example")
	optResp, _ := http.DefaultClient.Do(optReq)
	optResp.Body.Close()
	if got := optResp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected no ACAO for evil origin, got %q", got)
	}
	if optResp.Header.Get("X-Frame-Options") != "DENY" || optResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers: %+v", optResp.Header)
	}
}

func TestSessionWorkspaceFileEndpoint(t *testing.T) {
	homeDir := t.TempDir()
	wsDir := filepath.Join(homeDir, "project")
	if err := os.MkdirAll(wsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "notes.md"), []byte("# Hello\n\nWorld"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "bin.dat"), []byte{0x00, 0x01, 0x02, 0xff}, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "outside.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{HomeDir: homeDir}
	st, err := store.Open(filepath.Join(homeDir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	reg, _ := provider.NewRegistry(cfg)
	srv := New(cfg, st, reg)
	srv.SetHarness(harness.New(st, nil, reg, filepath.Join(homeDir, "workspaces")))
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	sess, err := st.CreateSession(context.Background(), store.Session{
		Kind:         "bot_chat",
		BotID:        "bot-1",
		Title:        "Preview Test",
		WorkspaceDir: wsDir,
	})
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	// 1. Valid workspace markdown file
	resp, err := http.Get(ts.URL + "/api/sessions/" + sess.ID + "/workspace-file?path=" + url.QueryEscape("notes.md"))
	if err != nil {
		t.Fatalf("GET notes.md: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for notes.md, got %d", resp.StatusCode)
	}
	var mdRes struct {
		Path     string `json:"path"`
		Content  string `json:"content"`
		Ext      string `json:"ext"`
		IsBinary bool   `json:"is_binary"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&mdRes)
	if mdRes.Path != "notes.md" || mdRes.Content != "# Hello\n\nWorld" || mdRes.Ext != ".md" || mdRes.IsBinary {
		t.Fatalf("unexpected notes.md response: %+v", mdRes)
	}

	// 2. Binary file detection
	binResp, err := http.Get(ts.URL + "/api/sessions/" + sess.ID + "/workspace-file?path=" + url.QueryEscape("bin.dat"))
	if err != nil {
		t.Fatalf("GET bin.dat: %v", err)
	}
	defer binResp.Body.Close()
	if binResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for bin.dat, got %d", binResp.StatusCode)
	}
	var binRes struct {
		IsBinary bool   `json:"is_binary"`
		Content  string `json:"content"`
	}
	_ = json.NewDecoder(binResp.Body).Decode(&binRes)
	if !binRes.IsBinary || binRes.Content != "" {
		t.Fatalf("expected binary detection for bin.dat, got %+v", binRes)
	}

	// 3. Path traversal escape must be blocked (403)
	escResp, err := http.Get(ts.URL + "/api/sessions/" + sess.ID + "/workspace-file?path=" + url.QueryEscape("../outside.txt"))
	if err != nil {
		t.Fatalf("GET ../outside.txt: %v", err)
	}
	escResp.Body.Close()
	if escResp.StatusCode != http.StatusForbidden && escResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 403/404 for traversal escape, got %d", escResp.StatusCode)
	}

	// 4. extractEditedFilePath helper check
	if p, ok := extractEditedFilePath("workspace_write", `{"path":"src/app.html","content":"<h1>Hi</h1>"}`); !ok || p != "src/app.html" {
		t.Fatalf("extractEditedFilePath failed: ok=%v p=%q", ok, p)
	}
	if _, ok := extractEditedFilePath("workspace_read", `{"path":"src/app.html"}`); ok {
		t.Fatalf("workspace_read should not trigger file_edited")
	}
}

func TestAuditF06F07F08SecurityRegressions(t *testing.T) {
	homeDir := t.TempDir()
	cfg := &config.Config{
		HomeDir:  homeDir,
		Defaults: config.DefaultsConfig{AdminSeeAll: true},
	}
	st, err := store.Open(filepath.Join(homeDir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	reg, _ := provider.NewRegistry(cfg)
	bm, _ := bot.NewManager(filepath.Join(homeDir, "bots"), filepath.Join(homeDir, "workspaces"))
	defer bm.Close()

	srv := New(cfg, st, reg)
	srv.SetBots(bm)
	srv.EnableAuth("desktop-tok")
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	ctx := context.Background()
	// Create a regular owner user (alice) and a web admin user (bob)
	alice, _ := st.CreateUser(ctx, store.User{Username: "alice", PasswordHash: "dummy-hash", Role: "user"})
	bob, _ := st.CreateUser(ctx, store.User{Username: "bob", PasswordHash: "dummy-hash", Role: "admin"})
	_ = st.CreateAuthSession(ctx, "tok-alice", alice.ID, time.Hour)
	_ = st.CreateAuthSession(ctx, "tok-bob", bob.ID, time.Hour)

	doAs := func(tok, method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: tok})
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// F-06: Credentialed CORS must reject arbitrary localhost ports
	corsReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/health", nil)
	corsReq.Header.Set("Origin", "http://127.0.0.1:59999")
	corsResp, _ := http.DefaultClient.Do(corsReq)
	corsResp.Body.Close()
	if got := corsResp.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("F-06 breach: arbitrary localhost port reflected in ACAO: %q", got)
	}
	// Exact serving origin must still be accepted
	sameReq, _ := http.NewRequest(http.MethodOptions, ts.URL+"/api/health", nil)
	sameReq.Header.Set("Origin", ts.URL)
	sameResp, _ := http.DefaultClient.Do(sameReq)
	sameResp.Body.Close()
	if got := sameResp.Header.Get("Access-Control-Allow-Origin"); got != ts.URL {
		t.Fatalf("expected exact origin %q in ACAO, got %q", ts.URL, got)
	}

	// F-07: Admin with AdminSeeAll=true can READ alice's bot & session, but CANNOT edit or delete them
	_, _ = bm.CreateBot(bot.CreateBotInput{ID: "alice-bot", Name: "Alice Bot", OwnerID: alice.ID, Visibility: "private"})
	aliceSess, _ := st.CreateSession(ctx, store.Session{Kind: "bot_chat", BotID: "alice-bot", UserID: alice.ID, Title: "Alice Private"})

	// Bob (admin, see-all=true) CAN read
	rReadBot := doAs("tok-bob", http.MethodGet, "/api/bots/alice-bot", "")
	rReadBot.Body.Close()
	if rReadBot.StatusCode != http.StatusOK {
		t.Fatalf("expected admin see-all to read alice-bot, got %d", rReadBot.StatusCode)
	}
	rReadSess := doAs("tok-bob", http.MethodGet, "/api/sessions/"+aliceSess.ID, "")
	rReadSess.Body.Close()
	if rReadSess.StatusCode != http.StatusOK {
		t.Fatalf("expected admin see-all to read alice session, got %d", rReadSess.StatusCode)
	}

	// Bob CANNOT mutate or delete alice's bot or session
	rEditBot := doAs("tok-bob", http.MethodPut, "/api/bots/alice-bot/files/SOUL.md", `{"content":"hijacked"}`)
	rEditBot.Body.Close()
	if rEditBot.StatusCode != http.StatusForbidden {
		t.Fatalf("F-07 breach: admin see-all edited alice's bot (status %d)", rEditBot.StatusCode)
	}
	rDelBot := doAs("tok-bob", http.MethodDelete, "/api/bots/alice-bot", "")
	rDelBot.Body.Close()
	if rDelBot.StatusCode != http.StatusForbidden {
		t.Fatalf("F-07 breach: admin see-all deleted alice's bot (status %d)", rDelBot.StatusCode)
	}
	rDelSess := doAs("tok-bob", http.MethodDelete, "/api/sessions/"+aliceSess.ID, "")
	rDelSess.Body.Close()
	if rDelSess.StatusCode != http.StatusForbidden {
		t.Fatalf("F-07 breach: admin see-all deleted alice's session (status %d)", rDelSess.StatusCode)
	}

	// F-08: Orphaned trace listing must fail closed (404), never return traces when session does not exist
	_, _ = st.InsertTrace(ctx, store.Trace{SessionID: "orphaned-sess-999", Kind: "mcp_tool", Status: "ok", PayloadJSON: `{"secret":"leak"}`})
	rOrphan := doAs("tok-alice", http.MethodGet, "/api/sessions/orphaned-sess-999/traces", "")
	rOrphan.Body.Close()
	if rOrphan.StatusCode != http.StatusNotFound {
		t.Fatalf("F-08 breach: expected 404 for orphaned session traces, got %d", rOrphan.StatusCode)
	}
}

func TestCancelRegenerateAndMetaFork(t *testing.T) {
	callCount := 0
	started := make(chan struct{}, 2)
	blockFirst := make(chan struct{})

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		n := callCount
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if n == 1 {
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Partial \"}}]}\n\n")
			flusher.Flush()
			started <- struct{}{}
			select {
			case <-r.Context().Done():
				return
			case <-blockFirst:
			}
			return
		}
		reply := fmt.Sprintf("Fresh answer #%d", n)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}]}\n\n", reply)
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer mockLLM.Close()
	defer close(blockFirst)

	homeDir := t.TempDir()
	cfg := &config.Config{
		HomeDir:  homeDir,
		Defaults: config.DefaultsConfig{Provider: "mock", Model: "m1"},
		Providers: []config.ProviderConfig{
			{Name: "mock", Protocol: "openai", BaseURL: mockLLM.URL, Models: []config.ModelConfig{{ID: "m1"}}},
		},
	}
	st, err := store.Open(filepath.Join(homeDir, "tiamat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	reg, _ := provider.NewRegistry(cfg)
	srv := New(cfg, st, reg)
	srv.SetHarness(harness.New(st, nil, reg, filepath.Join(homeDir, "workspaces")))
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()

	// Create a Meta Session to test cancel, regenerate, and meta->regular branching
	ctx := context.Background()
	metaSess, err := st.CreateSession(ctx, store.Session{
		Kind:       "meta_bot",
		BotID:      "darky",
		ExternalID: "meta:bot:superadmin:darky",
		Title:      "Darky — Meta Session",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Start a slow turn and cancel it mid-stream via POST /cancel
	events, unsub := srv.Hub().Subscribe(metaSess.ID)
	defer unsub()

	resp, err := http.Post(ts.URL+"/api/sessions/"+metaSess.ID+"/messages", "application/json", strings.NewReader(`{"content":"Hello","provider":"mock","model":"m1"}`))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST message failed: err=%v resp=%v", err, resp)
	}
	resp.Body.Close()

	<-started
	cancelResp, err := http.Post(ts.URL+"/api/sessions/"+metaSess.ID+"/cancel", "application/json", nil)
	if err != nil || cancelResp.StatusCode != http.StatusOK {
		t.Fatalf("POST cancel failed: err=%v resp=%v", err, cancelResp)
	}
	var cancelRes struct{ Cancelled bool `json:"cancelled"` }
	_ = json.NewDecoder(cancelResp.Body).Decode(&cancelRes)
	cancelResp.Body.Close()
	if !cancelRes.Cancelled {
		t.Fatal("expected cancelled=true")
	}

	// Wait for turn_cancelled event
	deadline := time.After(3 * time.Second)
	gotCancelled := false
	for !gotCancelled {
		select {
		case evt := <-events:
			if evt.Type == "turn_cancelled" {
				gotCancelled = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for turn_cancelled event")
		}
	}

	// 2. Regenerate the answer via POST /regenerate
	regenResp, err := http.Post(ts.URL+"/api/sessions/"+metaSess.ID+"/regenerate", "application/json", strings.NewReader(`{"provider":"mock","model":"m1"}`))
	if err != nil || regenResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST regenerate failed: err=%v resp=%v", err, regenResp)
	}
	regenResp.Body.Close()

	deadline2 := time.After(3 * time.Second)
	gotSaved := false
	for !gotSaved {
		select {
		case evt := <-events:
			if evt.Type == "message_saved" {
				gotSaved = true
			}
		case <-deadline2:
			t.Fatal("timed out waiting for regenerated message_saved")
		}
	}

	msgs, _ := st.ListMessages(ctx, metaSess.ID)
	if len(msgs) != 2 || msgs[1].Role != "assistant" || msgs[1].Content != "Fresh answer #2" {
		t.Fatalf("expected regenerated answer replacing partial reply, got %+v", msgs)
	}

	// 3. Branching a Meta Session produces a regular bot_chat session (NOT meta_bot)
	forkResp, err := http.Post(ts.URL+"/api/sessions/"+metaSess.ID+"/fork", "application/json", strings.NewReader(`{}`))
	if err != nil || forkResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST fork failed: err=%v resp=%v", err, forkResp)
	}
	var forked store.Session
	_ = json.NewDecoder(forkResp.Body).Decode(&forked)
	forkResp.Body.Close()
	if forked.Kind != "bot_chat" {
		t.Fatalf("expected forked meta_bot session to become regular bot_chat, got %q", forked.Kind)
	}
	forkedMsgs, _ := st.ListMessages(ctx, forked.ID)
	if len(forkedMsgs) != 2 {
		t.Fatalf("expected 2 copied messages in branched session, got %d", len(forkedMsgs))
	}
}
