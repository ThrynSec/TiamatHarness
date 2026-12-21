package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAIClientStreamChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected auth header: %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		chunks := []string{
			`{"choices":[{"delta":{"reasoning_content":"Thinking..."}}]}`,
			`{"choices":[{"delta":{"content":"Hello "}}]}`,
			`{"choices":[{"delta":{"content":"world!"}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_time","arguments":"{\"tz\":"}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\"UTC\"}"}}]},"finish_reason":"tool_calls"}]}`,
			`{"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":8,"prompt_tokens_details":{"cached_tokens":4}}}`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "data: %s\n\n", c)
			flusher.Flush()
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
		flusher.Flush()
	}))
	defer srv.Close()

	client := NewOpenAIClient(srv.URL, "test-key", nil)
	ch, err := client.StreamChat(context.Background(), ChatRequest{
		Model:    "gpt-4o-mini",
		System:   "Be brief.",
		Messages: []Message{{Role: "user", Content: "Hi"}},
		Tools:    []ToolDefinition{{Name: "get_time", Parameters: json.RawMessage(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatalf("StreamChat failed: %v", err)
	}

	var content, reasoning string
	var tools []ToolCall
	var usage *Usage
	for c := range ch {
		if c.Err != nil {
			t.Fatalf("stream err: %v", c.Err)
		}
		content += c.ContentDelta
		reasoning += c.ReasoningDelta
		tools = append(tools, c.ToolCalls...)
		if c.Usage != nil {
			usage = c.Usage
		}
	}

	if reasoning != "Thinking..." {
		t.Fatalf("expected reasoning 'Thinking...', got %q", reasoning)
	}
	if content != "Hello world!" {
		t.Fatalf("expected content 'Hello world!', got %q", content)
	}
	if len(tools) != 1 || tools[0].Name != "get_time" || tools[0].Arguments != `{"tz":"UTC"}` {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	if usage == nil || usage.PromptTokens != 12 || usage.CompletionTokens != 8 || usage.CachedTokens != 4 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestAnthropicClientStreamChat(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/messages" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("x-api-key") != "ant-key" {
			t.Errorf("unexpected x-api-key: %q", r.Header.Get("x-api-key"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		events := []string{
			"event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":25,\"cache_read_input_tokens\":5}}}\n\n",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"thinking\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"Let me check.\"}}\n\n",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":{\"type\":\"text\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":{\"type\":\"text_delta\",\"text\":\"All good!\"}}\n\n",
			"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":2,\"content_block\":{\"type\":\"tool_use\",\"id\":\"tu_1\",\"name\":\"lookup\"}}\n\n",
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":2,\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"q\\\":\\\"go\\\"}\"}}\n\n",
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":14}}\n\n",
			"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n",
		}
		for _, e := range events {
			fmt.Fprint(w, e)
			flusher.Flush()
		}
	}))
	defer srv.Close()

	client := NewAnthropicClient(srv.URL, "ant-key", nil)
	ch, err := client.StreamChat(context.Background(), ChatRequest{
		Model:          "claude-3-7-sonnet-latest",
		System:         "Be helpful.",
		Messages:       []Message{{Role: "user", Content: "Check"}},
		ThinkingBudget: 1024,
	})
	if err != nil {
		t.Fatalf("StreamChat failed: %v", err)
	}

	var content, reasoning string
	var tools []ToolCall
	var usage *Usage
	for c := range ch {
		if c.Err != nil {
			t.Fatalf("stream err: %v", c.Err)
		}
		content += c.ContentDelta
		reasoning += c.ReasoningDelta
		tools = append(tools, c.ToolCalls...)
		if c.Usage != nil {
			usage = c.Usage
		}
	}

	if reasoning != "Let me check." {
		t.Fatalf("expected reasoning 'Let me check.', got %q", reasoning)
	}
	if content != "All good!" {
		t.Fatalf("expected content 'All good!', got %q", content)
	}
	if len(tools) != 1 || tools[0].ID != "tu_1" || tools[0].Name != "lookup" || !strings.Contains(tools[0].Arguments, `"go"`) {
		t.Fatalf("unexpected tools: %+v", tools)
	}
	if usage == nil || usage.PromptTokens != 25 || usage.CompletionTokens != 14 || usage.CachedTokens != 5 {
		t.Fatalf("unexpected usage: %+v", usage)
	}
}

func TestMistralArrayDeltaContent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody struct {
			Messages []map[string]any `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		for i, m := range reqBody.Messages {
			if m["role"] != "tool" {
				if _, hasName := m["name"]; hasName {
					t.Errorf("message %d (role=%v) must not include 'name' field for Mistral compatibility", i, m["role"])
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		chunks := []string{
			`data: {"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"Step 1. "}]}]}}]}`,
			`data: {"choices":[{"delta":{"content":[{"type":"text","text":"Bonjour "}]}}]}`,
			`data: {"choices":[{"delta":{"content":[{"type":"text","text":"Mistral!"}]},"finish_reason":"stop"}]}`,
			`data: [DONE]`,
		}
		for _, c := range chunks {
			fmt.Fprintf(w, "%s\n\n", c)
			flusher.Flush()
		}
	}))
	defer srv.Close()

	client := NewOpenAIClient(srv.URL, "mistral-key", nil)
	ch, err := client.StreamChat(context.Background(), ChatRequest{
		Model: "magistral-medium-latest",
		Messages: []Message{
			{Role: "user", Name: "alice", Content: "Hi"},
			{Role: "assistant", Name: "darky", Content: "Hello"},
			{Role: "user", Name: "alice", Content: "Follow up"},
		},
	})
	if err != nil {
		t.Fatalf("StreamChat failed: %v", err)
	}

	var content, reasoning string
	for c := range ch {
		if c.Err != nil {
			t.Fatalf("unexpected stream error: %v", c.Err)
		}
		content += c.ContentDelta
		reasoning += c.ReasoningDelta
	}
	if reasoning != "Step 1. " {
		t.Fatalf("expected reasoning 'Step 1. ', got %q", reasoning)
	}
	if content != "Bonjour Mistral!" {
		t.Fatalf("expected content 'Bonjour Mistral!', got %q", content)
	}
}
