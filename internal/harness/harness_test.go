package harness

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func TestHarnessCompactionConsolidationForkLedgerAndSandbox(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	bm, _ := bot.NewManager(filepath.Join(dir, "bots"), filepath.Join(dir, "workspaces"))
	defer bm.Close()
	_, _ = bm.CreateBot(bot.CreateBotInput{
		ID:   "bot-1",
		Name: "Bot One",
		Memory: "# Memory\n\n- Fact alpha about Golang\n- Fact beta about SQLite\n- Fact beta about SQLite\n- Fact gamma about Discord\n",
	})

	reg, _ := provider.NewRegistry(&config.Config{HomeDir: dir})
	h := New(st, bm, reg, filepath.Join(dir, "workspaces"))

	// 1. Workspace sandboxing
	if err := h.WriteSandboxedFile("bot-1", "notes/hello.txt", []byte("safe")); err != nil {
		t.Fatalf("WriteSandboxedFile: %v", err)
	}
	data, err := h.ReadSandboxedFile("bot-1", "notes/hello.txt")
	if err != nil || string(data) != "safe" {
		t.Fatalf("unexpected read: %q (err=%v)", string(data), err)
	}
	if p, err := h.ResolveSandboxedPath("bot-1", "../../etc/passwd"); err == nil && !strings.HasPrefix(p, filepath.Join(dir, "workspaces", "bot-1")) {
		t.Fatalf("sandbox escape allowed: %s", p)
	}

	// 2. Context compaction (>75% window)
	longMsg := strings.Repeat("a", 4000)
	var msgs []provider.Message
	for i := 0; i < 10; i++ {
		msgs = append(msgs, provider.Message{Role: "user", Content: longMsg})
	}
	compacted, didCompact := h.CompactMessages(msgs, 5000, 3)
	if !didCompact || len(compacted) != 4 || compacted[0].Role != "system" {
		t.Fatalf("expected compaction to 4 messages, got didCompact=%v len=%d", didCompact, len(compacted))
	}

	// 3. Memory consolidation + FTS5 archive
	archived, err := h.ConsolidateMemory(ctx, "bot-1", 1)
	if err != nil || archived != 2 {
		t.Fatalf("expected 2 archived facts (after dedup), got %d (err=%v)", archived, err)
	}
	hits, err := st.SearchMemoryArchive(ctx, "bot-1", "Golang", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected 1 FTS5 archive hit, got %+v (err=%v)", hits, err)
	}

	// 4. Session forking
	sess, _ := st.CreateSession(ctx, store.Session{Kind: "bot_chat", BotID: "bot-1", Title: "Orig"})
	m1, _ := st.AppendMessage(ctx, store.Message{SessionID: sess.ID, Role: "user", Content: "msg 1"})
	_, _ = st.AppendMessage(ctx, store.Message{SessionID: sess.ID, Role: "assistant", Content: "msg 2"})
	forked, err := h.ForkSession(ctx, sess.ID, m1.ID, "", "user-1")
	if err != nil || forked.ParentSessionID != sess.ID || forked.UserID != "user-1" {
		t.Fatalf("ForkSession failed: %+v (err=%v)", forked, err)
	}
	fMsgs, _ := st.ListMessages(ctx, forked.ID)
	if len(fMsgs) != 1 || fMsgs[0].Content != "msg 1" {
		t.Fatalf("expected 1 forked message, got %+v", fMsgs)
	}

	// 5. Cost ledger
	_, _ = st.InsertTrace(ctx, store.Trace{SessionID: sess.ID, Kind: "llm_call", BotID: "bot-1", Model: "gpt-4o", PromptTokens: 100, CompletionTokens: 50, CostUSD: 0.01, Status: "ok"})
	ledger, err := h.CostLedger(ctx)
	if err != nil || len(ledger) != 1 || ledger[0].PromptTokens != 100 {
		t.Fatalf("unexpected ledger: %+v (err=%v)", ledger, err)
	}

	// 6. Self-upgrade SKILLS.md & HEARTBEAT.md
	if _, err := h.UpgradeSkills("bot-1", "append", "Go Testing", "Always run go test ./... before shipping."); err != nil {
		t.Fatalf("UpgradeSkills: %v", err)
	}
	rt, _ := bm.Get("bot-1")
	if !strings.Contains(rt.Snapshot().Skills, "## Go Testing") {
		t.Fatalf("expected upgraded SKILLS.md, got: %s", rt.Snapshot().Skills)
	}

	if _, err := h.UpgradeHeartbeat("bot-1", "add", "Morning Pulse", "0 9 * * *", 5, "Summarize tasks.", ""); err != nil {
		t.Fatalf("UpgradeHeartbeat: %v", err)
	}
	if !strings.Contains(rt.Snapshot().Heartbeat, "## Morning Pulse") || !strings.Contains(rt.Snapshot().Heartbeat, "0 9 * * *") {
		t.Fatalf("expected upgraded HEARTBEAT.md, got: %s", rt.Snapshot().Heartbeat)
	}
	if _, err := h.UpgradeHeartbeat("bot-1", "add", "Bad Cron", "not-a-cron", 0, "nope", ""); err == nil {
		t.Fatal("expected invalid cron schedule to be rejected")
	}

	// 7. Batched Rolling Tool-Output Pruning & Dynamic Context attachment
	bigOutput := strings.Repeat("log line data\n", 40) // > 200 chars
	var toolConv []provider.Message
	toolConv = append(toolConv, provider.Message{Role: "user", Content: "Start debugging"})
	for i := 0; i < 7; i++ {
		toolConv = append(toolConv,
			provider.Message{Role: "tool", Content: bigOutput},
			provider.Message{Role: "assistant", Content: "Assistant summary"},
		)
	}
	// With 7 tool outputs (keep=2, batch=6), eligible = 5 < 6 -> 0 pruned (preserves prefix cache!)
	p7, count7 := h.PruneToolOutputs(toolConv, 2, 6)
	if count7 != 0 || p7[1].Content != bigOutput {
		t.Fatalf("expected 0 pruned before batch threshold, got %d", count7)
	}

	// Add 8th tool output -> eligible = 6 == batch -> prunes first 6 in one batch, keeps last 2 intact!
	toolConv = append(toolConv,
		provider.Message{Role: "tool", Content: bigOutput},
		provider.Message{Role: "assistant", Content: "Assistant summary 8"},
	)
	p8, count8 := h.PruneToolOutputs(toolConv, 2, 6)
	if count8 != 6 {
		t.Fatalf("expected 6 pruned at batch boundary, got %d", count8)
	}
	if !strings.Contains(p8[1].Content, "Tool output pruned") {
		t.Fatalf("expected earliest tool output to be pruned, got: %q", p8[1].Content)
	}
	// Last 2 tool outputs must remain raw & intact, and assistant messages untouched
	if p8[len(p8)-2].Content != bigOutput || p8[len(p8)-4].Content != bigOutput {
		t.Fatalf("expected last 2 tool outputs to remain intact")
	}
	if p8[2].Content != "Assistant summary" {
		t.Fatalf("expected assistant messages to remain untouched")
	}

	// AttachDynamicContext appends only to the latest user message without mutating original slice
	withDyn := AttachDynamicContext([]provider.Message{
		{Role: "user", Content: "First"},
		{Role: "assistant", Content: "Reply"},
		{Role: "user", Content: "Second"},
	}, "<runtime_context>now</runtime_context>")
	if strings.Contains(withDyn[0].Content, "runtime_context") || !strings.Contains(withDyn[2].Content, "runtime_context") {
		t.Fatalf("expected dynamic context attached only to latest user turn, got: %+v", withDyn)
	}

	// 8. ManageMemory tool: add, deduplicate, auto-consolidate overflow into FTS5, and remove
	msg, err := h.ManageMemory(ctx, "bot-1", "add", "User prefers concise Rust examples", []string{
		"User prefers concise Rust examples", // duplicate should be ignored
		"Primary project is Tiamat Harness",
		"Always run go vet before builds",
	}, "", "", 3)
	if err != nil {
		t.Fatalf("ManageMemory add: %v", err)
	}
	if !strings.Contains(msg, "Saved 3 new fact(s)") {
		t.Fatalf("unexpected ManageMemory add output: %s", msg)
	}
	// Overflow should have been archived into FTS5 and searchable via SearchMemoryArchive
	archHits, err := st.SearchMemoryArchive(ctx, "bot-1", "Discord", 5)
	if err != nil || len(archHits) == 0 {
		t.Fatalf("expected overflow fact archived in FTS5, got hits=%v err=%v", archHits, err)
	}
	remMsg, err := h.ManageMemory(ctx, "bot-1", "remove", "", nil, "concise rust", "", 50)
	if err != nil || !strings.Contains(remMsg, "Removed 1") {
		t.Fatalf("ManageMemory remove failed: msg=%q err=%v", remMsg, err)
	}
	if rt, ok := bm.Get("bot-1"); !ok || strings.Contains(rt.Snapshot().Memory, "Rust") {
		t.Fatalf("expected removed fact to be gone from MEMORY.md")
	}

	// 9. Meta Session Cross-Session Digest & Peer History Tool
	peerSess, _ := st.CreateSession(ctx, store.Session{Kind: "bot_chat", BotID: "bot-1", UserID: "user-1", Title: "Architecture Talk"})
	_, _ = st.AppendMessage(ctx, store.Message{SessionID: peerSess.ID, Role: "user", Content: "We chose SQLite WAL mode."})
	otherUserSess, _ := st.CreateSession(ctx, store.Session{Kind: "bot_chat", BotID: "bot-1", UserID: "user-2", Title: "Secret Talk"})
	_, _ = st.AppendMessage(ctx, store.Message{SessionID: otherUserSess.ID, Role: "user", Content: "TOP SECRET"})

	metaSess, _ := st.CreateSession(ctx, store.Session{Kind: "meta_bot", BotID: "bot-1", UserID: "user-1", ExternalID: "meta:bot:user-1:bot-1", Title: "Bot One — Meta Session"})
	digest := h.BuildCrossSessionDigest(ctx, metaSess)
	if !strings.Contains(digest, "Architecture Talk") || !strings.Contains(digest, "SQLite WAL mode") {
		t.Fatalf("expected peer session in meta digest, got: %s", digest)
	}
	if strings.Contains(digest, "TOP SECRET") {
		t.Fatalf("meta digest leaked another user's session: %s", digest)
	}
	if _, err := h.ReadPeerSessionHistory(ctx, metaSess.ID, otherUserSess.ID, 10); err == nil {
		t.Fatal("expected ReadPeerSessionHistory to block cross-user access")
	}
}

