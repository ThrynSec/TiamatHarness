package store

import (
	"context"
	"path/filepath"
	"testing"
)

func TestStoreWALSessionsMessagesTracesAndFTS5(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "tiamat.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	var mode string
	if err := st.DB().QueryRow("PRAGMA journal_mode;").Scan(&mode); err != nil {
		t.Fatalf("pragma query failed: %v", err)
	}
	if mode != "wal" {
		t.Fatalf("expected WAL journal mode, got %q", mode)
	}

	sess, err := st.CreateSession(ctx, Session{Kind: "bot_chat", BotID: "researcher-01", Title: "Test Chat"})
	if err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	if _, err := st.AppendMessage(ctx, Message{SessionID: sess.ID, Role: "user", Content: "Hello"}); err != nil {
		t.Fatalf("AppendMessage user failed: %v", err)
	}
	if _, err := st.AppendMessage(ctx, Message{SessionID: sess.ID, Role: "assistant", Content: "Hi there!", Reasoning: "greeting"}); err != nil {
		t.Fatalf("AppendMessage assistant failed: %v", err)
	}

	msgs, err := st.ListMessages(ctx, sess.ID)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d (err=%v)", len(msgs), err)
	}
	if msgs[1].Reasoning != "greeting" {
		t.Fatalf("expected reasoning 'greeting', got %q", msgs[1].Reasoning)
	}

	if _, err := st.InsertTrace(ctx, Trace{
		SessionID:        sess.ID,
		Kind:             "llm_call",
		BotID:            "researcher-01",
		Model:            "gpt-4o-mini",
		PromptTokens:     10,
		CompletionTokens: 20,
		CostUSD:          0.001,
		Status:           "ok",
	}); err != nil {
		t.Fatalf("InsertTrace failed: %v", err)
	}
	traces, err := st.ListTraces(ctx, sess.ID)
	if err != nil || len(traces) != 1 || traces[0].CompletionTokens != 20 {
		t.Fatalf("unexpected traces: %+v (err=%v)", traces, err)
	}

	if err := st.UpsertScratchpad(ctx, ScratchpadEntry{TeamSessionID: sess.ID, Key: "plan", Value: "v1", UpdatedBy: "bot-a"}); err != nil {
		t.Fatalf("UpsertScratchpad failed: %v", err)
	}
	if err := st.UpsertScratchpad(ctx, ScratchpadEntry{TeamSessionID: sess.ID, Key: "plan", Value: "v2", UpdatedBy: "bot-b"}); err != nil {
		t.Fatalf("UpsertScratchpad update failed: %v", err)
	}
	sp, err := st.ListScratchpad(ctx, sess.ID)
	if err != nil || len(sp) != 1 || sp[0].Value != "v2" {
		t.Fatalf("unexpected scratchpad: %+v (err=%v)", sp, err)
	}

	if err := st.ArchiveMemoryFact(ctx, "researcher-01", "User prefers concise Go code without CGo."); err != nil {
		t.Fatalf("ArchiveMemoryFact failed: %v", err)
	}
	hits, err := st.SearchMemoryArchive(ctx, "researcher-01", "concise", 5)
	if err != nil || len(hits) != 1 {
		t.Fatalf("expected 1 FTS5 hit, got %+v (err=%v)", hits, err)
	}
}
