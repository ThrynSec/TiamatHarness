<p align="center">
  <img src="http://old.thryn.fr/tiamat/assets/logo.png" alt="Tiamat Harness Logo" width="160" />
</p>

<h1 align="center">Tiamat Harness</h1>

<p align="center"><img src="https://img.shields.io/badge/version-0.7.3-B85D5D?style=flat-square" alt="Version 0.7.3" /> <img src="https://img.shields.io/badge/license-GPL--3.0-1C1B19?style=flat-square&logo=gnu&logoColor=white" alt="GPL-3.0 License" /> <img src="https://img.shields.io/badge/platform-Windows%20%7C%20Linux-7E96B0?style=flat-square" alt="Platform Windows | Linux" /> <img src="https://img.shields.io/badge/Go-1.26+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go" /> <img src="https://img.shields.io/badge/MCP-Native-8FA895?style=flat-square" alt="MCP Native" /></p>

<p align="center">
  <strong>A local-first desktop app and self-hostable home for persistent AI agents that remember you, collaborate in teams, and work safely on your machine.</strong>
</p>

---

## Why Tiamat Harness?

Most AI chat apps treat every conversation as disposable and lock your assistants inside someone else's cloud. **Tiamat Harness** runs as a single lightweight binary on your own computer (or home server) and gives each of your AI bots a persistent identity stored as plain Markdown files you can read and edit anytime.

Double-click **`tiamat.exe`** to open the native desktop app, plug in an API key (or a local model), and start building bots that remember past sessions, schedule their own recurring tasks, spin up sub-agent swarms, edit files with a live side-by-side preview, or join your Discord server.

---

## What You Can Do With It

### Bots That Actually Persist
Each bot lives in its own folder (`~/.tiamat/bots/<id>/`) made of simple Markdown files - `SOUL.md` for personality, `MEMORY.md` for long-term facts, `SKILLS.md` for learned playbooks, and `HEARTBEAT.md` for scheduled cron tasks.
- **Live Bot Studio:** Edit a bot's files, dragon avatar (10 colors, 10 head shapes, 8 eye styles), visibility, and allowed swarm models right in the app - changes hot-reload immediately.
- **Self-Managed Memory:** Bots can save, curate, and consolidate their own memories across sessions, automatically archiving older facts into full-text search so nothing is lost.
- **Meta Sessions:** Click any bot or team to open its dedicated Meta Session - a master conversation that has awareness of every other session you've had with them.

### Work Directly on Your Files (With Live Preview)
Point any session at a local project folder, drop in files or images, and let your agent work alongside you:
- **Live Workspace File Viewer:** Whenever an agent creates or edits a file, a resizable right-hand panel pops open with browser-style tabs - rendering **Markdown**, **syntax-clean raw code**, and **sandboxed HTML/SVG web previews** in real time.
- **Native MCP & Approval Controls:** Connect local (`stdio`) or remote (`HTTP/SSE`) MCP tool servers, and choose how much autonomy to grant: *Ask Each*, *External Only*, *Team Lead*, or *YOLO*.

### Multi-Agent Teams & Model-Flexible Swarms
- **Teams:** Put two or more bots in the same room - either under a **Leader** bot that delegates and synthesizes work, or **Leaderless** for open back-and-forth collaboration.
- **Swarms With Your Choice of Models:** Agents can spawn parallel in-memory sub-agents for focused subtasks, tracked in a floating Swarm Monitor. You decide exactly which models they're allowed to swarm with via a global checklist in Settings or per-bot overrides in Bot Studio.
- **Bring Any Model:** Preconfigured for **OpenAI, Anthropic, Google (Gemini), Mistral, Qwencloud, OpenRouter, z.ai, and Local (Ollama/vLLM)** with automatic model detection, effort-level selection, and built-in prompt-cache optimization + rolling tool-output pruning to keep token costs low.

### Desktop, Self-Hosted Web, Remote Servers & Discord
- **Native Desktop (`tiamat.exe`):** Frameless Windows desktop app with instant passwordless local access.
- **Self-Hosted Web (`tiamat_console.exe`):** Run Tiamat on a home server or VPS with multi-user accounts and private/shared/public bot permissions.
- **Unified Remote Bots:** Sign in to your remote Tiamat server from the native desktop app so your remote-hosted bots and sessions appear right alongside your local ones in one sidebar.
- **Discord Integration:** Connect any bot to Discord in a few clicks with reactive replies, ambient channel presence, and live mirroring in the UI.

### Local-First & Sandboxed
- **OS-Level Python Sandbox:** Agent Python execution is isolated at the OS kernel level (Windows AppContainer / Restricted Token + Low Integrity Level, or Linux `bubblewrap`) so agents can work inside the active workspace without accessing your personal files, API keys, or other bots' brains.
- **Strict Workspace & Preview Isolation:** File tools are jailed to the session workspace, and HTML/SVG previews run inside an origin-isolated `<iframe>`.

---

## Getting Started

### Windows (Recommended)
1. Download and run **`TiamatHarness-Setup.exe`** from the Releases page.
2. Launch **Tiamat Harness** from your Start Menu or Desktop (`tiamat.exe`).
3. Open **Settings → API Providers**, paste an API key (or enable **Local**), and click **Detect Models**.

For headless or multi-user web hosting, run **`tiamat_console.exe`** - it will walk you through creating your admin account on first launch and serve the web UI at `http://127.0.0.1:8420`.

### Build From Source (Windows & Linux)
Requires **Go 1.26+** and **Node.js 20+**.

```bash
# 1. Build the embedded web UI
cd web && npm install && npm run build && cd ..

# 2. Build the server/console binary (Windows or Linux)
go build -buildvcs=false -o tiamat_console ./cmd/tiamat

# 3. Run it
./tiamat_console
```

On Windows, you can build both executables and the GUI installer in one command:

```powershell
.\build-installer.ps1
```

---

## Where Your Data Lives

Everything stays locally under `~/.tiamat/` (nothing is sent anywhere except the LLM/MCP/Discord endpoints you configure):

```text
~/.tiamat/
├── config.yaml        # Providers, defaults, swarm model checklist, MCP servers
├── remotes.json       # Saved remote Tiamat server sessions (tokens only, no passwords)
├── tiamat.db          # SQLite database (sessions, messages, traces, FTS5 memory archive)
├── bots/<id>/         # Plain-text bot brains (bot.yaml, SOUL.md, MEMORY.md, SKILLS.md, HEARTBEAT.md)
└── workspaces/<id>/   # Per-bot sandboxed working directories
```

---

## License

Licensed under the [GNU General Public License v3.0](LICENSE).
