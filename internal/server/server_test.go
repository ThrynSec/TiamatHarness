package server

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"tiamat-harness/internal/config"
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
