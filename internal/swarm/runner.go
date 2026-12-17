package swarm

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/store"
)

type ctxDepthKey struct{}

// WithDepth attaches the current swarm recursion depth to ctx.
func WithDepth(ctx context.Context, depth int) context.Context {
	return context.WithValue(ctx, ctxDepthKey{}, depth)
}

// Depth returns the current swarm recursion depth from ctx (0 for root bot).
func Depth(ctx context.Context) int {
	if v, ok := ctx.Value(ctxDepthKey{}).(int); ok {
		return v
	}
	return 0
}

// EventPublisher emits swarm_update SSE events.
type EventPublisher func(sessionID string, eventType string, data any)

// SpawnRequest defines an ephemeral sub-agent worker invocation.
type SpawnRequest struct {
	Role             string   `json:"role"`
	Instructions     string   `json:"instructions"`
	AllowedTools     []string `json:"allowed_tools,omitempty"`
	ProviderOverride string   `json:"provider_override,omitempty"`
	ModelOverride    string   `json:"model_override,omitempty"`
	TimeoutSec       int      `json:"timeout_sec,omitempty"`
	BudgetUSD        float64  `json:"budget_usd,omitempty"`
}

// SpawnResult is the structured summary returned to the parent bot.
type SpawnResult struct {
	TraceID          string  `json:"trace_id"`
	Role             string  `json:"role"`
	Status           string  `json:"status"`
	Result           string  `json:"result"`
	PromptTokens     int     `json:"prompt_tokens"`
	CompletionTokens int     `json:"completion_tokens"`
	CostUSD          float64 `json:"cost_usd"`
}

// Runner executes ephemeral, in-memory Swarm sub-agents with depth, timeout, and budget caps.
type Runner struct {
	store     *store.Store
	providers *provider.Registry
	mcp       *mcp.Manager
	publish   EventPublisher
	maxDepth  int
}

func NewRunner(st *store.Store, prov *provider.Registry, mm *mcp.Manager, publish EventPublisher) *Runner {
	return &Runner{
		store:     st,
		providers: prov,
		mcp:       mm,
		publish:   publish,
		maxDepth:  1, // spec default: max_depth = 1 prevents fork-bombing
	}
}

// RegisterTool registers the built-in `spawn_swarm_agent` tool in the MCP manager.
func (r *Runner) RegisterTool() {
	if r.mcp == nil {
		return
	}
	schema := json.RawMessage(`{
		"type": "object",
		"properties": {
			"role": {"type": "string", "description": "Short role name for the ephemeral worker"},
			"instructions": {"type": "string", "description": "Clear task instructions and desired output format"},
			"allowed_tools": {"type": "array", "items": {"type": "string"}, "description": "Optional subset of tool names this worker may use"},
			"provider_override": {"type": "string", "description": "Optional provider name override"},
			"model_override": {"type": "string", "description": "Optional model ID override"},
			"timeout_sec": {"type": "integer", "description": "Timeout in seconds (default 60)"},
			"budget_usd": {"type": "number", "description": "Maximum USD budget for this worker (default 0.25)"}
		},
		"required": ["role", "instructions"]
	}`)

	r.mcp.RegisterBuiltin(provider.ToolDefinition{
		Name:        "spawn_swarm_agent",
		Description: "Spawn an ephemeral, isolated in-memory sub-agent to perform a focused subtask and return a concise structured result.",
		Parameters:  schema,
	}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		var req SpawnRequest
		if err := json.Unmarshal(args, &req); err != nil {
			return "", fmt.Errorf("invalid spawn_swarm_agent args: %w", err)
		}
		res, err := r.Spawn(ctx, botID, sessionID, "", req)
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(res)
		return string(b), nil
	})
}

// SpawnParallel runs multiple Swarm workers concurrently inside an errgroup.Group.
func (r *Runner) SpawnParallel(ctx context.Context, parentBotID, sessionID, parentTraceID string, reqs []SpawnRequest) ([]SpawnResult, error) {
	results := make([]SpawnResult, len(reqs))
	g, gctx := errgroup.WithContext(ctx)

	for i, req := range reqs {
		idx := i
		rq := req
		g.Go(func() error {
			res, err := r.Spawn(gctx, parentBotID, sessionID, parentTraceID, rq)
			if err != nil {
				results[idx] = SpawnResult{Role: rq.Role, Status: "error", Result: err.Error()}
				return err
			}
			results[idx] = res
			return nil
		})
	}
	err := g.Wait()
	return results, err
}

