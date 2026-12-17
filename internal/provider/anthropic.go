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

// AnthropicClient connects to any Anthropic-compatible /messages endpoint.
type AnthropicClient struct {
	BaseURL       string
	APIKey        string
	CustomHeaders map[string]string
	HTTPClient    *http.Client
}

func NewAnthropicClient(baseURL, apiKey string, customHeaders map[string]string) *AnthropicClient {
	return &AnthropicClient{
		BaseURL:       strings.TrimRight(baseURL, "/"),
		APIKey:        apiKey,
		CustomHeaders: customHeaders,
		HTTPClient:    &http.Client{Timeout: 5 * time.Minute},
	}
}

type anthropicCacheControl struct {
	Type string `json:"type"`
}

type anthropicSystemBlock struct {
	Type         string                 `json:"type"`
	Text         string                 `json:"text"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

type anthropicRequest struct {
	Model       string                 `json:"model"`
	MaxTokens   int                    `json:"max_tokens"`
	System      []anthropicSystemBlock `json:"system,omitempty"`
	Messages    []anthropicMessage     `json:"messages"`
	Tools       []anthropicTool        `json:"tools,omitempty"`
	Temperature *float64               `json:"temperature,omitempty"`
	Thinking    *anthropicThinking     `json:"thinking,omitempty"`
	Stream      bool                   `json:"stream"`
}

type anthropicThinking struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens"`
}

type anthropicMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type anthropicTool struct {
	Name         string                 `json:"name"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  json.RawMessage        `json:"input_schema"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
}

