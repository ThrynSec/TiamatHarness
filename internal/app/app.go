package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"tiamat-harness/internal/bot"
	"tiamat-harness/internal/channel/discord"
	"tiamat-harness/internal/config"
	"tiamat-harness/internal/harness"
	"tiamat-harness/internal/heartbeat"
	"tiamat-harness/internal/mcp"
	"tiamat-harness/internal/provider"
	"tiamat-harness/internal/remote"
	"tiamat-harness/internal/server"
	"tiamat-harness/internal/store"
	"tiamat-harness/internal/swarm"
	"tiamat-harness/internal/team"
	"tiamat-harness/web"
)

type Options struct {
	HomeDir            string
	Host               string
	Port               int
	FallbackPort       bool // if true, pick an ephemeral port if the configured port is busy
	EnableDesktopToken bool // if true, generates a per-process passwordless superadmin token for native WebView2
}

type Runtime struct {
	Config     *config.Config
	URL        string
	DesktopURL string
	Store      *store.Store
	httpSrv    *http.Server
	store      *store.Store
	bots       *bot.Manager
	mcp        *mcp.Manager
	discord    *discord.Manager
	hbRunner   *heartbeat.Runner
}

// Start initializes all Tiamat Harness subsystems and starts the embedded HTTP/SSE server.
func Start(opts Options) (*Runtime, error) {
	cfg, err := config.Load(opts.HomeDir)
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	if opts.Host != "" {
		cfg.Server.Host = opts.Host
	}
	if opts.Port != 0 {
		cfg.Server.Port = opts.Port
	}

	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}

	prov, err := provider.NewRegistry(cfg)
	if err != nil {
		st.Close()
		return nil, fmt.Errorf("init providers: %w", err)
	}

	botMgr, err := bot.NewManager(cfg.BotsDir(), cfg.WorkspacesDir())
	if err != nil {
		st.Close()
		return nil, fmt.Errorf("init bot manager: %w", err)
	}

	mcpMgr := mcp.NewManager()
	mcpMgr.ConnectConfigured(context.Background(), cfg.MCPServers)

	srv := server.New(cfg, st, prov)
	srv.SetBots(botMgr)
	srv.SetMCP(mcpMgr)

	pub := func(sessionID, eventType string, data any) {
		srv.Hub().Publish(sessionID, server.Event{Type: eventType, Data: data})
	}
	swarmRunner := swarm.NewRunner(st, prov, mcpMgr, pub)
	swarmRunner.SetAllowedModelsResolver(func(botID string) []string {
		if botID != "" {
			if rt, ok := botMgr.Get(botID); ok {
				if custom := rt.Snapshot().Config.SwarmAllowedModels; len(custom) > 0 {
					return custom
				}
			}
		}
		return cfg.Defaults.SwarmAllowedModels
	})
	swarmRunner.RegisterTool()

	teamEngine, err := team.NewEngine(cfg.HomeDir, st, botMgr, prov, pub)
	if err != nil {
		mcpMgr.Close()
		botMgr.Close()
		st.Close()
		return nil, fmt.Errorf("init team engine: %w", err)
	}
	teamEngine.SetMCP(mcpMgr)
	srv.SetTeams(teamEngine)

	h := harness.New(st, botMgr, prov, cfg.WorkspacesDir())
	h.RegisterBuiltinTools(mcpMgr)
	srv.SetHarness(h)

	discordMgr := discord.NewManager(botMgr, st, prov)
	srv.SetDiscord(discordMgr)
	go discordMgr.ConnectEnabledBots()

	if remoteMgr, err := remote.NewManager(cfg.HomeDir); err == nil {
		srv.SetRemotes(remoteMgr)
	} else {
		log.Printf("warning: remote server manager unavailable: %v", err)
	}

	if distFS, err := web.DistFS(); err == nil {
		srv.SetFrontend(distFS)
	} else {
		log.Printf("warning: embedded web UI unavailable: %v", err)
	}

	var desktopToken string
	if opts.EnableDesktopToken {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		desktopToken = hex.EncodeToString(b)
	}
	srv.EnableAuth(desktopToken)

	hbRunner := heartbeat.NewRunner(func(ctx context.Context, botID string, task heartbeat.Task) {
		log.Printf("[heartbeat] firing bot=%s task=%q", botID, task.Name)
		if _, err := srv.RunHeadlessTurn(ctx, botID, "heartbeat", "Heartbeat: "+task.Name, task.Prompt); err != nil {
			log.Printf("[heartbeat] bot=%s task=%q error: %v", botID, task.Name, err)
		}
	})
	for _, snap := range botMgr.List() {
		if rt, ok := botMgr.Get(snap.ID); ok {
			hbRunner.SyncBot(rt)
		}
	}
	botMgr.SetOnReload(func(rt *bot.BotRuntime) {
		hbRunner.SyncBot(rt)
	})
	if err := botMgr.StartWatching(); err != nil {
		log.Printf("warning: fsnotify watch failed: %v", err)
	}
	hbRunner.Start()

	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil && opts.FallbackPort {
		ln, err = net.Listen("tcp", fmt.Sprintf("%s:0", cfg.Server.Host))
	}
	if err != nil {
		hbRunner.Stop()
		mcpMgr.Close()
		botMgr.Close()
		st.Close()
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}

	httpSrv := &http.Server{
		Handler:           srv.Router(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			log.Printf("http server error: %v", err)
		}
	}()

	baseURL := "http://" + ln.Addr().String()
	desktopURL := baseURL
	if desktopToken != "" {
		desktopURL = baseURL + "/?desktop_token=" + desktopToken
	}

	return &Runtime{
		Config:     cfg,
		URL:        baseURL,
		DesktopURL: desktopURL,
		Store:      st,
		httpSrv:    httpSrv,
		store:      st,
		bots:       botMgr,
		mcp:        mcpMgr,
		discord:    discordMgr,
		hbRunner:   hbRunner,
	}, nil
}

// Shutdown gracefully stops the HTTP server, heartbeats, MCP clients, file watcher, and SQLite store.
func (r *Runtime) Shutdown(ctx context.Context) error {
	if r == nil {
		return nil
	}
	err := r.httpSrv.Shutdown(ctx)
	r.hbRunner.Stop()
	if r.discord != nil {
		_ = r.discord.Close()
	}
	_ = r.mcp.Close()
	_ = r.bots.Close()
	_ = r.store.Close()
	return err
}
