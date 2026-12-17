package harness

import (
	"context"
	"path/filepath"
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

	// 8. Meta Session Cross-Session Digest & Peer History Tool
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
