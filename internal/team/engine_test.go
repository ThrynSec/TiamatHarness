package team

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func TestTeamLeaderAndLeaderlessModes(t *testing.T) {
	var leaderStep atomic.Int32
	var leaderlessStep atomic.Int32

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		sys := ""
		if len(body.Messages) > 0 && body.Messages[0].Role == "system" {
			sys = body.Messages[0].Content
		}

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		if strings.Contains(sys, "You are the Leader of Team") {
			step := leaderStep.Add(1)
			if step == 1 {
				// Delegate to both teammates in parallel + update scratchpad
				fmt.Fprint(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"delegate_task","arguments":"{\"bot_id\":\"bot-b\",\"brief\":\"part B\"}"}},{"index":1,"id":"c2","type":"function","function":{"name":"delegate_task","arguments":"{\"bot_id\":\"bot-c\",\"brief\":\"part C\"}"}},{"index":2,"id":"c3","type":"function","function":{"name":"update_scratchpad","arguments":"{\"key\":\"status\",\"value\":\"delegated\"}"}}]},"finish_reason":"tool_calls"}]}`+"\n\n")
			} else {
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Synthesized final answer from B and C."},"finish_reason":"stop"}]}`+"\n\n")
			}
		} else if strings.Contains(sys, "delegated by your Team Leader") {
			fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Teammate artifact ready."},"finish_reason":"stop"}]}`+"\n\n")
		} else if strings.Contains(sys, "decentralized Team") {
			step := leaderlessStep.Add(1)
			switch step {
			case 1:
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Drafted outline. Over to @bot-b"},"finish_reason":"stop"}]}`+"\n\n")
			case 2:
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Reviewed outline. Over to @bot-c"},"finish_reason":"stop"}]}`+"\n\n")
			default:
				fmt.Fprint(w, `data: {"choices":[{"delta":{"content":"Final polish complete. CONSENSUS_REACHED"},"finish_reason":"stop"}]}`+"\n\n")
			}
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer mockLLM.Close()

	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "tiamat.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	bm, err := bot.NewManager(filepath.Join(dir, "bots"), filepath.Join(dir, "workspaces"))
	if err != nil {
		t.Fatalf("bot.NewManager: %v", err)
	}
	defer bm.Close()
	for _, id := range []string{"bot-a", "bot-b", "bot-c"} {
		_, _ = bm.CreateBot(bot.CreateBotInput{ID: id, Name: id})
	}

	cfg := &config.Config{
		HomeDir:   dir,
		Defaults:  config.DefaultsConfig{Provider: "mock", Model: "m1"},
		Providers: []config.ProviderConfig{{Name: "mock", Protocol: "openai", BaseURL: mockLLM.URL}},
	}
	reg, _ := provider.NewRegistry(cfg)

	var handoffs atomic.Int32
	eng, err := NewEngine(dir, st, bm, reg, func(sessionID, eventType string, data any) {
		if eventType == "team_handoff" {
			handoffs.Add(1)
		}
	})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	ctx := context.Background()

	// 1. Test Leader Mode (3-bot team)
	_, err = eng.Upsert(TeamConfig{
		ID:           "alpha-team",
		Name:         "Alpha Team",
		Mode:         "leader",
		LeaderBotID:  "bot-a",
		MemberBotIDs: []string{"bot-a", "bot-b", "bot-c"},
	})
	if err != nil {
		t.Fatalf("Upsert leader team: %v", err)
	}
	s1, _ := st.CreateSession(ctx, store.Session{Kind: "team", TeamID: "alpha-team", Title: "Leader Run"})
	ans1, err := eng.RunTurn(ctx, s1, "Build the spec")
	if err != nil {
		t.Fatalf("RunTurn leader failed: %v", err)
	}
	if !strings.Contains(ans1, "Synthesized final answer") {
		t.Fatalf("unexpected leader answer: %q", ans1)
	}
	sp, _ := st.ListScratchpad(ctx, s1.ID)
	if len(sp) != 1 || sp[0].Key != "status" {
		t.Fatalf("expected scratchpad entry, got %+v", sp)
	}

	// 2. Test Leaderless Mode (3-bot team, terminates on CONSENSUS_REACHED without looping)
	_, err = eng.Upsert(TeamConfig{
		ID:           "beta-team",
		Name:         "Beta Team",
		Mode:         "leaderless",
		MemberBotIDs: []string{"bot-a", "bot-b", "bot-c"},
		MaxTurns:     8,
	})
	if err != nil {
		t.Fatalf("Upsert leaderless team: %v", err)
	}
	s2, _ := st.CreateSession(ctx, store.Session{Kind: "team", TeamID: "beta-team", Title: "Leaderless Run"})
	ans2, err := eng.RunTurn(ctx, s2, "Review the plan")
	if err != nil {
		t.Fatalf("RunTurn leaderless failed: %v", err)
	}
	if !strings.Contains(ans2, "CONSENSUS_REACHED") {
		t.Fatalf("expected CONSENSUS_REACHED, got %q", ans2)
	}
	msgs, _ := st.ListMessages(ctx, s2.ID)
	if len(msgs) != 3 {
		t.Fatalf("expected 3 leaderless turns, got %d", len(msgs))
	}
	if handoffs.Load() < 4 {
		t.Fatalf("expected >=4 team_handoff events across both modes, got %d", handoffs.Load())
	}
}
