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
	if len(cfg2.Providers) != 9 {
		t.Fatalf("expected 9 preset providers, got %d", len(cfg2.Providers))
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
