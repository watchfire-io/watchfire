<p align="center">
  <img src="assets/watchfire_banner-black.png" alt="Watchfire" width="600" />
</p>

<h3 align="center"><strong>Better context. Better code.</strong></h3>

<p align="center">
AI coding agents work best when they have the right context. Watchfire lets you define your project structure, break work into well-scoped tasks, and orchestrate agents that execute with full awareness of your codebase, constraints, and goals. It manages context automatically — so agents stay on track and produce code you'd actually ship.
</p>

---

## Install

### macOS

<p align="center">
  <a href="https://github.com/watchfire-io/watchfire/releases/latest">
    <img src="https://img.shields.io/badge/Download-Latest%20Release-blue?style=for-the-badge" alt="Download Latest Release" />
  </a>
</p>

**Homebrew** (recommended):

```bash
brew tap watchfire-io/tap
brew install --cask watchfire-io/tap/watchfire   # Desktop app (GUI + CLI)
brew install watchfire-io/tap/watchfire          # CLI & daemon only
```

**Script:**

```bash
curl -fsSL https://raw.githubusercontent.com/watchfire-io/watchfire/main/scripts/install.sh | bash
```

### Linux

```bash
curl -fsSL https://raw.githubusercontent.com/watchfire-io/watchfire/main/scripts/install.sh | bash
```

Homebrew also works on Linux:
```bash
brew tap watchfire-io/tap && brew install watchfire-io/tap/watchfire
```

### Windows

```powershell
irm https://raw.githubusercontent.com/watchfire-io/watchfire/main/scripts/install.ps1 | iex
```

Agents run without a sandbox on Windows, and a project's setup command is skipped.

---

## How It Works

<p align="center">
  <img src="assets/readme-how-it-works.svg" alt="How It Works" width="700" />
</p>

---

## Key Features

### 🎯 Context Management

Define your project once. Watchfire feeds agents the right specs, constraints, and codebase context — no copy-pasting prompts.

### 📋 Structured Workflow

Break big projects into tasks with clear specs. Agents tackle them in order, each in an isolated git worktree branch. Quick-add turns a bullet list into a batch of tasks in one go — GUI modal, TUI overlay, or `watchfire task quick` in your `$EDITOR`.

### ✅ Work That Lands Is Work That Passed

Give a project checks, such as `npm test`, and Watchfire merges a finished task only once it passes them on top of the current branch. When a check fails, the agent gets the output and up to three attempts to fix it; then the task waits for you and the run goes on.

```bash
watchfire checks suggest --apply   # take the commands from your build files
watchfire inbox                    # what waits for you, in every project
watchfire review 12 --diff         # look at a task's work; undo it, or ask for changes
```

The **Inbox** lists all of it: a page in the app, `v` in the terminal interface. A review shows the checks and the diff; comment on lines and send the comments back to an agent.

### 🌳 Sessions in Parallel Worktrees

