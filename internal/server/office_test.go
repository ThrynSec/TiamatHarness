package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func TestOfficeStatusIsolationAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig(dir)
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	reg, _ := provider.NewRegistry(cfg)
	bm, _ := bot.NewManager(cfg.BotsDir(), cfg.WorkspacesDir())
	defer bm.Close()
	_, _ = bm.CreateBot(bot.CreateBotInput{ID: "archmage", Name: "Archmage", Visibility: "public"})

	mm := mcp.NewManager()
	defer mm.Close()
	mm.SetDefaultExecutionModeFunc(func() string { return mcp.ExecModePromptEach })
	mm.RegisterBuiltin(provider.ToolDefinition{Name: "run_command"}, true, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		return "done", nil
	})

	s := New(cfg, st, reg)
	s.SetBots(bm)
	s.SetMCP(mm)
	s.EnableAuth("desktop-secret")

	userA, cookieA := createTestUserCookie(t, st, "office-alice", "user")
	_, cookieB := createTestUserCookie(t, st, "office-bob", "user")

	// Unauthenticated request -> 401
	unauthReq := httptest.NewRequest(http.MethodGet, "/api/office/status", nil)
	unauthRec := httptest.NewRecorder()
	s.Router().ServeHTTP(unauthRec, unauthReq)
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/office/status, got %d", unauthRec.Code)
	}

	ctx := context.Background()
	sessA, _ := st.CreateSession(ctx, store.Session{
		Kind:         "bot_chat",
		BotID:        "archmage",
		UserID:       userA.ID,
		Title:        "Alice Chat",
		WorkspaceDir: "C:/Users/Public/Projets/tiamatwork",
	})
	hbSess, _ := st.CreateSession(ctx, store.Session{
		Kind:   "heartbeat",
		BotID:  "archmage",
		UserID: userA.ID,
		Title:  "Heartbeat",
	})

	// Start active turns + tool phase
	_, finishA := s.startSessionTurn(ctx, sessA)
	defer finishA()
	s.recordTurnPhase(sessA.ID, "tool", "read_file")

	_, finishHB := s.startSessionTurn(ctx, hbSess)
	defer finishHB()

	// Trigger a pending HITL approval in background
	approvalReady := make(chan struct{})
	mm.SetOnApprovalRequired(func(req mcp.ApprovalRequest) {
		s.publishOfficeEvent("approval_required", map[string]any{
			"approval_id": req.ID,
			"session_id":  req.SessionID,
			"bot_id":      req.BotID,
			"tool_name":   req.ToolName,
			"args":        json.RawMessage(req.Args),
			"created_at":  req.CreatedAt,
		})
		close(approvalReady)
	})
	execCtx, cancelExec := context.WithCancel(ctx)
	defer cancelExec()
	go func() {
		_, _ = mm.Execute(execCtx, "archmage", sessA.ID, "run_command", json.RawMessage(`{"command":"go test ./..."}`))
	}()
	select {
	case <-approvalReady:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pending approval")
	}

	// Publish running swarm and team handoff on sessA
	s.hub.Publish(sessA.ID, Event{
		Type: "swarm_update",
		Data: map[string]any{
			"trace_id":      "tr_789",
			"session_id":    sessA.ID,
			"parent_bot_id": "archmage",
			"role":          "Code Reviewer",
			"status":        "running",
			"summary":       "Inspecting handlers_sessions.go",
		},
	})
	s.hub.Publish(sessA.ID, Event{
		Type: "team_handoff",
		Data: map[string]any{
			"team_id":  "team_core",
			"from_bot": "archmage",
			"to_bot":   "forge_drake",
			"brief":    "Implement status endpoint",
		},
	})

	// User A sees everything belonging to their sessions
	reqA := httptest.NewRequest(http.MethodGet, "/api/office/status", nil)
	reqA.AddCookie(cookieA)
	recA := httptest.NewRecorder()
	s.Router().ServeHTTP(recA, reqA)
	if recA.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recA.Code, recA.Body.String())
	}

	var statusA OfficeStatusResponse
	if err := json.Unmarshal(recA.Body.Bytes(), &statusA); err != nil {
		t.Fatalf("decode OfficeStatusResponse: %v", err)
	}
	if len(statusA.ActiveTurns) != 2 {
		t.Fatalf("expected 2 active turns for Alice, got %+v", statusA.ActiveTurns)
	}
	foundToolTurn := false
	for _, turn := range statusA.ActiveTurns {
		if turn.SessionID == sessA.ID && turn.Phase == "tool" && turn.CurrentTool == "read_file" {
			foundToolTurn = true
		}
	}
	if !foundToolTurn {
		t.Fatalf("expected active turn in tool phase read_file, got %+v", statusA.ActiveTurns)
	}
	if len(statusA.PendingApprovals) != 1 || statusA.PendingApprovals[0].ToolName != "run_command" {
		t.Fatalf("expected 1 pending approval for run_command, got %+v", statusA.PendingApprovals)
	}
	if len(statusA.ActiveSwarms) != 1 || statusA.ActiveSwarms[0].TraceID != "tr_789" || statusA.ActiveSwarms[0].ParentBotID != "archmage" {
		t.Fatalf("expected 1 active swarm tr_789, got %+v", statusA.ActiveSwarms)
	}
	if len(statusA.RecentHandoffs) != 1 || statusA.RecentHandoffs[0].ToBot != "forge_drake" {
		t.Fatalf("expected 1 recent handoff to forge_drake, got %+v", statusA.RecentHandoffs)
	}
	if len(statusA.Heartbeats.ActiveSessions) != 1 || statusA.Heartbeats.LastBotID != "archmage" || statusA.Heartbeats.LastFiredAt == nil {
		t.Fatalf("expected heartbeat status populated, got %+v", statusA.Heartbeats)
	}

	// User B must NOT see User A's private turns, approvals, swarms, or handoffs
	reqB := httptest.NewRequest(http.MethodGet, "/api/office/status", nil)
	reqB.AddCookie(cookieB)
	recB := httptest.NewRecorder()
	s.Router().ServeHTTP(recB, reqB)
	var statusB OfficeStatusResponse
	_ = json.Unmarshal(recB.Body.Bytes(), &statusB)
	if len(statusB.ActiveTurns) != 0 || len(statusB.PendingApprovals) != 0 || len(statusB.ActiveSwarms) != 0 || len(statusB.RecentHandoffs) != 0 {
		t.Fatalf("isolation breach: Bob saw Alice's office activity: %+v", statusB)
	}

	// Completing swarm clears it from active_swarms
	s.hub.Publish(sessA.ID, Event{
		Type: "swarm_update",
		Data: map[string]any{"trace_id": "tr_789", "status": "ok", "summary": "Done"},
	})
	recA2 := httptest.NewRecorder()
	s.Router().ServeHTTP(recA2, reqA)
	var statusA2 OfficeStatusResponse
	_ = json.Unmarshal(recA2.Body.Bytes(), &statusA2)
	if len(statusA2.ActiveSwarms) != 0 {
		t.Fatalf("expected completed swarm to be cleared, got %+v", statusA2.ActiveSwarms)
	}
}

