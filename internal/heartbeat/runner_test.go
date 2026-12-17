package heartbeat

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"tiamat-harness/internal/bot"
)

func TestParseAndFireHeartbeat(t *testing.T) {
	md := `
# Heartbeat

## One Minute Check
- schedule: ` + "`*/1 * * * *`" + `
- jitter_minutes: 0
- prompt: Check system health.

## Fast Test Pulse
- schedule: ` + "`@every 1s`" + `
- jitter_minutes: 0
- prompt: Ping!
`
	tasks := ParseHeartbeatMarkdown(md)
	if len(tasks) != 2 {
		t.Fatalf("expected 2 parsed tasks, got %d: %+v", len(tasks), tasks)
	}
	if tasks[0].Schedule != "*/1 * * * *" || tasks[1].Schedule != "@every 1s" {
		t.Fatalf("unexpected schedules: %+v", tasks)
	}

	botsDir := filepath.Join(t.TempDir(), "bots")
	mgr, err := bot.NewManager(botsDir, "")
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	rt, err := mgr.CreateBot(bot.CreateBotInput{
		ID:        "hb-bot",
		Name:      "Heartbeat Bot",
		Heartbeat: md,
	})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	var fired atomic.Int32
	runner := NewRunner(func(ctx context.Context, botID string, task Task) {
		if botID == "hb-bot" && task.Name == "Fast Test Pulse" {
			fired.Add(1)
		}
	})
	if count := runner.SyncBot(rt); count != 2 {
		t.Fatalf("expected 2 scheduled entries, got %d", count)
	}
	runner.Start()
	defer runner.Stop()

	deadline := time.Now().Add(2500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if fired.Load() >= 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if fired.Load() < 1 {
		t.Fatal("expected heartbeat task to fire at least once")
	}
}
