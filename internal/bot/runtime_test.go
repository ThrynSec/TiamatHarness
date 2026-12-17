package bot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBotHotReloadAndPromptCompilation(t *testing.T) {
	botsDir := filepath.Join(t.TempDir(), "bots")
	workDir := filepath.Join(t.TempDir(), "workspaces")

	mgr, err := NewManager(botsDir, workDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	rt, err := mgr.CreateBot(CreateBotInput{
		ID:     "researcher-01",
		Name:   "Researcher",
		Soul:   "Original soul: calm analyst.",
		Skills: "Always cite sources.",
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	if err := mgr.StartWatching(); err != nil {
		t.Fatalf("StartWatching: %v", err)
	}

	p1 := rt.CompileSystemPrompt(PromptOptions{Channel: "web", ActiveTools: []string{"fs__read"}})
	if !strings.Contains(p1, "Original soul: calm analyst.") || !strings.Contains(p1, "fs__read") {
		t.Fatalf("unexpected compiled prompt: %s", p1)
	}

	// Edit SOUL.md directly on disk and verify fsnotify hot-reloads it.
	soulPath := filepath.Join(botsDir, "researcher-01", "SOUL.md")
	if err := os.WriteFile(soulPath, []byte("Updated soul: pirate captain!"), 0o644); err != nil {
		t.Fatalf("write SOUL.md: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(rt.CompileSystemPrompt(PromptOptions{}), "pirate captain!") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(rt.CompileSystemPrompt(PromptOptions{}), "pirate captain!") {
		t.Fatalf("expected SOUL.md hot-reload, got: %s", rt.CompileSystemPrompt(PromptOptions{}))
	}

	// Test concurrent-safe AppendMemory
	if err := rt.AppendMemory("User likes Go."); err != nil {
		t.Fatalf("AppendMemory: %v", err)
	}
	if !strings.Contains(rt.Snapshot().Memory, "User likes Go.") {
		t.Fatalf("expected memory fact to be persisted")
	}
}