func TestOfficeSSEStreamReceivesEvents(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultConfig(dir)
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	reg, _ := provider.NewRegistry(cfg)
	s := New(cfg, st, reg)

	ts := httptest.NewServer(s.Router())
	defer ts.Close()

	streamCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, ts.URL+"/api/office/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("connect office stream: %v", err)
	}
	defer resp.Body.Close()

	reader := bufio.NewReader(resp.Body)
	// Wait for ": connected office" comment line
	line, err := reader.ReadString('\n')
	if err != nil || !strings.Contains(line, "connected office") {
		t.Fatalf("expected connected office banner, got %q err=%v", line, err)
	}

	sess, _ := st.CreateSession(context.Background(), store.Session{Kind: "bot_chat", BotID: "drake", Title: "SSE"})
	_, finish := s.startSessionTurn(context.Background(), sess)
	defer finish()

	foundEvent := false
	for i := 0; i < 10; i++ {
		l, rErr := reader.ReadString('\n')
		if rErr != nil {
			break
		}
		if strings.Contains(l, "event: office_turn_started") {
			foundEvent = true
			break
		}
	}
	if !foundEvent {
		t.Fatal("did not receive office_turn_started on /api/office/stream")
	}
}

func TestConfigurableCORSAndOfficeStaticMount(t *testing.T) {
	dir := t.TempDir()
	officeDir := filepath.Join(dir, "tiamatwork-dist")
	if err := os.MkdirAll(officeDir, 0o700); err != nil {
		t.Fatalf("mkdir officeDir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(officeDir, "index.html"), []byte("<html><body>TiamatWork Office</body></html>"), 0o600)
	_ = os.WriteFile(filepath.Join(officeDir, "app.js"), []byte("console.log('office');"), 0o600)

	cfg := config.DefaultConfig(dir)
	cfg.Server.CORSAllowedOrigins = []string{
		"http://localhost:8000",
		"http://127.0.0.1:*",
	}
	cfg.Server.OfficeDistDir = officeDir

	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()
	reg, _ := provider.NewRegistry(cfg)
	s := New(cfg, st, reg)

	// Allowed exact origin
	req1 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8420/api/health", nil)
	req1.Host = "127.0.0.1:8420"
	req1.Header.Set("Origin", "http://localhost:8000")
	rec1 := httptest.NewRecorder()
	s.Router().ServeHTTP(rec1, req1)
	if got := rec1.Header().Get("Access-Control-Allow-Origin"); got != "http://localhost:8000" {
		t.Fatalf("expected allowed origin http://localhost:8000, got %q", got)
	}

	// Allowed explicit 127.0.0.1:* wildcard
	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8420/api/health", nil)
	req2.Host = "127.0.0.1:8420"
	req2.Header.Set("Origin", "http://127.0.0.1:5173")
	rec2 := httptest.NewRecorder()
	s.Router().ServeHTTP(rec2, req2)
	if got := rec2.Header().Get("Access-Control-Allow-Origin"); got != "http://127.0.0.1:5173" {
		t.Fatalf("expected wildcard 127.0.0.1:5173 allowed, got %q", got)
	}

	// Disallowed localhost port and lookalike domain must be rejected
	for _, badOrigin := range []string{"http://localhost:9999", "http://localhost.evil.com:8000", "https://evil.example.com"} {
		reqBad := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8420/api/health", nil)
		reqBad.Host = "127.0.0.1:8420"
		reqBad.Header.Set("Origin", badOrigin)
		recBad := httptest.NewRecorder()
		s.Router().ServeHTTP(recBad, reqBad)
		if got := recBad.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("CORS breach: disallowed origin %q was reflected as %q", badOrigin, got)
		}
	}

	// Mounted /office/ static assets & SPA fallback
	recAsset := httptest.NewRecorder()
	s.Router().ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/office/app.js", nil))
	if recAsset.Code != http.StatusOK || !strings.Contains(recAsset.Body.String(), "console.log('office')") {
		t.Fatalf("expected /office/app.js served, got %d %q", recAsset.Code, recAsset.Body.String())
	}

	recSPA := httptest.NewRecorder()
	s.Router().ServeHTTP(recSPA, httptest.NewRequest(http.MethodGet, "/office/room/dragons", nil))
	if recSPA.Code != http.StatusOK || !strings.Contains(recSPA.Body.String(), "TiamatWork Office") {
		t.Fatalf("expected /office/ SPA fallback to index.html, got %d %q", recSPA.Code, recSPA.Body.String())
	}
	if csp := recSPA.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "'wasm-unsafe-eval'") {
		t.Fatalf("expected /office/ CSP to allow 'wasm-unsafe-eval', got %q", csp)
	}
}
