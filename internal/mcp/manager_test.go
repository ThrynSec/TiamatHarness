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
