package swarm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"tiamat-harness/internal/config"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

func TestSwarmParallelWorkersAndMaxDepth(t *testing.T) {
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string `json:"role"`
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		reply := "Done: " + body.Messages[len(body.Messages)-1].Content

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":5}}\n\n", reply)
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

	cfg := &config.Config{
		HomeDir:  dir,
		Defaults: config.DefaultsConfig{Provider: "mock", Model: "m1"},
		Providers: []config.ProviderConfig{
			{Name: "mock", Protocol: "openai", BaseURL: mockLLM.URL, Models: []config.ModelConfig{{ID: "m1", InputCostPer1M: 1, OutputCostPer1M: 2}}},
		},
	}
	reg, err := provider.NewRegistry(cfg)
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	mm := mcp.NewManager()
	defer mm.Close()

	var events []string
	runner := NewRunner(st, reg, mm, func(sessionID, eventType string, data any) {
		events = append(events, eventType)
	})
	runner.RegisterTool()

	ctx := context.Background()
	sess, _ := st.CreateSession(ctx, store.Session{Kind: "bot_chat", BotID: "parent-bot"})

	// Spawn 2 parallel Swarm workers
	results, err := runner.SpawnParallel(ctx, "parent-bot", sess.ID, "parent-trace-1", []SpawnRequest{
		{Role: "Worker-A", Instructions: "Analyze topic A", TimeoutSec: 10},
		{Role: "Worker-B", Instructions: "Analyze topic B", TimeoutSec: 10},
	})
	if err != nil {
		t.Fatalf("SpawnParallel failed: %v", err)
	}
	if len(results) != 2 || !strings.Contains(results[0].Result, "topic A") || !strings.Contains(results[1].Result, "topic B") {
		t.Fatalf("unexpected parallel results: %+v", results)
	}

	// Verify traces saved to SQLite
	traces, err := st.ListTraces(ctx, sess.ID)
	if err != nil || len(traces) != 2 {
		t.Fatalf("expected 2 swarm_agent traces, got %d (err=%v)", len(traces), err)
	}
	if len(events) < 4 {
		t.Fatalf("expected >=4 swarm_update events, got %d", len(events))
	}

	// Verify max_depth = 1 blocks nested spawning
	nestedCtx := WithDepth(ctx, 1)
	if _, err := runner.Spawn(nestedCtx, "parent-bot", sess.ID, "", SpawnRequest{Role: "ForkBomb", Instructions: "boom"}); err == nil || !strings.Contains(err.Error(), "max_depth") {
		t.Fatalf("expected max_depth error, got %v", err)
	}

	// Verify Swarm Allowed Models checklist enforcement
	runner.SetAllowedModelsResolver(func(botID string) []string {
		if botID == "custom-bot" {
			return []string{"mock/fast-model"}
		}
		return []string{"mock/m1"}
	})

	// Allowed model succeeds
	resOK, err := runner.Spawn(ctx, "parent-bot", sess.ID, "", SpawnRequest{
		Role:             "Allowed",
		Instructions:     "check allowed",
		ProviderOverride: "mock",
		ModelOverride:    "m1",
	})
	if err != nil || resOK.Model != "mock/m1" {
		t.Fatalf("expected allowed swarm model mock/m1 to succeed, got err=%v res=%+v", err, resOK)
	}

	// Disallowed model is rejected with a clear error listing allowed models
	if _, err := runner.Spawn(ctx, "parent-bot", sess.ID, "", SpawnRequest{
		Role:             "Disallowed",
		Instructions:     "try forbidden model",
		ProviderOverride: "mock",
		ModelOverride:    "expensive-unlisted",
	}); err == nil || !strings.Contains(err.Error(), "not in the allowed swarm models checklist") {
		t.Fatalf("expected allowlist rejection, got %v", err)
	}

	// Defaulting to first allowed model when caller omits overrides
	resDefault, err := runner.Spawn(ctx, "parent-bot", sess.ID, "", SpawnRequest{
		Role:         "DefaultAllowed",
		Instructions: "omit model override",
	})
	if err != nil || resDefault.Model != "mock/m1" {
		t.Fatalf("expected default to first allowed model mock/m1, got err=%v res=%+v", err, resDefault)
	}
}
