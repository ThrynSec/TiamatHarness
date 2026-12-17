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
	forked, err := h.ForkSession(ctx, sess.ID, m1.ID, "")
	if err != nil || forked.ParentSessionID != sess.ID {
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
}
