package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadCreatesDefaultWorkspaceAndConfig(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Server.Port != 8420 {
		t.Fatalf("expected default port 8420, got %d", cfg.Server.Port)
	}
	for _, sub := range []string{"bots", "workspaces", "config.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, sub)); err != nil {
			t.Fatalf("expected %s to exist: %v", sub, err)
		}
	}

	// Reload should parse the written config with all 8 preconfigured providers and no unconfigured models.
	cfg2, err := Load(dir)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if len(cfg2.Providers) != 10 {
		t.Fatalf("expected 10 preset providers, got %d", len(cfg2.Providers))
	}
	for _, p := range cfg2.Providers {
		if len(p.Models) != 0 {
			t.Fatalf("expected provider %q to start with 0 unconfigured models, got %d", p.Name, len(p.Models))
		}
	}
}

func TestResolveAPIKey(t *testing.T) {
	t.Setenv("TIAMAT_TEST_KEY", "secret-from-env")
	p := ProviderConfig{APIKeyEnv: "TIAMAT_TEST_KEY"}
	if got := p.ResolveAPIKey(); got != "secret-from-env" {
		t.Fatalf("expected env key, got %q", got)
	}
	p2 := ProviderConfig{APIKeyEnv: "TIAMAT_TEST_KEY", APIKey: "saved-in-settings"}
	if got := p2.ResolveAPIKey(); got != "saved-in-settings" {
		t.Fatalf("expected inline settings key to take priority, got %q", got)
	}
}

func TestConfigEncryptsSecretsAtRestAndMigratesLegacyPlaintext(t *testing.T) {
	dir := t.TempDir()
	cfg := DefaultConfig(dir)
	cfg.Providers[0].APIKey = "sk-openai-never-plaintext"
	cfg.MCPServers["github"] = MCPServerConfig{
		Transport: "stdio",
		Command:   "npx",
		Env:       map[string]string{"GITHUB_TOKEN": "ghp_secret_token_999"},
		Headers:   map[string]string{"Authorization": "Bearer mcp-secret-header"},
	}
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}

	rawBytes, err := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatalf("read config.yaml: %v", err)
	}
	raw := string(rawBytes)
	for _, needle := range []string{"sk-openai-never-plaintext", "ghp_secret_token_999", "Bearer mcp-secret-header"} {
		if containsString(raw, needle) {
			t.Fatalf("plaintext secret %q leaked into config.yaml on disk!", needle)
		}
	}
	if !containsString(raw, "enc:") {
		t.Fatalf("expected enc: envelope in config.yaml, got:\n%s", raw)
	}

	// Reloading decrypts transparently back into memory
	loaded, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	p, ok := loaded.FindProvider("openai")
	if !ok || p.APIKey != "sk-openai-never-plaintext" {
		t.Fatalf("expected decrypted openai api_key, got %q", p.APIKey)
	}
	if loaded.MCPServers["github"].Env["GITHUB_TOKEN"] != "ghp_secret_token_999" {
		t.Fatalf("expected decrypted MCP env token, got %q", loaded.MCPServers["github"].Env["GITHUB_TOKEN"])
	}
	if loaded.MCPServers["github"].Headers["Authorization"] != "Bearer mcp-secret-header" {
		t.Fatalf("expected decrypted MCP header, got %q", loaded.MCPServers["github"].Headers["Authorization"])
	}

	// Legacy plaintext file is auto-migrated to encrypted form on Load
	legacyYAML := "providers:\n  - name: openai\n    protocol: openai\n    base_url: https://api.openai.com/v1\n    api_key: sk-legacy-plain-777\n"
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(legacyYAML), 0o600); err != nil {
		t.Fatalf("write legacy yaml: %v", err)
	}
	migrated, err := Load(dir)
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	p2, _ := migrated.FindProvider("openai")
	if p2.APIKey != "sk-legacy-plain-777" {
		t.Fatalf("expected legacy key readable in memory, got %q", p2.APIKey)
	}
	afterDisk, _ := os.ReadFile(filepath.Join(dir, "config.yaml"))
	if containsString(string(afterDisk), "sk-legacy-plain-777") || !containsString(string(afterDisk), "enc:") {
		t.Fatalf("expected legacy plaintext key to be auto-encrypted on disk")
	}
}

func containsString(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexString(s, sub) >= 0)
}

func indexString(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
