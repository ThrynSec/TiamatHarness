# Tiamat Harness

> **A local-first, single-binary AI Agent Harness for persistent, life-like bots that interact with you and collaborate as a team.**

**Tiamat Harness** is a multi-agent AI runtime written in Go with an embedded, Kimi-inspired web interface. It combines human-readable Markdown agent identities with structured SQLite state, native MCP tooling, multi-bot orchestration, ephemeral sub-agent swarms, and organic Discord integration — all compiled into a single binary.

---

## Core Philosophy

1. **Human-Readable Brains, Structured State** — Persistent bot identities live as plain Markdown and YAML files on disk (`~/.tiamat/bots/<id>/`) with live hot-reload. High-volume runtime state (sessions, messages, tool traces, cost ledgers, and FTS5 memory archives) lives in a single CGo-free SQLite database (WAL mode).
2. **Single-Binary Simplicity** — One Go binary serves the HTTP/SSE API, runs background cron heartbeats, manages MCP servers, connects to Discord, and serves the embedded React frontend via `//go:embed`.
3. **Calm, Editorial Transparency** — Inspired by Kimi AI's high-whitespace aesthetic, complex agent internals (reasoning tokens, MCP tool calls, HITL approvals, Team handoffs, Swarm trees, and silent Discord reads) appear as sleek, collapsible inline cards rather than cluttering the conversation.

---

## Key Features

### Persistent Bots & Multi-Session Engine
* **Markdown-Driven Identity:** Each bot is defined by `bot.yaml`, `SOUL.md` (personality & mission), `HEARTBEAT.md` (cron schedules & recurring tasks), `MEMORY.md` (curated long-term memory), and `SKILLS.md` (playbooks & tool rules).
* **Live Hot-Reload:** Editing any bot file on disk or through the built-in **Bot Studio Drawer** immediately updates the running bot for the next turn via `fsnotify`.
* **Unlimited Concurrent Sessions:** A single bot can simultaneously run Web UI chats, headless Heartbeat jobs, and Discord channel threads while safely synchronizing memory updates.

### Procedural Cute-Eye Avatars
* Every bot receives a deterministic SVG avatar generated from its ID (and customizable in `bot.yaml`), combining **5 muted palettes** (Warm Sage, Slate Mist, Soft Terracotta, Muted Lavender, Sand Ochre) with **5 expressive eye shapes** (`dots`, `arcs`, `pills`, `stars`, `halfmoons`).
* **SSE-Driven Animations:** Avatars react in real time across 4 states: `idle` (breathing + blinking), `thinking` (drifting gaze + orbital pulse), `answering` (rhythmic bounce synced to token streaming), and `error` (shake + soft `X` eyes).

### Multi-Agent Collaboration: Teams & Swarms
* **Teams (Persistent Multi-Bot):** Group 2+ persistent bots into a shared session with a SQLite-backed **Scratchpad**.
  * *Hierarchical (With Leader):* A Leader bot delegates tasks in parallel via `delegate_task`, reviews artifacts, and synthesizes the final answer.
  * *Decentralized (Leaderless):* Turn-based collaboration via `@bot_id` mentions or lightweight routing with strict `max_turns` and cooldown guardrails.
* **Swarms (Ephemeral Sub-Agents):** Any bot can call `spawn_swarm_agent` to launch isolated, in-memory worker goroutines with scoped tools, timeouts, token/USD budget caps, and `max_depth = 1` protection — rendered in the UI as an expandable **Swarm Tree**.

### Native MCP Client & Human-in-the-Loop (HITL)
* Central `MCPManager` supporting both local `stdio` child processes (with auto-restart) and remote `Streamable HTTP / SSE` servers.
* Per-bot tool allowlists with `<server_name>__<tool_name>` namespacing.
* **HITL Approval Gates:** Sensitive tools pause execution and prompt for user approval directly in the Web UI or via private Discord DM before running.

### Model-Agnostic Providers
* Unified streaming `provider.Client` supporting both **OpenAI-compatible** (`/chat/completions`) and **Anthropic-compatible** (`/messages`) endpoints — including reasoning/thinking tokens, tool calls, vision inputs, and local runtimes (Ollama, vLLM, OpenRouter, custom gateways).
* Bots, Heartbeats, and Swarm workers can each target different endpoints and models.

