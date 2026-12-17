package provider

import (
	"context"
	"encoding/json"
)

// Client is the unified streaming LLM interface across OpenAI- and Anthropic-compatible endpoints.
type Client interface {
	StreamChat(ctx context.Context, req ChatRequest) (<-chan StreamChunk, error)
}

type ChatRequest struct {
	Model           string           `json:"model"`
	System          string           `json:"system,omitempty"`
	Messages        []Message        `json:"messages"`
	Tools           []ToolDefinition `json:"tools,omitempty"`
	MaxTokens       int              `json:"max_tokens,omitempty"`
	Temperature     *float64         `json:"temperature,omitempty"`
	ThinkingBudget  int              `json:"thinking_budget,omitempty"`
	ReasoningEffort string           `json:"reasoning_effort,omitempty"` // "" | "low" | "medium" | "high"
}

type Message struct {
	Role       string        `json:"role"` // "user" | "assistant" | "tool" | "system"
	Content    string        `json:"content,omitempty"`
	Parts      []ContentPart `json:"parts,omitempty"` // optional multimodal parts (text / image_url)
	ToolCalls  []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

type ContentPart struct {
	Type     string `json:"type"` // "text" | "image_url"
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	MimeType string `json:"mime_type,omitempty"`
}

type ToolDefinition struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"` // JSON Schema object
}

type ToolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON string
}

type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	CachedTokens     int `json:"cached_tokens"`
}

// StreamChunk represents a single streamed unit from an LLM provider.
type StreamChunk struct {
	ContentDelta   string     `json:"content_delta,omitempty"`
	ReasoningDelta string     `json:"reasoning_delta,omitempty"`
	ToolCalls      []ToolCall `json:"tool_calls,omitempty"` // finalized tool calls emitted once complete
	Usage          *Usage     `json:"usage,omitempty"`
	FinishReason   string     `json:"finish_reason,omitempty"`
	Err            error      `json:"-"`
}