Run several agents side by side in one project, each in its own git worktree: work through the task queue in parallel lanes, or start a session by hand with a prompt. Then choose how each one ends — open a pull request, push, merge locally, keep the branch, or discard. Import GitHub issues as tasks and let the agents work through them. See [Sessions, worktrees and finish actions](#sessions-worktrees-and-finish-actions).

### 🚀 Scale with Confidence

Run agents across multiple projects in parallel. The app opens on **Home**, with your activity and every project, and **Sessions** shows each running agent with its live screen. Monitor live terminal output, review results, and merge — from TUI or GUI. The GUI's integrated terminal spawns your login shell (configurable shell picker in Settings), so `PATH` matches your native terminal.

### 📱 Supervise from Anywhere

Pair a Telegram bot with your daemon and run Watchfire from your phone: check status, start tasks, watch the agent conversation live, and reply into a running session. Local-only by design — the daemon dials out via long polling, no public endpoint or tunnel needed.

<p align="center">
  <img src="assets/readme-context-flow.svg" alt="Context flows into agents" width="650" />
</p>

---

## Agent Modes

| Mode | Description |
|------|-------------|
| **Chat** | Interactive session with the coding agent |
| **Task** | Execute a specific task from the task list |
| **Start All** | Run all ready tasks — one at a time, or several at once with `--parallel N` |
| **Session** | An agent in its own worktree, started by hand, running next to everything else until you finish it |
| **Wildfire** | Autonomous loop: execute tasks, refine drafts, generate new tasks |
| **Generate Definition** | Auto-generate a project definition from your codebase |
| **Generate Tasks** | Auto-generate tasks from the project definition |
| **Retrofit Definition** | Fold completed tasks back into an up-to-date project definition, then optionally archive them |

---

## Sessions, worktrees and finish actions

Watchfire can run several agents side by side in one project, each in its own git worktree, and lets you choose what happens to the work at the end. Nothing here is on by default: a project that sets none of these options behaves exactly as before.

**Run several things at once**

```bash
watchfire session new "fix the flaky login test"   # an agent in its own worktree, next to whatever else runs
watchfire session new --main "tidy the readme"     # same, but working directly in the project checkout
watchfire session new --from develop "port the fix" # start the session's new branch from a branch of your choice
watchfire session new --resume <log-id>            # continue a past session's conversation, where it ran
watchfire session list                             # running sessions + work waiting for a decision
watchfire session attach 2                         # Ctrl+] detaches and leaves it running
watchfire run all --parallel 3                     # work through the task queue in three sessions
watchfire run 12 --alongside                       # run one queue task next to the running agent
```

In the GUI every project opens on its **Work** tab: the agents at work, split into *Interactive* (sessions you chat with — the project chat and the ones you start with **New session**) and *Automated* (wildfire, Run All, task runs), with the selected session's terminal next to the list. **New session** asks where it works: a new worktree branched from any local or remote branch, the worktree of a stopped session, or the main checkout. **Settings → Worktrees** lists the worktrees those sessions and tasks made. The TUI opens on **Sessions**, which shows the same.

**Past sessions stay around**

Sessions that have ended are listed under **History** in the Work tab, one row per conversation, and survive daemon and app restarts. Open one to read it as a conversation — your messages, the agent's replies, tool calls folded away — and press **Resume** to continue it in a live session, in the folder it ran in. A resumed session joins the conversation it continues, so it never shows up twice. Resume works for Claude Code sessions that left a transcript.

**See what the agents did**

The **Insights** page and each project's **Review → Insights** lead with sessions run, lines changed, tokens spent and agent time, with a calendar grid of sessions per day. The page over all projects adds a table of every project and agent; Home shows the main numbers and the grid. Tokens are read from Claude Code transcripts, so the figure is a floor when some sessions have no token data.

**Choose how work finishes**

| Finish action | What Watchfire does |
|---------------|---------------------|
| `ask` | Keeps the branch and worktree and waits for you |
| `pr` | Commits, pushes the branch, opens a pull request |
| `push` | Commits and pushes the branch |
| `merge` | Merges into the branch checked out in the project |
| `keep_branch` | Commits, removes the worktree, keeps the branch |
| `keep_worktree` | Commits and leaves everything in place |

Set a default per project (`watchfire workflow --finish pr`), override it per task, or decide when the work is done:

```bash
watchfire session finish 7 --pr          # or --push, --merge, --keep-branch, --keep-worktree, --discard
```

If a pull request or push cannot be completed, Watchfire keeps the branch and tells you. It never falls back to merging into your checkout.

**Use it on a repository you do not own**

```bash
watchfire init --work-repo
watchfire workflow --base upstream/main --push-remote fork --pr-base owner/repo \
                   --branch-template "{slug}" --setup "npm ci" --max-parallel 3
```

`--work-repo` leaves no trace in the repository (`.watchfire/` is hidden through `.git/info/exclude`, no commit is made), keeps worktrees under `~/.watchfire/worktrees`, and finishes by opening a pull request. Branches start from the freshly fetched base ref, your checkout and any uncommitted work in it are never touched, and the setup command runs once in each new worktree before the agent starts. Each session gets `WATCHFIRE_SESSION_SLOT` (1, 2, 3, …) in its environment for port offsets.

**Follow your pull requests**

```bash
watchfire pr list                 # state, checks and review of every PR Watchfire opened
watchfire pr fix 7                # a session on that PR's branch, prompted with the failing checks and review comments
watchfire session finish 9 --push # push the fixes — the pull request updates
```

Watchfire re-reads open pull requests every few minutes through the `gh` CLI — no webhook, nothing written to GitHub. Failing checks and requested changes show up under "needs attention"; when a pull request merges, the local branch is cleaned up. Follow-ups only start when you ask, and nothing is pushed until you finish the session.

**Turn GitHub issues into tasks**

```bash
watchfire task import --label bug --assignee @me    # list matching issues and pick
watchfire task import 412 415 --ready               # import specific issues
watchfire run all --parallel 3                      # then let the agents work through them
```

Imported tasks are drafts by default, so you can read them before an agent acts on text written by someone else. With the `pr` finish action the pull request closes the issue. Import uses the `gh` CLI's login.

---

## Sandbox

Agents run with your permissions by default, as they do in your own terminal. You can put them in the OS sandbox instead — Seatbelt on macOS, Landlock or bubblewrap on Linux — which keeps them out of your credentials (`~/.ssh`, `~/.aws`, …) and personal folders and lets them write only to the project and to caches. You choose when you add a project, and can change it at any time:

```bash
watchfire sandbox                 # this project's setting and what it resolves to
watchfire sandbox off             # never sandbox this project
watchfire sandbox on              # always sandbox it, whatever the global setting says
watchfire sandbox global          # follow the global setting again (the default)
watchfire sandbox --global on     # turn it on for every project that follows the global setting
```

The same switches are in the GUI (Settings → Agents, and each project's Settings) and the TUI settings. `--sandbox` / `--no-sandbox` still override a single run. Changes apply the next time an agent starts.

---

## Supervise from Telegram

Watchfire ships a built-in Telegram bridge: pair your own bot with the daemon
and supervise every project from your phone. It uses long polling — the
daemon dials out to Telegram, so there's **no public endpoint, tunnel, or
port forward**, and only chats you explicitly pair ever see project data.

### Setup

1. **Create a bot** — message [@BotFather](https://t.me/BotFather) on
   Telegram, send `/newbot`, and copy the bot token.
2. **Paste the token into Watchfire** — GUI: Settings → Integrations →
   Telegram; TUI: `Ctrl+i`; or CLI:
   ```bash
   watchfire integrations add telegram
   ```
   The token is stored in your OS keyring, never in a config file.
3. **Pair your chat** — click **Pair** (GUI shows a QR code) or run:
   ```bash
   watchfire telegram pair
   ```
   Open the printed `t.me` link on your phone (or send `/pair <code>` to the
   bot). Codes are single-use and expire after 10 minutes; unpaired chats get
   nothing but pairing instructions.

### Commands

| Command | What it does |
|---------|--------------|
| `/projects`, `/use <name>` | List projects / pick the active one for this chat |
| `/status`, `/tasks` | Agent + task status of the active project |
| `/run <n>`, `/runall` | Start a task / all ready tasks (refuses if an agent is already running) |
| `/sessions` | Every session of the project — interactive and automated, main checkout or worktree |
| `/session [main\|worktree] <prompt>`, `/session stop <slot>` | Start an interactive session next to the main agent / stop one |
| `/retry <n>`, `/cancel <n>` | Re-queue a failed task / cancel a running one |
| `/screen` | Plain-text snapshot of the live agent session |
| `/watch on\|off` | Relay the agent conversation live to this chat |
| `/say <text>` | Reply into the running agent session |
| `/mute`, `/unmute`, `/help` | Pause event pushes / the full list |

Failed tasks, completed runs, and weekly digests are pushed automatically
(configurable per event). The bridge is read-only toward agent sessions
except the explicit `/say` — a TUI or GUI attached at the same time sees no
difference.

---

## MCP Server

Watchfire is also an **MCP server**: any MCP-capable coding agent can use it
as a *factory for other agents*. The outer agent plans and reviews;
Watchfire manufactures the code in git-worktree-isolated runs
and merges the results.

The server is **local-only by construction** — its only transport is stdio,
spawned by the MCP client on this machine. It never opens a listening
socket and is not reachable from outside the host.

### Quickstart

Register the server with your client in one command:

```bash
watchfire mcp install claude-code   # Claude Code
watchfire mcp install codex         # OpenAI Codex  (~/.codex/config.toml)
watchfire mcp install gemini        # Gemini CLI    (~/.gemini/settings.json)
watchfire mcp install opencode      # opencode      (~/.config/opencode/opencode.json)
watchfire mcp install copilot       # Copilot CLI   (~/.copilot/mcp-config.json)

watchfire mcp install               # interactive picker (the five above + Custom)
```

Installers merge into existing config files (never overwrite) and are
idempotent — re-running updates or no-ops. If a client isn't installed or
its config can't be parsed, the manual snippet is printed instead.

For any other MCP client, print the generic snippet:

```bash
watchfire mcp install --print
```

```json
{
  "command": "watchfire",
  "args": ["mcp", "serve"]
}
```

### The factory loop

The server exposes Watchfire's project, task, run, and inspect surfaces as
18 MCP tools. The canonical loop for an outer agent:

1. `create_task` — file a task with a prompt + acceptance criteria
2. `run_task` — launch an agent on it in an isolated worktree
3. `wait_for_task` — block until the run completes (on `timed_out: true`, call it again)
4. `get_task` — check `success` / `failure_reason` — `done` means the agent
   stopped, not that it succeeded
5. `get_task_diff` — review exactly what changed, then iterate with follow-up tasks

Creating a task never starts it: status `ready` queues a task for `run_all`
(and lets an in-flight `run_all`/wildfire chain pick it up), while `run_task`
is what starts one now. Watchfire runs at most **one agent per project** —
the run tools refuse rather than queue while one is busy, so use
`wait_for_task` or `stop_agent` first.

The rest of the catalog: `list_projects`, `get_project`, `list_tasks`,
`update_task`, `delete_task`, `run_all`, `start_wildfire`, `stop_agent`,
`get_agent_status`, `get_agent_screen`, `get_insights`, `list_logs`,
`get_log`, the `telegram_*` tools, and the session tools: `list_sessions`
(everything at work in a project — interactive sessions and automated runs,
in the main checkout or a worktree), `start_session` (an agent on a prompt
*next to* the running one, in its own worktree or in the main checkout; it
does not merge by itself) and `stop_session`.

### Read-only mode

`watchfire mcp serve --read-only` serves only the 12 observation tools
(projects, tasks, sessions, diffs, screens, insights, logs, agent and
Telegram status) — no task
creation, editing, or agent control. The write and run tools aren't merely
refused: they are never registered, so they don't appear in `tools/list` at
all. Useful for dashboards or less-trusted callers.

### A note on recursion

A Watchfire-managed agent could itself call the Watchfire MCP server —
tasks spawning tasks. This works, but it is not the designed pattern
(outer agent → Watchfire is), and an agent that files new tasks on every
run can create an unbounded task-spawning loop. Prefer having the outer
agent own the loop and review each run's diff before queueing more work.

---

## Build from Source

```bash
# Build & install
make install-tools   # Dev tools (golangci-lint, air, protoc plugins)
make build           # Build daemon + CLI
make install         # Install to /usr/local/bin

# Use it
cd your-project
watchfire init       # Initialize a project
watchfire task add   # Add tasks
watchfire            # Launch the TUI
```

---

## Components

| Component | Binary | Description |
|-----------|--------|-------------|
| **Daemon** | `watchfired` | Orchestration, PTY management, git workflows, gRPC server, system tray |
| **CLI/TUI** | `watchfire` | Project-scoped CLI commands + interactive TUI mode |
| **GUI** | `Watchfire.app` | Electron multi-project client |

## Development

```bash
make dev-daemon   # Daemon with hot reload
make dev-tui      # Build and run TUI
make dev-gui      # Electron GUI dev mode
make test         # Tests with race detector
make test-mcp-e2e # MCP end-to-end test (real binary + real daemon, isolated HOME)
make lint         # Linting
make proto        # Regenerate protobuf code
```

## Architecture

See [ARCHITECTURE.md](ARCHITECTURE.md) for the full design document.

## Star History

<a href="https://www.star-history.com/?repos=watchfire-io%2Fwatchfire&type=timeline&legend=bottom-right">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=watchfire-io/watchfire&type=timeline&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=watchfire-io/watchfire&type=timeline&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=watchfire-io/watchfire&type=timeline&legend=top-left" />
 </picture>
</a>

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