### Organic Discord Presence
* Optional per-bot Discord integration (`discordgo`) supporting both **Reactive Mode** (`@mentions`, replies, DMs with message coalescing/debounce, typing indicators, natural chunking, and threads) and **Ambient Mode** (jittered periodic channel reads with `pass`, `react_emoji`, `reply_or_chime_in`, and silent `update_memory` actions).
* **Trust Tiers & UI Mirroring:** Privileged local MCP tools are restricted to `admin_user_ids`, and Discord sessions mirror live in the Web UI with one-click mute/pause.

### Built-In Harness Essentials
* **Automatic Context Compaction** when sessions exceed 75% of the context window.
* **Memory Consolidation & FTS5 Archive** to deduplicate `MEMORY.md` and keep archived facts searchable via `search_archive`.
* **Observability & Cost Ledger** tracking latency, token usage, and estimated USD cost across bots, sessions, teams, and swarms.
* **Session Forking** to branch conversations from any historical message.
* **Workspace Sandboxing** jailing built-in file/shell tools to `~/.tiamat/workspaces/<bot_id>/`.

---

## Architecture & Layout

### Runtime Workspace (`~/.tiamat/`)
```text
~/.tiamat/
├── config.yaml                  # Global providers, MCP servers, UI defaults
├── tiamat.db                    # SQLite (WAL): sessions, messages, traces, costs, FTS5
├── workspaces/                  # Per-bot sandboxed working directories
│   └── researcher-01/
└── bots/
    └── researcher-01/
        ├── bot.yaml             # Model preset, avatar config, MCP allowlist, Discord config
        ├── SOUL.md              # Personality, values, tone, primary mission
        ├── HEARTBEAT.md         # Cron schedules & recurring task instructions
        ├── MEMORY.md            # Long-term curated facts & user preferences
        └── SKILLS.md            # Procedural playbooks & tool usage rules
```

### Technology Stack
* **Backend:** Go 1.23+, `chi/v5`, Server-Sent Events (SSE), `modernc.org/sqlite` (WAL + FTS5), `errgroup`, `robfig/cron/v3`, `fsnotify`, `mcp-go`, `discordgo`, `yaml.v3`.
* **Frontend (Embedded):** React 19, TypeScript, Vite, Tailwind CSS v4, TanStack Query, `lucide-react`, `react-markdown`, `shiki`.


---

## Quick Start

```bash
# 1. Build the embedded React frontend
cd web && npm install && npm run build && cd ..

# 2. Build the single Go binary
go build -buildvcs=false -o tiamat ./cmd/tiamat

# 3. Run Tiamat Harness (creates ~/.tiamat/config.yaml & tiamat.db on first run)
./tiamat
```

Open `http://127.0.0.1:8420` in your browser. Configure your API keys via environment variables (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, or custom endpoints in `~/.tiamat/config.yaml`).

---

## Implementation Status

All 5 phases of the master specification are implemented and verified with `go test ./...`:

- [x] **Phase 1 — Core Engine, SQLite & Providers:** Go server, SQLite WAL store, OpenAI & Anthropic streaming adapters, and multi-session REST/SSE API.
- [x] **Phase 2 — Bot Runtime, Heartbeats & MCP:** Markdown brain loader with `fsnotify` hot-reload, cron Heartbeat runner, and MCP client with HITL gates.
- [x] **Phase 3 — Kimi-Inspired Web UI & Procedural Avatars:** Embedded React frontend, 5×5 animated SVG avatars, collapsible tool/reasoning cards, and the Bot Studio Drawer.
- [x] **Phase 4 — Teams & Swarms:** `spawn_swarm_agent` with budget/depth caps, Leader & Leaderless Team orchestration, shared Scratchpad, and Swarm Tree UI.
- [x] **Phase 5 — Discord Adapter & Harness Polish:** Reactive & Ambient Discord modes, trust tiers, context compaction, FTS5 memory archiving, cost ledger, session forking, and workspace sandboxing.
