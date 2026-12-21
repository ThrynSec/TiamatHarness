package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// OpenAIClient connects to any OpenAI-compatible /chat/completions endpoint.
type OpenAIClient struct {
	BaseURL       string
	APIKey        string
	CustomHeaders map[string]string
	HTTPClient    *http.Client
}

func NewOpenAIClient(baseURL, apiKey string, customHeaders map[string]string) *OpenAIClient {
	return &OpenAIClient{
		BaseURL:       strings.TrimRight(baseURL, "/"),
		APIKey:        apiKey,
		CustomHeaders: customHeaders,
		HTTPClient:    &http.Client{Timeout: 5 * time.Minute},
	}
}

type openAIRequest struct {
	Model           string              `json:"model"`
	Messages        []openAIMessage     `json:"messages"`
	Tools           []openAITool        `json:"tools,omitempty"`
	MaxTokens       int                 `json:"max_tokens,omitempty"`
	Temperature     *float64            `json:"temperature,omitempty"`
	ReasoningEffort string              `json:"reasoning_effort,omitempty"`
	Stream          bool                `json:"stream"`
	StreamOptions   *openAIStreamOption `json:"stream_options,omitempty"`
}

type openAIStreamOption struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
	Name       string           `json:"name,omitempty"`
}

type openAITool struct {
	Type     string         `json:"type"`
	Function openAIFunction `json:"function"`
}

type openAIFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type openAIToolCall struct {
	Index    int    `json:"index,omitempty"`
	ID       string `json:"id,omitempty"`
	Type     string `json:"type,omitempty"`
	Function struct {
		Name      string `json:"name,omitempty"`
		Arguments string `json:"arguments,omitempty"`
	} `json:"function"`
}

