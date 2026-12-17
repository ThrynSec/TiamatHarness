package heartbeat

import (
	"context"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/robfig/cron/v3"

	"tiamat-harness/internal/bot"
)

// Task is a single scheduled heartbeat parsed from a bot's HEARTBEAT.md.
type Task struct {
	Name          string `json:"name"`
	Schedule      string `json:"schedule"`
	JitterMinutes int    `json:"jitter_minutes"`
	Prompt        string `json:"prompt"`
}

// TriggerFunc is invoked when a bot's heartbeat task fires.
type TriggerFunc func(ctx context.Context, botID string, task Task)

// Runner schedules and executes recurring cron heartbeats for all bots.
type Runner struct {
	mu      sync.Mutex
	cron    *cron.Cron
	entries map[string][]cron.EntryID // botID -> cron entry IDs
	trigger TriggerFunc
	stopCh  chan struct{}
}

func NewRunner(trigger TriggerFunc) *Runner {
	// Support standard 5-field cron + @every / @hourly / @daily descriptors.
	parser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)
	return &Runner{
		cron:    cron.New(cron.WithParser(parser)),
		entries: make(map[string][]cron.EntryID),
		trigger: trigger,
		stopCh:  make(chan struct{}),
	}
}

func (r *Runner) Start() {
	r.cron.Start()
}

func (r *Runner) Stop() {
	select {
	case <-r.stopCh:
	default:
		close(r.stopCh)
	}
	ctx := r.cron.Stop()
	<-ctx.Done()
}

// SyncBot parses the bot's HEARTBEAT.md and replaces its scheduled cron entries.
func (r *Runner) SyncBot(rt *bot.BotRuntime) int {
	snap := rt.Snapshot()
	tasks := ParseHeartbeatMarkdown(snap.Heartbeat)

	r.mu.Lock()
	defer r.mu.Unlock()

	for _, id := range r.entries[snap.ID] {
		r.cron.Remove(id)
	}
	delete(r.entries, snap.ID)

	const maxTasksPerBot = 10
	if len(tasks) > maxTasksPerBot {
		tasks = tasks[:maxTasksPerBot]
	}

	var added []cron.EntryID
	for _, task := range tasks {
		t := task
		botID := snap.ID
		entryID, err := r.cron.AddFunc(t.Schedule, func() {
			go r.executeWithJitter(botID, t)
		})
		if err != nil {
			continue
		}
		added = append(added, entryID)
	}
	if len(added) > 0 {
		r.entries[snap.ID] = added
	}
	return len(added)
}

func (r *Runner) executeWithJitter(botID string, task Task) {
	if task.JitterMinutes > 0 {
		maxMs := task.JitterMinutes * 60 * 1000
		delay := time.Duration(rand.IntN(maxMs)) * time.Millisecond
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-r.stopCh:
			timer.Stop()
			return
		}
	}
	if r.trigger != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		r.trigger(ctx, botID, task)
	}
}

// ParseHeartbeatMarkdown extracts scheduled tasks from HEARTBEAT.md.
//
// Example format:
//
//	## Morning Check
//	- schedule: `0 9 * * *`
//	- jitter_minutes: 5
//	- prompt: Check status and summarize updates.
func ParseHeartbeatMarkdown(md string) []Task {
	var tasks []Task
	var current *Task

	flush := func() {
		if current != nil && current.Schedule != "" && current.Prompt != "" {
			tasks = append(tasks, *current)
		}
		current = nil
	}

	for _, rawLine := range strings.Split(md, "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "## ") {
			flush()
			current = &Task{Name: strings.TrimSpace(strings.TrimPrefix(line, "## "))}
			continue
		}
		if current == nil {
			continue
		}
		trimmed := strings.TrimLeft(line, "-* ")
		lower := strings.ToLower(trimmed)
		switch {
		case strings.HasPrefix(lower, "schedule:"):
			val := strings.TrimSpace(trimmed[len("schedule:"):])
			current.Schedule = strings.Trim(val, "`\"' ")
		case strings.HasPrefix(lower, "jitter_minutes:"):
			val := strings.TrimSpace(trimmed[len("jitter_minutes:"):])
			if n, err := strconv.Atoi(strings.Trim(val, "`\"' ")); err == nil && n >= 0 {
				current.JitterMinutes = n
			}
		case strings.HasPrefix(lower, "prompt:"):
			val := strings.TrimSpace(trimmed[len("prompt:"):])
			current.Prompt = val
		}
	}
	flush()
	return tasks
}