func (c *AnthropicClient) StreamChat(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}

	msgs := make([]anthropicMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		if m.Role == "system" {
			continue
		}
		if m.Role == "tool" {
			msgs = append(msgs, anthropicMessage{
				Role: "user",
				Content: []map[string]any{
					{
						"type":        "tool_result",
						"tool_use_id": m.ToolCallID,
						"content":     m.Content,
					},
				},
			})
			continue
		}
		if m.Role == "assistant" && len(m.ToolCalls) > 0 {
			blocks := make([]map[string]any, 0, len(m.ToolCalls)+1)
			if m.Content != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Content})
			}
			for _, tc := range m.ToolCalls {
				var input any = map[string]any{}
				if tc.Arguments != "" {
					_ = json.Unmarshal([]byte(tc.Arguments), &input)
				}
				blocks = append(blocks, map[string]any{
					"type":  "tool_use",
					"id":    tc.ID,
					"name":  tc.Name,
					"input": input,
				})
			}
			msgs = append(msgs, anthropicMessage{Role: "assistant", Content: blocks})
			continue
		}
		if len(m.Parts) > 0 {
			blocks := make([]map[string]any, 0, len(m.Parts))
			for _, p := range m.Parts {
				if p.Type == "image_url" && p.ImageURL != "" {
					if strings.HasPrefix(p.ImageURL, "data:") {
						// Parse data:<media_type>;base64,<data> for Anthropic native base64 vision
						rest := strings.TrimPrefix(p.ImageURL, "data:")
						meta, b64Data, ok := strings.Cut(rest, ",")
						mediaType := p.MimeType
						if mediaType == "" {
							mediaType = strings.TrimSuffix(meta, ";base64")
						}
						if ok && b64Data != "" {
							blocks = append(blocks, map[string]any{
								"type": "image",
								"source": map[string]any{
									"type":       "base64",
									"media_type": mediaType,
									"data":       b64Data,
								},
							})
						}
					} else {
						blocks = append(blocks, map[string]any{
							"type": "image",
							"source": map[string]any{
								"type": "url",
								"url":  p.ImageURL,
							},
						})
					}
				} else if p.Text != "" {
					blocks = append(blocks, map[string]any{"type": "text", "text": p.Text})
				}
			}
			msgs = append(msgs, anthropicMessage{Role: m.Role, Content: blocks})
			continue
		}
		msgs = append(msgs, anthropicMessage{Role: m.Role, Content: m.Content})
	}

	var tools []anthropicTool
	for i, t := range req.Tools {
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		at := anthropicTool{
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schema,
		}
		if i == len(req.Tools)-1 {
			at.CacheControl = &anthropicCacheControl{Type: "ephemeral"}
		}
		tools = append(tools, at)
	}

	var sysBlocks []anthropicSystemBlock
	if req.System != "" {
		sysBlocks = []anthropicSystemBlock{
			{
				Type:         "text",
				Text:         req.System,
				CacheControl: &anthropicCacheControl{Type: "ephemeral"},
			},
		}
	}

	payload := anthropicRequest{
		Model:       req.Model,
		MaxTokens:   maxTokens,
		System:      sysBlocks,
		Messages:    msgs,
		Tools:       tools,
		Temperature: req.Temperature,
		Stream:      true,
	}
	thinkingBudget := req.ThinkingBudget
	if thinkingBudget == 0 {
		switch strings.ToLower(req.ReasoningEffort) {
		case "low":
			thinkingBudget = 1024
		case "medium":
			thinkingBudget = 4096
		case "high":
			thinkingBudget = 12000
		}
	}
	if thinkingBudget > 0 {
		if maxTokens <= thinkingBudget {
			maxTokens = thinkingBudget + 4096
		}
		payload.MaxTokens = maxTokens
		payload.Thinking = &anthropicThinking{
			Type:         "enabled",
			BudgetTokens: thinkingBudget,
		}
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal anthropic request: %w", err)
	}

	endpoint := c.BaseURL + "/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("create anthropic request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	if c.APIKey != "" {
		httpReq.Header.Set("x-api-key", c.APIKey)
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
		return nil, fmt.Errorf("anthropic request failed: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	ch := make(chan StreamChunk, 32)
	go func() {
		defer close(ch)
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

		accTools := map[int]*ToolCall{}
		var usage Usage
		var hasUsage bool
		var finishReason string
		var currentEvent string

		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "event:") {
				currentEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				continue
			}
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}

			var env struct {
				Type    string `json:"type"`
				Index   int    `json:"index"`
				Message *struct {
					Usage *struct {
						InputTokens              int `json:"input_tokens"`
						OutputTokens             int `json:"output_tokens"`
						CacheReadInputTokens     int `json:"cache_read_input_tokens"`
						CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
					} `json:"usage"`
				} `json:"message"`
				ContentBlock *struct {
					Type string `json:"type"`
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"content_block"`
				Delta *struct {
					Type        string `json:"type"`
					Text        string `json:"text"`
					Thinking    string `json:"thinking"`
					PartialJSON string `json:"partial_json"`
					StopReason  string `json:"stop_reason"`
				} `json:"delta"`
				Usage *struct {
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
				Error *struct {
					Type    string `json:"type"`
					Message string `json:"message"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(data), &env); err != nil {
				ch <- StreamChunk{Err: fmt.Errorf("decode anthropic stream chunk: %w", err)}
				return
			}

			evtType := env.Type
			if evtType == "" {
				evtType = currentEvent
			}

			switch evtType {
			case "message_start":
				if env.Message != nil && env.Message.Usage != nil {
					usage.PromptTokens += env.Message.Usage.InputTokens
					usage.CompletionTokens += env.Message.Usage.OutputTokens
					usage.CachedTokens += env.Message.Usage.CacheReadInputTokens
					hasUsage = true
				}
			case "content_block_start":
				if env.ContentBlock != nil && env.ContentBlock.Type == "tool_use" {
					accTools[env.Index] = &ToolCall{
						ID:   env.ContentBlock.ID,
						Name: env.ContentBlock.Name,
					}
				}
			case "content_block_delta":
				if env.Delta == nil {
					continue
				}
				switch env.Delta.Type {
				case "text_delta":
					if env.Delta.Text != "" {
						ch <- StreamChunk{ContentDelta: env.Delta.Text}
					}
				case "thinking_delta":
					if env.Delta.Thinking != "" {
						ch <- StreamChunk{ReasoningDelta: env.Delta.Thinking}
					}
				case "input_json_delta":
					if entry, ok := accTools[env.Index]; ok {
						entry.Arguments += env.Delta.PartialJSON
					}
				}
			case "message_delta":
				if env.Delta != nil && env.Delta.StopReason != "" {
					finishReason = env.Delta.StopReason
				}
				if env.Usage != nil {
					usage.CompletionTokens = env.Usage.OutputTokens
					hasUsage = true
				}
			case "error":
				msg := "unknown anthropic stream error"
				if env.Error != nil && env.Error.Message != "" {
					msg = env.Error.Message
				}
				ch <- StreamChunk{Err: fmt.Errorf("anthropic stream error: %s", msg)}
				return
			}
		}

		if err := scanner.Err(); err != nil {
			ch <- StreamChunk{Err: fmt.Errorf("read anthropic stream: %w", err)}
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
				tc := *accTools[idx]
				if tc.Arguments == "" {
					tc.Arguments = "{}"
				}
				completedTools = append(completedTools, tc)
			}
		}

		var finalUsage *Usage
		if hasUsage {
			u := usage
			finalUsage = &u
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