type openAIStreamResponse struct {
	Choices []struct {
		Delta struct {
			Content          json.RawMessage  `json:"content"`
			ReasoningContent string           `json:"reasoning_content"`
			Reasoning        string           `json:"reasoning"`
			ToolCalls        []openAIToolCall `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails *struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// extractOpenAIDeltaContent handles both plain string delta.content (OpenAI, Qwen, etc.)
// and structured array delta.content (Mistral Magistral / multimodal content blocks).
func extractOpenAIDeltaContent(raw json.RawMessage) (content string, reasoning string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s, ""
		}
		return "", ""
	}
	if trimmed[0] != '[' {
		return "", ""
	}
	var blocks []struct {
		Type     string          `json:"type"`
		Text     string          `json:"text"`
		Thinking json.RawMessage `json:"thinking"`
	}
	if err := json.Unmarshal(trimmed, &blocks); err != nil {
		return "", ""
	}
	var cBuf, rBuf strings.Builder
	for _, b := range blocks {
		switch b.Type {
		case "thinking", "reasoning":
			if b.Text != "" {
				rBuf.WriteString(b.Text)
			}
			t := bytes.TrimSpace(b.Thinking)
			if len(t) > 0 && !bytes.Equal(t, []byte("null")) {
				if t[0] == '"' {
					var s string
					if json.Unmarshal(t, &s) == nil {
						rBuf.WriteString(s)
					}
				} else if t[0] == '[' {
					var inner []struct {
						Text string `json:"text"`
					}
					if json.Unmarshal(t, &inner) == nil {
						for _, part := range inner {
							rBuf.WriteString(part.Text)
						}
					}
				}
			}
		default:
			if b.Text != "" {
				cBuf.WriteString(b.Text)
			}
		}
	}
	return cBuf.String(), rBuf.String()
}

func (c *OpenAIClient) StreamChat(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error) {
	msgs := make([]openAIMessage, 0, len(req.Messages)+1)
	if req.System != "" {
		msgs = append(msgs, openAIMessage{Role: "system", Content: req.System})
	}
	for _, m := range req.Messages {
		om := openAIMessage{
			Role:       m.Role,
			ToolCallID: m.ToolCallID,
		}
		// Only attach `name` on tool messages; providers like Mistral strictly forbid `name` on assistant/user messages (HTTP 422).
		if m.Role == "tool" {
			om.Name = m.Name
		}
		if len(m.Parts) > 0 {
			parts := make([]map[string]any, 0, len(m.Parts))
			for _, p := range m.Parts {
				if p.Type == "image_url" && p.ImageURL != "" {
					parts = append(parts, map[string]any{
						"type":      "image_url",
						"image_url": map[string]any{"url": p.ImageURL},
					})
				} else {
					parts = append(parts, map[string]any{
						"type": "text",
						"text": p.Text,
					})
				}
			}
			om.Content = parts
		} else {
			om.Content = m.Content
		}
		for _, tc := range m.ToolCalls {
			otc := openAIToolCall{ID: tc.ID, Type: "function"}
			otc.Function.Name = tc.Name
			otc.Function.Arguments = tc.Arguments
			om.ToolCalls = append(om.ToolCalls, otc)
		}
		msgs = append(msgs, om)
	}

	var tools []openAITool
	for _, t := range req.Tools {
		params := t.Parameters
		if len(params) == 0 {
			params = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		tools = append(tools, openAITool{
			Type: "function",
			Function: openAIFunction{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  params,
			},
		})
	}

	payload := openAIRequest{
		Model:           req.Model,
		Messages:        msgs,
		Tools:           tools,
		MaxTokens:       req.MaxTokens,
		Temperature:     req.Temperature,
		ReasoningEffort: req.ReasoningEffort,
		Stream:          true,
		StreamOptions:   &openAIStreamOption{IncludeUsage: true},
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal openai request: %w", err)
	}

	endpoint := c.BaseURL + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create openai request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	for k, v := range c.CustomHeaders {
		httpReq.Header.Set(k, v)
	}

	client := c.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("openai request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("openai HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	ch := make(chan StreamChunk, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

		accTools := map[int]*ToolCall{}
		var finishReason string
		var finalUsage *Usage

		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, ":") {
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "[DONE]" {
				break
			}

			var evt openAIStreamResponse
			if err := json.Unmarshal([]byte(data), &evt); err != nil {
				ch <- StreamChunk{Err: fmt.Errorf("decode openai stream chunk: %w", err)}
				return
			}

			if evt.Usage != nil {
				u := &Usage{
					PromptTokens:     evt.Usage.PromptTokens,
					CompletionTokens: evt.Usage.CompletionTokens,
				}
				if evt.Usage.PromptTokensDetails != nil {
					u.CachedTokens = evt.Usage.PromptTokensDetails.CachedTokens
				}
				finalUsage = u
			}

			for _, choice := range evt.Choices {
				contentDelta, contentReasoning := extractOpenAIDeltaContent(choice.Delta.Content)
				reasoning := choice.Delta.ReasoningContent
				if reasoning == "" {
					reasoning = choice.Delta.Reasoning
				}
				if contentReasoning != "" {
					reasoning += contentReasoning
				}
				if reasoning != "" || contentDelta != "" {
					ch <- StreamChunk{
						ContentDelta:   contentDelta,
						ReasoningDelta: reasoning,
					}
				}
				for _, tc := range choice.Delta.ToolCalls {
					entry, ok := accTools[tc.Index]
					if !ok {
						entry = &ToolCall{}
						accTools[tc.Index] = entry
					}
					if tc.ID != "" {
						entry.ID = tc.ID
					}
					if tc.Function.Name != "" {
						entry.Name += tc.Function.Name
					}
					if tc.Function.Arguments != "" {
						entry.Arguments += tc.Function.Arguments
					}
				}
				if choice.FinishReason != nil && *choice.FinishReason != "" {
					finishReason = *choice.FinishReason
				}
			}
		}

		if err := scanner.Err(); err != nil {
			ch <- StreamChunk{Err: fmt.Errorf("read openai stream: %w", err)}
			return
		}

		var completedTools []ToolCall
		if len(accTools) > 0 {
			indices := make([]int, 0, len(accTools))
			for idx := range accTools {
				indices = append(indices, idx)
			}
			sort.Ints(indices)
			for _, idx := range indices {
				completedTools = append(completedTools, *accTools[idx])
			}
		}

		if len(completedTools) > 0 || finalUsage != nil || finishReason != "" {
			ch <- StreamChunk{
				ToolCalls:    completedTools,
				Usage:        finalUsage,
				FinishReason: finishReason,
			}
		}
	}()

	return ch, nil
}