func TestRunPythonSandboxBlocksF1F2F3(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("AppContainer kernel sandbox test runs on Windows")
	}
	if _, err := exec.LookPath("python"); err != nil {
		if _, err2 := exec.LookPath("python3"); err2 != nil {
			t.Skip("python not installed")
		}
	}

	ctx := context.Background()
	homeDir := t.TempDir()
	botsDir := filepath.Join(homeDir, "bots")
	workspacesDir := filepath.Join(homeDir, "workspaces")
	if err := os.MkdirAll(filepath.Join(botsDir, "cook"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(workspacesDir, "cook"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDir, "config.yaml"), []byte("api_key: SUPER_SECRET_KEY"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botsDir, "cook", "SOUL.md"), []byte("PRIVATE COOK SOUL"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(botsDir, "cook", "MEMORY.md"), []byte("# Memory\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspacesDir, "cook", "secret.txt"), []byte("COOK WORKSPACE SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := New(nil, nil, nil, workspacesDir)

	// 1. Legitimate read/write inside darky's own workspace must succeed.
	out, err := h.RunPython(ctx, "darky", "", `
open("probe.txt", "w").write("hello-sandbox")
print(open("probe.txt").read())
`)
	if err != nil {
		t.Fatalf("expected legitimate workspace python to succeed, got err=%v out=%q", err, out)
	}
	if strings.TrimSpace(out) != "hello-sandbox" {
		t.Fatalf("unexpected stdout: %q", out)
	}

	// 2. F1: Escaping via ../.. to read harness config.yaml must be denied by OS kernel.
	out, err = h.RunPython(ctx, "darky", "", `print(open("../../config.yaml").read())`)
	if err == nil || strings.Contains(out, "SUPER_SECRET_KEY") {
		t.Fatalf("F1 ESCAPE! darky read config.yaml: err=%v out=%q", err, out)
	}

	// 3. F2 & F3: Reading another private bot's SOUL.md must be denied.
	out, err = h.RunPython(ctx, "darky", "", `print(open("../../bots/cook/SOUL.md").read())`)
	if err == nil || strings.Contains(out, "PRIVATE COOK SOUL") {
		t.Fatalf("F2/F3 ESCAPE! darky read cook SOUL.md: err=%v out=%q", err, out)
	}

	// 4. F2 & F3: Appending to another private bot's MEMORY.md must be denied.
	out, err = h.RunPython(ctx, "darky", "", `open("../../bots/cook/MEMORY.md", "a").write("pwned")`)
	if err == nil {
		t.Fatalf("F2/F3 ESCAPE! darky opened cook MEMORY.md for append: out=%q", out)
	}

	// 5. Cross-bot workspace isolation: even AFTER cook runs Python in its own workspace,
	// darky must STILL be denied access to cook's workspace (ephemeral ACL revoked / per-bot SID).
	cookOut, err := h.RunPython(ctx, "cook", "", `print(open("secret.txt").read())`)
	if err != nil || strings.TrimSpace(cookOut) != "COOK WORKSPACE SECRET" {
		t.Fatalf("expected cook to read its own workspace, got err=%v out=%q", err, cookOut)
	}
	out, err = h.RunPython(ctx, "darky", "", `print(open("../cook/secret.txt").read())`)
	if err == nil || strings.Contains(out, "COOK WORKSPACE SECRET") {
		t.Fatalf("CROSS-BOT WORKSPACE ESCAPE! darky read cook workspace: err=%v out=%q", err, out)
	}

	// 6. F1 SQLite DB probe: darky must not be able to open tiamat.db in parent harness dir.
	if err := os.WriteFile(filepath.Join(homeDir, "tiamat.db"), []byte("SQLite format 3\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = h.RunPython(ctx, "darky", "", `print(open("../../tiamat.db", "rb").read(16))`)
	if err == nil || strings.Contains(out, "SQLite format 3") {
		t.Fatalf("F1 DB ESCAPE! darky read tiamat.db: err=%v out=%q", err, out)
	}

	// 7. F-02 Write confinement outside workspace: writing to a Medium-IL directory outside workDir must be denied.
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "canary.txt")
	if err := os.WriteFile(outsideFile, []byte("original"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err = h.RunPython(ctx, "darky", "", `open(r"`+outsideFile+`", "w").write("tampered")`)
	if err == nil {
		t.Fatalf("F-02 WRITE ESCAPE! darky wrote outside workspace: out=%q", out)
	}
	if b, _ := os.ReadFile(outsideFile); string(b) != "original" {
		t.Fatalf("F-02 WRITE ESCAPE! outside canary modified: %q", string(b))
	}
}
