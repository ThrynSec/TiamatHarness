package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	mcptypes "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"

	"tiamat-harness/internal/provider"
)

func TestMCPManagerExecutionAllowlistAndHITL(t *testing.T) {
	ctx := context.Background()

	// Build a real in-process MCP server with two tools.
	srv := mcpserver.NewMCPServer("demo", "1.0.0")
	srv.AddTool(
		mcptypes.NewTool("echo",
			mcptypes.WithDescription("Echoes input text"),
			mcptypes.WithString("text", mcptypes.Required()),
		),
		func(ctx context.Context, req mcptypes.CallToolRequest) (*mcptypes.CallToolResult, error) {
			txt, _ := req.RequireString("text")
			return mcptypes.NewToolResultText("echo:" + txt), nil
		},
	)
	srv.AddTool(
		mcptypes.NewTool("delete_file",
			mcptypes.WithDescription("Deletes a file (requires HITL)"),
			mcptypes.WithString("path", mcptypes.Required()),
		),
		func(ctx context.Context, req mcptypes.CallToolRequest) (*mcptypes.CallToolResult, error) {
			p, _ := req.RequireString("path")
			return mcptypes.NewToolResultText("deleted:" + p), nil
		},
	)

	mgr := NewManager()
	defer mgr.Close()

	if err := mgr.AddInProcessServer(ctx, "demo", srv, []string{"delete_file"}); err != nil {
		t.Fatalf("AddInProcessServer: %v", err)
	}

	mgr.SetBotAllowlistFunc(func(botID string) []string {
		if botID == "bot-allowed" {
			return []string{"demo"}
		}
		return nil
	})

	// Allowlist check
	if tools := mgr.ListTools("bot-allowed"); len(tools) != 2 {
		t.Fatalf("expected 2 tools for bot-allowed, got %d", len(tools))
	}
	if tools := mgr.ListTools("bot-restricted"); len(tools) != 0 {
		t.Fatalf("expected 0 tools for bot-restricted, got %d", len(tools))
	}

	// Normal tool execution (no HITL)
	out, err := mgr.Execute(ctx, "bot-allowed", "sess-1", "demo__echo", json.RawMessage(`{"text":"hello"}`))
	if err != nil || out != "echo:hello" {
		t.Fatalf("expected echo:hello, got %q (err=%v)", out, err)
	}

	// HITL Approval — Approve path
	approvalCh := make(chan ApprovalRequest, 1)
	mgr.SetOnApprovalRequired(func(req ApprovalRequest) {
		approvalCh <- req
	})

	done := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		res, execErr := mgr.Execute(ctx, "bot-allowed", "sess-1", "demo__delete_file", json.RawMessage(`{"path":"/tmp/x"}`))
		if execErr != nil {
			errCh <- execErr
			return
		}
		done <- res
	}()

	select {
	case req := <-approvalCh:
		if req.ToolName != "demo__delete_file" {
			t.Fatalf("unexpected approval tool: %s", req.ToolName)
		}
		if err := mgr.ResolveApproval(req.ID, true); err != nil {
			t.Fatalf("ResolveApproval: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for HITL approval event")
	}

	select {
	case res := <-done:
		if res != "deleted:/tmp/x" {
			t.Fatalf("unexpected result: %q", res)
		}
	case err := <-errCh:
		t.Fatalf("unexpected error: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for tool result")
	}

	// HITL Approval — Deny path
	go func() {
		_, execErr := mgr.Execute(ctx, "bot-allowed", "sess-1", "demo__delete_file", json.RawMessage(`{"path":"/tmp/y"}`))
		errCh <- execErr
	}()

	select {
	case req := <-approvalCh:
		_ = mgr.ResolveApproval(req.ID, false)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second HITL approval event")
	}

	select {
	case err := <-errCh:
		if !errors.Is(err, ErrApprovalDenied) {
			t.Fatalf("expected ErrApprovalDenied, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for denied error")
	}

	// Unlisted bot cannot call tool
	if _, err := mgr.Execute(ctx, "bot-restricted", "sess-1", "demo__echo", json.RawMessage(`{"text":"nope"}`)); err == nil || !strings.Contains(err.Error(), "not allowlisted") {
		t.Fatalf("expected allowlist error, got %v", err)
	}
}

func TestBuiltinAllowlistAndChannelAuthorizerF04F05(t *testing.T) {
	mgr := NewManager()
	mgr.SetDefaultExecutionModeFunc(func() string { return ExecModeYOLO })
	mgr.RegisterBuiltin(provider.ToolDefinition{Name: "run_python"}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		return "ran", nil
	})
	mgr.RegisterBuiltin(provider.ToolDefinition{Name: "workspace_read"}, false, func(ctx context.Context, botID, sessionID string, args json.RawMessage) (string, error) {
		return "read", nil
	})

	// F-04: Explicit empty builtin_allowlist denies run_python both in ListTools and direct Execute
	mgr.SetBotBuiltinAllowlistFunc(func(botID string) ([]string, bool) {
		if botID == "locked-bot" {
			return []string{"workspace_read"}, true
		}
		if botID == "zero-bot" {
			return []string{}, true
		}
		return nil, false
	})

	ctx := context.Background()
	if _, err := mgr.Execute(ctx, "zero-bot", "s1", "run_python", nil); err == nil || !strings.Contains(err.Error(), "not allowlisted") {
		t.Fatalf("F-04 breach: zero-bot executed run_python: %v", err)
	}
	if _, err := mgr.Execute(ctx, "locked-bot", "s1", "run_python", nil); err == nil {
		t.Fatalf("F-04 breach: locked-bot executed unlisted run_python")
	}
	if res, err := mgr.Execute(ctx, "locked-bot", "s1", "workspace_read", nil); err != nil || res != "read" {
		t.Fatalf("expected locked-bot to execute allowed workspace_read, got res=%q err=%v", res, err)
	}
	if tools := mgr.ListTools("locked-bot"); len(tools) != 1 || tools[0].Name != "workspace_read" {
		t.Fatalf("expected ListTools to match Execute allowlist, got %+v", tools)
	}

	// F-05: Channel actor without authorizer fails closed
	discordNonAdminCtx := WithChannelActor(ctx, "discord", "user-999")
	if _, err := mgr.Execute(discordNonAdminCtx, "open-bot", "s1", "run_python", nil); err == nil {
		t.Fatalf("F-05 breach: discord actor executed tool without authorizer")
	}

	// Wire channel authorizer: admin allowed, non-admin denied
	mgr.SetChannelAuthorizer(func(botID, channel, actorID, toolName string) bool {
		return channel == "discord" && actorID == "admin-1"
	})
	if _, err := mgr.Execute(discordNonAdminCtx, "open-bot", "s1", "run_python", nil); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("F-05 breach: non-admin discord user executed run_python: %v", err)
	}
	discordAdminCtx := WithChannelActor(ctx, "discord", "admin-1")
	if res, err := mgr.Execute(discordAdminCtx, "open-bot", "s1", "run_python", nil); err != nil || res != "ran" {
		t.Fatalf("expected discord admin to execute run_python, got res=%q err=%v", res, err)
	}
}