// Spawn executes a single ephemeral Swarm worker in memory.
func (r *Runner) Spawn(ctx context.Context, parentBotID, sessionID, parentTraceID string, req SpawnRequest) (SpawnResult, error) {
	depth := Depth(ctx)
	if depth >= r.maxDepth {
		return SpawnResult{}, fmt.Errorf("swarm max_depth (%d) reached; nested spawning is prohibited", r.maxDepth)
	}
	if strings.TrimSpace(req.Role) == "" || strings.TrimSpace(req.Instructions) == "" {
		return SpawnResult{}, fmt.Errorf("role and instructions are required")
	}

	const (
		maxSwarmTimeout = 300 * time.Second
		maxSwarmBudget  = 1.00
	)
	timeout := time.Duration(req.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	if timeout > maxSwarmTimeout {
		timeout = maxSwarmTimeout
	}
	budget := req.BudgetUSD
	if budget <= 0 {
		budget = 0.25
	}
	if budget > maxSwarmBudget {
		budget = maxSwarmBudget
	}

	wctx, cancel := context.WithTimeout(WithDepth(ctx, depth+1), timeout)
	defer cancel()

	traceID := uuid.NewString()
	start := time.Now()
	r.emit(sessionID, traceID, req.Role, "running", "")

	client, provName, modelID, err := r.providers.Resolve(req.ProviderOverride, req.ModelOverride)
	if err != nil {
		r.emit(sessionID, traceID, req.Role, "error", err.Error())
		return SpawnResult{}, err
	}

	// Filter tools to allowed_tools and never allow recursive spawn_swarm_agent.
	allowed := make(map[string]bool, len(req.AllowedTools))
	var workerTools []provider.ToolDefinition
	if r.mcp != nil && len(req.AllowedTools) > 0 {
		for _, t := range req.AllowedTools {
			if t != "spawn_swarm_agent" {
				allowed[t] = true
			}
		}
		for _, t := range r.mcp.ListTools(parentBotID) {
			if allowed[t.Name] {
				workerTools = append(workerTools, t)
			}
		}
	}

	sysPrompt := fmt.Sprintf("You are an ephemeral Swarm worker with role %q. Complete the assigned task concisely and return a clear structured summary.", req.Role)
	msgs := []provider.Message{{Role: "user", Content: req.Instructions}}

	var totalPrompt, totalComp int
	var totalCost float64
	var finalText string

	const maxSteps = 5
	for step := 0; step < maxSteps; step++ {
		if totalCost > budget {
			err := fmt.Errorf("swarm worker exceeded budget ($%.4f > $%.4f)", totalCost, budget)
			r.recordTrace(ctx, sessionID, traceID, parentTraceID, parentBotID, modelID, totalPrompt, totalComp, totalCost, start, "error", err.Error())
			r.emit(sessionID, traceID, req.Role, "error", err.Error())
			return SpawnResult{}, err
		}

		stream, err := client.StreamChat(wctx, provider.ChatRequest{
			Model:    modelID,
			System:   sysPrompt,
			Messages: msgs,
			Tools:    workerTools,
		})
		if err != nil {
			r.recordTrace(ctx, sessionID, traceID, parentTraceID, parentBotID, modelID, totalPrompt, totalComp, totalCost, start, "error", err.Error())
			r.emit(sessionID, traceID, req.Role, "error", err.Error())
			return SpawnResult{}, err
		}

		var buf strings.Builder
		var toolCalls []provider.ToolCall
		for chunk := range stream {
			if chunk.Err != nil {
				r.recordTrace(ctx, sessionID, traceID, parentTraceID, parentBotID, modelID, totalPrompt, totalComp, totalCost, start, "error", chunk.Err.Error())
				r.emit(sessionID, traceID, req.Role, "error", chunk.Err.Error())
				return SpawnResult{}, chunk.Err
			}
			buf.WriteString(chunk.ContentDelta)
			if len(chunk.ToolCalls) > 0 {
				toolCalls = append(toolCalls, chunk.ToolCalls...)
			}
			if chunk.Usage != nil {
				totalPrompt += chunk.Usage.PromptTokens
				totalComp += chunk.Usage.CompletionTokens
				totalCost += r.providers.EstimateCost(provName, modelID, chunk.Usage)
			}
		}

		finalText = buf.String()
		msgs = append(msgs, provider.Message{Role: "assistant", Content: finalText, ToolCalls: toolCalls})

		if len(toolCalls) == 0 || r.mcp == nil {
			break
		}

		for _, tc := range toolCalls {
			if !allowed[tc.Name] || tc.Name == "spawn_swarm_agent" {
				msgs = append(msgs, provider.Message{
					Role:       "tool",
					Name:       tc.Name,
					ToolCallID: tc.ID,
					Content:    fmt.Sprintf("Error: tool %q is not permitted for this swarm worker", tc.Name),
				})
				continue
			}
			out, tErr := r.mcp.Execute(wctx, parentBotID, sessionID, tc.Name, json.RawMessage(tc.Arguments))
			if tErr != nil {
				out = "Error: " + tErr.Error()
			}
			msgs = append(msgs, provider.Message{
				Role:       "tool",
				Name:       tc.Name,
				ToolCallID: tc.ID,
				Content:    out,
			})
		}
	}

	r.recordTrace(ctx, sessionID, traceID, parentTraceID, parentBotID, modelID, totalPrompt, totalComp, totalCost, start, "ok", finalText)
	r.emit(sessionID, traceID, req.Role, "ok", truncate(finalText, 180))

	return SpawnResult{
		TraceID:          traceID,
		Role:             req.Role,
		Status:           "ok",
		Result:           finalText,
		PromptTokens:     totalPrompt,
		CompletionTokens: totalComp,
		CostUSD:          totalCost,
	}, nil
}

func (r *Runner) emit(sessionID, traceID, role, status, summary string) {
	if r.publish == nil || sessionID == "" {
		return
	}
	r.publish(sessionID, "swarm_update", map[string]any{
		"trace_id": traceID,
		"role":     role,
		"status":   status,
		"summary":  summary,
	})
}

func (r *Runner) recordTrace(ctx context.Context, sessionID, traceID, parentTraceID, botID, model string, pt, ct int, cost float64, start time.Time, status, summary string) {
	if r.store == nil || sessionID == "" {
		return
	}
	payload, _ := json.Marshal(map[string]any{"summary": truncate(summary, 500)})
	_, _ = r.store.InsertTrace(ctx, store.Trace{
		ID:               traceID,
		SessionID:        sessionID,
		ParentTraceID:    parentTraceID,
		Kind:             "swarm_agent",
		BotID:            botID,
		Model:            model,
		PromptTokens:     pt,
		CompletionTokens: ct,
		CostUSD:          cost,
		LatencyMs:        time.Since(start).Milliseconds(),
		Status:           status,
		PayloadJSON:      string(payload),
	})
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
