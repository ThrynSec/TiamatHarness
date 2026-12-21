package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/remote"
	"tiamat-harness/internal/secrets"
)

func TestV082DiscordTokenAndRemoteCookieEncryptedAtRest(t *testing.T) {
	dir := t.TempDir()
	secrets.Init(dir)

	// 1. Bot Discord token encrypted on disk in bot.yaml, decrypted in memory
	bm, err := bot.NewManager(filepath.Join(dir, "bots"), filepath.Join(dir, "workspaces"))
	if err != nil {
		t.Fatalf("bot.NewManager: %v", err)
	}
	defer bm.Close()
	if _, err := bm.CreateBot(bot.CreateBotInput{ID: "secbot", Name: "SecBot"}); err != nil {
		t.Fatalf("CreateBot: %v", err)
	}
	rawToken := "MTIzNDU2Nzg5.secret-discord-bot-token"
	yamlWithToken := "id: secbot\nname: SecBot\ndiscord:\n  enabled: false\n  token: \"" + rawToken + "\"\n"
	rt, err := bm.UpdateFile("secbot", "bot.yaml", yamlWithToken)
	if err != nil {
		t.Fatalf("UpdateFile: %v", err)
	}
	if rt.Snapshot().Config.Discord.Token != rawToken {
		t.Fatalf("expected decrypted discord token in memory, got %q", rt.Snapshot().Config.Discord.Token)
	}
	diskYAML, err := os.ReadFile(filepath.Join(dir, "bots", "secbot", "bot.yaml"))
	if err != nil {
		t.Fatalf("read bot.yaml: %v", err)
	}
	if strings.Contains(string(diskYAML), rawToken) || !strings.Contains(string(diskYAML), "enc:") {
		t.Fatalf("expected encrypted discord token on disk in bot.yaml, got:\n%s", string(diskYAML))
	}

	// 2. Legacy plaintext remotes.json cookie auto-migrated to encrypted form on disk
	legacyRemotes := `[{"id":"r1","owner_id":"superadmin","name":"Home","base_url":"https://tiamat.example.com","username":"alice","session_cookie":"secret-remote-cookie-xyz","status":"connected"}]`
	if err := os.WriteFile(filepath.Join(dir, "remotes.json"), []byte(legacyRemotes), 0o600); err != nil {
		t.Fatalf("write remotes.json: %v", err)
	}
	rm, err := remote.NewManager(dir)
	if err != nil {
		t.Fatalf("remote.NewManager: %v", err)
	}
	if len(rm.ListForOwner("superadmin")) != 1 {
		t.Fatalf("expected 1 remote server loaded")
	}
	diskRemotes, err := os.ReadFile(filepath.Join(dir, "remotes.json"))
	if err != nil {
		t.Fatalf("read remotes.json: %v", err)
	}
	if strings.Contains(string(diskRemotes), "secret-remote-cookie-xyz") || !strings.Contains(string(diskRemotes), "enc:") {
		t.Fatalf("expected encrypted remote session_cookie on disk, got:\n%s", string(diskRemotes))
	}
}
