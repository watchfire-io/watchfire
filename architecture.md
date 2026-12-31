# Watchfire Architecture

## Summary

Watchfire orchestrates coding agent sessions (starting with Claude Code) based on task files. It manages multiple projects in parallel. Each project has one primary agent — the v10 behaviour, still the default — and, from v11, any number of additional sessions running side by side in their own worktrees. A daemon (`watchfired`) manages all logic: spawning agents in sandboxed PTYs (macOS/Linux) or unsandboxed (Windows), terminal emulation, git worktree workflows, and file watching. Thin clients (CLI/TUI and GUI) connect via gRPC to display task status and live terminal output. Supported platforms: macOS, Linux, and Windows.

## Components

| Component | Binary | Role | Tech |
|-----------|--------|------|------|
| **Daemon** | `watchfired` | Orchestration, PTY management, terminal emulation, git workflows, gRPC server, system tray | Go |
| **CLI/TUI** | `watchfire` | CLI commands + TUI mode. Project-scoped thin client | Go + Bubbletea |
| **GUI** | `Watchfire.app` | Multi-window, multi-project thin client (home window + per-project windows) | Electron |
| **MCP Server** | `watchfire mcp serve` | stdio MCP façade over the daemon — lets external coding agents (Claude Code, Codex, Gemini CLI, …) drive Watchfire as a task factory | Go + MCP Go SDK |

## Non-Negotiable Tech Choices

- **Language**: Go for daemon and CLI/TUI. No exceptions.
- **PTY**: `github.com/creack/pty`; on Windows ConPTY via `github.com/charmbracelet/x/conpty`
- **Terminal emulation**: `github.com/hinshun/vt10x` — parses escape codes, maintains screen buffer
- **gRPC**: `google.golang.org/grpc` with protobuf
- **gRPC-Web**: `github.com/improbable-eng/grpc-web` — for Electron GUI support
- **TUI framework**: `github.com/charmbracelet/bubbletea`
- **System tray**: `github.com/getlantern/systray`
- **File watching**: `github.com/fsnotify/fsnotify`
- **MCP**: `github.com/modelcontextprotocol/go-sdk` — official Model Context Protocol Go SDK (stdio transport)
- **Sandbox**: macOS `sandbox-exec` (Seatbelt), Linux Landlock (kernel 5.13+) / bubblewrap (fallback), none on Windows

---

## Daemon (`watchfired`)

### Overview

The daemon is the backend brain of Watchfire. It manages multiple projects simultaneously, watches for file changes, spawns coding agents in sandboxed PTYs with terminal emulation, handles git worktree workflows, and serves state to thin clients over gRPC.

### Lifecycle

| Aspect | Behavior |
|--------|----------|
| **Development** | Run `watchfired --foreground` for hot reload (tray still active) |
| **Production** | Runs in background, started automatically by CLI/TUI/GUI if not running |
| **Persistence** | Stays running when thin clients close |
| **Shutdown** | Ctrl+C (foreground), CLI command, or system tray quit. All thin clients close when daemon quits. Agents are stopped in parallel and a merge or pull request in progress gets up to 20 s to finish; clients wait up to 35 s for the process to exit |

### Network

| Aspect | Decision |
|--------|----------|
| **Protocol** | gRPC + gRPC-Web (multiplexed on same port) |
| **Port** | Dynamic allocation (start with port 0, OS assigns free port) |
| **Discovery** | Connection info written to `~/.watchfire/daemon.yaml` for client discovery (only after port is confirmed ready) |
| **Bind address** | `127.0.0.1` only — never reachable from another machine (v12) |
| **Authentication** | A random token per daemon start, written to `daemon.yaml` (mode 0600). Every RPC must carry `authorization: Bearer <token>`; others get `Unauthenticated`. Go clients dial through `internal/daemonclient`, the GUI adds it in its transport (v12) |
| **Browser access** | Only the origins `app://renderer` and loopback `http(s)` (the dev server) are accepted, and the `Host` header must be a loopback name, which stops web pages and DNS rebinding (v12) |
| **What the token does not do** | It does not restrain agents: they run as the user and may read `daemon.yaml`, because they use the `watchfire` CLI |
| **Clients** | CLI/TUI use native gRPC, Electron GUI uses gRPC-Web |

### Multi-Project Management

| Aspect | Behavior |
|--------|----------|
| **Projects index** | `~/.watchfire/projects.yaml` lists all registered projects |
| **Registration** | Projects added via CLI (`watchfire init`) or GUI |
| **Concurrency** | Multiple projects in parallel. Per project: one primary agent, plus additional sessions (v11 — parallel run-all lanes and hand-started sessions). A project that uses neither runs one agent at a time, as in v10 |
| **Client tracking** | Tracks which clients are watching which projects |
| **Task cancellation** | Task stops only when ALL clients for that project disconnect |

### File Watching

| Aspect | Behavior |
|--------|----------|
| **Mechanism** | fsnotify with debouncing |
| **Robustness** | Handles create-then-rename pattern (common with AI tools) |
| **Global watched** | `~/.watchfire/projects.yaml` |
| **Per-project watched** | `.watchfire/project.yaml`, `.watchfire/tasks/*.yaml` |
| **Re-watch on chain** | When agents chain (wildfire/start-all), project is re-watched to pick up directories created during earlier phases |
| **Polling fallback** | Task-mode agents poll task YAML every 5s as safety net for missed watcher events (kqueue overflow, late directory creation) |
| **Reaction** | File changes trigger real-time updates to connected clients |

### Git Worktree Management

| Aspect | Behavior |
|--------|----------|
| **Creation** | Creates worktree in `.watchfire/worktrees/<task_number>/` when task starts |
| **Branch naming** | `watchfire/<task_number>` (e.g., `watchfire/0001`) |
| **Location** | Agent runs inside worktree, not main working tree |
| **Completion** | On task completion, daemon merges worktree to target branch, deletes worktree |
| **Stale branches** | If a branch already exists when creating a worktree, deletes it and recreates from current HEAD |
| **Merge conflict** | On merge failure, runs `git merge --abort` to restore clean working directory |
| **Chain stop** | Merge failure stops wildfire/start-all chaining (prevents cascading failures) |
| **Restart limit** | If same task restarts 3+ times without completing, chaining stops and agent enters chat mode |
| **Pruning** | Periodically detects and cleans orphaned worktrees |
| **Managed workspaces (v11)** | The table above is the legacy layout, used while a project sets no workflow option. Otherwise branch and worktree are named once and recorded on the task — see "Sessions, Workspaces & Finish Actions" |

### Coding Agent Abstraction

Watchfire dispatches agent-specific behaviour through a `Backend` interface defined in `internal/daemon/agent/backend/backend.go`. Backends register themselves in a process-wide registry from `init()`; the daemon looks them up by name when spawning a session.

| Aspect | Behavior |
|--------|----------|
| **Interface** | `Backend` in `internal/daemon/agent/backend/` |
| **Registry** | Process-wide `Register`/`Get`/`List` keyed by `Name()` (e.g. `"claude-code"`, `"codex"`, `"opencode"`, `"gemini"`, `"copilot"`, `"cursor"`); duplicate registration panics at startup |
| **Shipped backends** | `claude-code` (Claude Code), `codex` (OpenAI Codex), `opencode` (opencode), `gemini` (Gemini CLI), `copilot` (GitHub Copilot CLI), `cursor` (Cursor Agent CLI) |
| **Agent resolution** | Four-step chain resolved in `agent/manager.go:resolveBackend`: per-task (`task.agent`) → per-project (`project.default_agent`) → global default (`settings.defaults.default_agent`) → `claude-code` fallback. Empty string at any level defers to the next. Global default may be unset (empty string), meaning "Ask per project" — `watchfire init` always prompts for agent selection. Chat / wildfire-refine / wildfire-generate sessions aren't scoped to a single task, so they skip the task step and start from the project default. |
| **Prompt pipeline** | `internal/daemon/agent/prompts/` composes one canonical, agent-agnostic prompt. `InstallSystemPrompt(workDir, composedPrompt)` delivers it — Claude Code uses the `--append-system-prompt` flag (no-op install), Codex writes `AGENTS.md` into a per-session `CODEX_HOME` directory, opencode writes `AGENTS.md` into a per-session `OPENCODE_CONFIG_DIR` (with the user's real `~/.config/opencode` entries symlinked in for auth) | v11: the task section is rendered with the task's actual worktree, branch and task-file path (`ComposeTaskSystemPromptIn`), hand-started sessions get `ComposeSessionSystemPrompt` (no completion step), and the base prompt tells agents that other agents may be working in parallel, to leave pushing and pull requests to Watchfire, to offset ports by `$WATCHFIRE_SESSION_SLOT`, and to change only the status lines of a task file.
| **Transcript ownership** | Each backend owns `LocateTranscript(workDir, started, sessionHint)` and `FormatTranscript(jsonlPath)` — the daemon copies and renders whatever the backend returns |
| **Sandbox contributions** | `SandboxExtras()` returns writable subpaths/literals, cache patterns, and env vars to strip; the sandbox layer merges these with the base policy |

The `Backend` interface methods:

| Method | Purpose |
|--------|---------|
| `Name()` | Stable identifier persisted in `project.yaml`/`settings.yaml` |
| `DisplayName()` | Human-readable label for UIs |
| `ResolveExecutable(s *models.Settings)` | Absolute path to the agent binary (user-configured path → PATH → well-known install locations) |
| `BuildCommand(opts)` | Assemble the PTY invocation (path, args, env, whether initial prompt is pasted post-start or embedded in args) |
| `SandboxExtras()` | Paths/env the sandbox profile must allow/strip for this backend |
| `InstallSystemPrompt(workDir, composedPrompt)` | Deliver the composed prompt (CLI flag no-op, or file write such as `AGENTS.md`). Called after the worktree exists but before `BuildCommand` |
| `LocateTranscript(workDir, started, sessionHint)` | Find the JSONL transcript the backend produced for this session |
| `FormatTranscript(jsonlPath)` | Render the JSONL into the plain-text transcript shown in the log viewer |

**`CODEX_HOME` per-session isolation**: Codex's transcript and auth layout sits under `$CODEX_HOME` (default `~/.codex`). To deliver the Watchfire system prompt without mutating the user's real home, `InstallSystemPrompt` creates a per-session directory, writes `AGENTS.md` into it, and `BuildCommand` exports `CODEX_HOME=<that dir>` in the child env. Future agents that discover config via a `HOME`-like env var can use the same trick.

**`OPENCODE_CONFIG_DIR` + `OPENCODE_DATA_DIR` per-session isolation**: opencode applies the same trick with two env vars. `OPENCODE_CONFIG_DIR` points at a per-session directory where Watchfire writes `AGENTS.md` (the composed system prompt) and an `opencode.json` enabling yolo permission mode; the user's real `~/.config/opencode` entries are symlinked in so existing logins continue to work. `OPENCODE_DATA_DIR` points at a sibling directory where opencode writes its per-message JSON files — we own this path, so transcript discovery becomes deterministic. Because opencode stores messages as one JSON file per turn rather than a single JSONL, `LocateTranscript` collates the per-message files into a synthesized `transcript.jsonl` that the existing copy + format pipeline consumes unchanged.

**Per-task agent override**: Each task carries an optional `agent` field in its YAML (`.watchfire/tasks/<n>.yaml`, `models.Task.Agent` in `internal/models/task.go`) that pins the task to a specific backend, overriding the project default for that one task only. `agent/manager.go:resolveBackend` consumes it as the first step of the four-step chain above; an empty string (or the field omitted entirely) defers to the project default, so existing tasks keep behaving exactly as before. The TUI surfaces the field as a cycling selector in the task form (`internal/tui/taskform.go`) and renders a compact agent badge next to the task title in the list view (`internal/tui/tasklist.go`) whenever the override differs from the project default; the GUI mirrors this with a picker in `gui/src/renderer/src/views/ProjectView/TasksTab/TaskModal.tsx` (populated from the daemon's `SettingsService.ListAgents` RPC) and a matching badge in `TaskItem.tsx`. Both selectors include a leading "Project default (<name>)" entry that maps to the empty string so the effective agent is always visible. Wildfire's execute phase runs a specific task and honours its override; the refine and generate phases are project-scoped and always fall through to the project default.

#### Adding a new backend

1. Implement `Backend` in `internal/daemon/agent/backend/<name>.go` (name, display name, executable resolution, command builder, system-prompt installer, transcript locate/format).
2. Register it in that file's `init()` via `backend.Register(&<Name>Backend{})`.
3. Contribute sandbox extras from `SandboxExtras()` — writable paths (config dir, auth dir), cache patterns, env vars to strip (e.g. nested-session detection variables).
4. Implement transcript discovery (match the backend's on-disk session layout) and a formatter that maps the backend's JSONL schema onto User/Assistant/tool entries.

### Agent Sandbox & Permissions

| Aspect | Behavior |
|--------|----------|
| **Sandbox** | Cross-platform: macOS Seatbelt, Linux Landlock/bubblewrap |
| **Default** | **Off since v12**: a new install stores `default_sandbox: none`, and each project chooses when it is added. A stored `auto` keeps the sandbox on. An install from before v12 that has projects and never stored a value gets `auto` (`config.EnsureSandboxDefault`, at daemon start and in `init`), or `none` where the system has no sandbox |
| **Turned on but missing** | Nothing starts (v12): `checkSandbox` refuses the agent, the check, the reviewer and the app, and says how to turn the sandbox off. Work that could not be checked for this reason waits for the user; it does not count as a failed check |
| **Backend selection** | `auto`: platform picks best. Configurable globally with a per-project override (v11.1, below). CLI flag `--sandbox`/`--no-sandbox` |
| **macOS backend** | `sandbox-exec -f <profile>` (Seatbelt) |
| **Linux backend** | Landlock (kernel 5.13+, zero deps) → bubblewrap fallback. If Landlock is there but its rules cannot be set, the agent is not started (v12). Landlock can only allow, so the folders that lead to a denied path are allowed entry by entry: something created directly in the home folder after the agent started is not readable to it |
| **Profile storage** | Generated at runtime from `SandboxPolicy` struct |
| **Agent permissions** | Agent runs in "yolo mode" — full permissions within sandbox |
| **Claude Code flag** | `--dangerously-skip-permissions` |
| **Security model** | With the sandbox, the agent has free rein inside it and the sandbox limits the blast radius. Without it, the agent runs with the user's permissions; its prompt then says so (`prompts.Unsandboxed`) and asks it to stay in its worktree |
| **Write-allowed paths** | Base policy: project dir, temp dirs, package manager caches (`~/.npm`, `~/.yarn`, `~/.pnpm-store`, `~/.cache`), dev tool caches (`~/.cargo`, `~/go`, `~/.rustup`). macOS also: `~/Library/Caches/*`, `~/Library/Application Support`. Backend-contributed extras (e.g. `~/.claude` for Claude Code, per-session `CODEX_HOME` for Codex) are merged in via `Backend.SandboxExtras()` — they are **not** hardcoded in the sandbox layer |
| **Denied paths (read+write)** | `~/.ssh`, `~/.aws`, `~/.gnupg`, `~/.netrc`, `~/.npmrc`. macOS also: `~/Desktop`, `~/Documents`, `~/Downloads`, `~/Music`, `~/Movies`, `~/Pictures`. `.env` files, `.git/hooks` (Seatbelt only — regex patterns) |
| **Settings** | Global: `settings.yaml` → `defaults.default_sandbox`. Per-project: `project.yaml` → `sandbox`. CLI: `--sandbox <backend>` / `--no-sandbox` per run, `watchfire sandbox` for the stored settings. See "Sandbox on/off: global default + project override (v11.1)" |
| **Path preflight (v10, #17)** | `agent.CheckProjectPath(homeDir, path)` (`internal/daemon/agent/sandbox_preflight.go`) refuses project paths under a denied root with a typed, actionable `*PathDenial` message — per-platform `deniedProjectRoots()` is derived from the same slices the profiles render (`protectedUserDirs`, `credentialDenyDirs`) so preflight and policy cannot drift. Enforced at project registration (`project.Manager.CreateProject` — covers gRPC CreateProject/GUI wizard and `watchfire init`, which also fail-fasts before prompting) and at `agent.Manager.StartAgent` for pre-existing projects, where the refusal is recorded as a `sandbox_denied` preflight issue that rides `AgentStatus.issue` while no agent runs (no Process exists to stream it). Symlinks are resolved best-effort; policy itself is unchanged |

#### Sandbox on/off: global default + project override (v11.1)

The sandbox can be turned off — globally, or for one project — without passing `--no-sandbox` on every run. Resolution lives in one function, `models.ResolveSandbox(override, project, global)` (`internal/models/sandbox.go`), called by the daemon's `resolveSandbox` for every agent start (chat, task, Run All, wildfire, sessions, PR follow-ups). Chained and parallel tasks keep the backend their run was started with.

| Layer | Field | Values | Meaning |
|-------|-------|--------|---------|
| Per run | `StartAgentRequest.sandbox` (`--sandbox` / `--no-sandbox`) | backend name, `none` | Wins over everything |
| Project | `project.yaml` → `sandbox` | `auto` (default) / empty | **Follow the global setting** |
| | | `on` | Always sandboxed (platform backend), whatever the global says |
| | | `none` | Never sandboxed |
| | | `seatbelt` / `landlock` / `bwrap` | Always sandboxed with that backend |
| Global | `settings.yaml` → `defaults.default_sandbox` | `none` (default, v12) / empty | Not sandboxed |
| | | `auto` | Sandboxed, platform picks the backend. The default before v12, so installs from then have it stored and stay sandboxed |
| | | backend name | Sandboxed with that backend |

- **Every existing project follows the global.** Projects created before v11.1 store `sandbox: auto`, which before v11.1 meant "platform backend" and always shadowed the global default; it now means "follow the global setting". With the global left at `auto` the result is identical.
- **Legacy spellings are normalised.** `off` (written by the TUI before v11.1, and silently treated as "sandboxed" by the daemon) means `none`; `sandbox-exec` follows the global, as it did before. `project.Manager.UpdateProject` validates the value (`models.ValidateProjectSandbox`) and stores the canonical form (`auto` / `on` / `none` / backend); `SettingsService.UpdateSettings` validates and normalises `default_sandbox` (`auto` / `none` / backend).
- **Changes apply to the next agent start.** A running agent keeps its sandbox.
- **Unsandboxed runs and projects skip the path preflight**: nothing is denied to them. `CreateProject` checks the folder only if the new project will be sandboxed.
- **Every way to start an agent follows the setting.** Before v12, runs started over MCP and Telegram forced `auto`.
- **Surfaces.** GUI: Settings → Agents → "Sandbox" (global); project Settings → General → "Sandbox" (Like the global setting / On / Off); the second step of Add a project. A choice equal to the global setting is stored as `auto`, so that it follows later changes. CLI: `watchfire init` asks too. TUI: global settings → Defaults → Sandbox (space/enter toggles); project settings → Sandbox cycles Global default → On → Off. CLI: `watchfire sandbox [global|on|off]` for the project, `watchfire sandbox --global [on|off]` for the default; with no argument it prints the setting and what it resolves to.
- **Older daemons.** `on` is not a backend name before v11.1; an older daemon falls through to the platform sandbox for it, so writing `on` can never disable the sandbox by accident.

### PTY & Terminal Emulation

```
Sandbox (platform-specific)
       ↓ contains
Coding Agent (e.g., Claude Code with --dangerously-skip-permissions)
       ↓ runs inside
     PTY (github.com/creack/pty)
       ↓ raw output with escape codes
   vt10x (github.com/hinshun/vt10x)
       ↓ parsed into
   Screen Buffer (rows × cols grid of cells with attributes)
       ↓ streamed via
     gRPC to clients
```

| Aspect | Behavior |
|--------|----------|
| **PTY creation** | `github.com/creack/pty` spawns agent process |
| **Terminal emulation** | `github.com/hinshun/vt10x` parses escape codes, maintains virtual screen |
| **Screen buffer format** | 2D grid of cells (char, fg, bg, bold, italic, underline, inverse) + cursor position |
| **Resize flow** | Client sends resize request → daemon resizes PTY → vt10x updates → agent receives SIGWINCH |
| **Streaming** | Screen buffer sent to clients on change (debounced) |

### Agent Spawning

| Aspect | Behavior |
|--------|----------|
| **Sandbox** | Cross-platform: auto-detected or user-selected backend |
| **PTY** | Agent runs in PTY via `github.com/creack/pty` (Windows: ConPTY, `agent/pty_windows.go`) |
| **Terminal emulation** | Output parsed by `github.com/hinshun/vt10x` |
| **Working directory** | Task mode: worktree (`.watchfire/worktrees/<task_number>/`). Chat mode: project root. |
| **Modes** | With prompt (task mode) or without (chat mode) |
| **Yolo mode** | `--dangerously-skip-permissions` for Claude Code |
| **System prompt** | `--append-system-prompt "..."` with embedded text |
| **Prompt source** | Embedded in binary, not user-visible |
| **Resize** | PTY resized on client request, agent receives SIGWINCH |

**Example spawn command (Claude Code)**:
```bash
# macOS (Seatbelt)
sandbox-exec -f <profile> claude --dangerously-skip-permissions --append-system-prompt "..." [--prompt "..."]

# Linux (Landlock — daemon re-invokes itself)
watchfired --sandbox-exec <config.json>
# → applies Landlock restrictions → exec() claude ...

# Linux (bubblewrap)
bwrap --ro-bind / / --bind <project> <project> --tmpfs ~/.ssh ... -- claude ...
```

### Task Lifecycle (Reactive Model)

```
1. Client calls StartTask(task_id)
2. Daemon creates git worktree for task
3. Daemon spawns coding agent in sandboxed PTY (inside worktree)
4. Daemon streams screen buffer to subscribed clients
5. Agent updates task file when done (status: completed/failed)
6. Daemon detects via fsnotify OR polling fallback (5s interval)
7. Daemon kills agent (if still running)
8. Daemon processes git rules (merge, delete worktree)
   - If merge conflicts → abort merge, stop chain
9. Daemon starts next task (if queued and merge succeeded)
```

| Scenario | Behavior |
|----------|----------|
| **Agent updates task file** | Daemon reacts, processes git, moves to next task |
| **Agent crashes (PTY exits)** | Daemon detects, stops task |
| **Watcher misses event** | Polling fallback detects task done within 5s, stops agent |
| **Chat start during a run** | Refused with `ErrAgentBusy` — see below |

**Chat never displaces a working agent (v10).** `StartAgent` normally replaces
a running agent (deliberate mode switches rely on this), but a **chat-mode**
start is the exception: it is refused with `agent.ErrAgentBusy` whenever a
non-chat agent is running, and also while a run-all/wildfire chain is
mid-transition (`Manager.chaining[projectID]`, set between "finished agent
removed from the map" and "next chained agent registered" — a window of a
second or more while the next worktree is created), and also while a
deliberate mode switch is mid-replace (`Manager.replacing[projectID]`, v10.0.4,
set by `StartAgent`'s own kill+restart path between "running agent killed"
and "requested agent registered"). Rationale: the GUI/TUI
auto-start chat whenever they observe `isRunning=false`, and that observation
can land exactly in either window; before the chain guard the resulting
`StartAgent(chat)` hit the replace path, marked the freshly chained task agent
`userStopped`, and silently ended the run with ready tasks still queued
("run-complete" after N tasks despite a non-empty queue); before the replace
guard it took the empty slot from the user's own switch (Telegram `/wildfire`
over a running chat), which then failed with a misleading "timed out waiting
for previous agent to stop" and left a fresh chat behind. Chat may still
replace chat, all non-chat starts keep replace semantics — **a deliberate mode
switch always takes effect** — and a user who wants chat during a run must
stop the agent explicitly first. Clients treat the
refusal as expected on their opportunistic auto-start paths (GUI suppresses
the toast; TUI shows a transient status-bar note and re-fetches status).

### Phase Completion Signals

The daemon detects phase completion via signal files created by the agent. The daemon deletes these files after processing.

| Phase | Signal File | Agent Action | Daemon Response |
|-------|-------------|--------------|-----------------|
| **Task / Execute** | Task YAML `status: done` | Set status to done | Stop agent, merge worktree, start next |
| **Refine** | `.watchfire/refine_done.yaml` | Create empty file | Stop agent, start next phase |
| **Generate** | `.watchfire/generate_done.yaml` | Create empty file | Stop agent, check for new tasks or end wildfire |
| **Generate Definition** | `.watchfire/definition_done.yaml` | Create empty file | Stop agent (single-shot command) |
| **Generate Tasks** | `.watchfire/tasks_done.yaml` | Create empty file | Stop agent (single-shot command) |

### Sessions, Workspaces & Finish Actions (v11)

v11 generalises "one task run per project" into **sessions**. A session is an agent at work in a project: usually with a worktree, a branch and a finish action; in the project's own checkout it has none of the three. A v10 task run is a session whose finish action is hard-wired; chat is a session with no worktree. Run-all and wildfire are schedulers that start sessions from the task queue. Everything here is additive: a project that sets no workflow option takes the v10 code paths unchanged.

#### Agent slots

| Aspect | Behavior |
|--------|----------|
| **Primary agent** | Each project has one primary slot, keyed in `agent.Manager` by the project ID. Every pre-v11 RPC and client addresses it by project ID alone. Starting an agent in it replaces the running one (v10 semantics, including the chat-never-displaces rules) |
| **Additional sessions** | Keyed by an 8-character session ID (`agent.NewSessionID`). Never replaced: a start that names a running session ID is refused (`ErrSessionRunning`). Only `task`, `start-all` and `session` may run in one; chat, wildfire and the generate modes stay in the primary slot. A `session` works either in its own worktree or — started with `workspace: main` — in the project root |
| **Addressing** | Agent RPC requests carry an optional `session_id`. Empty = the primary agent. `server.agentKey(projectID, sessionID)` maps a request onto the manager's slot key |
| **Slots** | Every running agent gets the smallest free per-project slot number (1..N), reused when it ends. Exported to the agent as `WATCHFIRE_SESSION_SLOT` (port offsets) along with `WATCHFIRE_PROJECT_ROOT`, `WATCHFIRE_WORKTREE`, `WATCHFIRE_BRANCH`, `WATCHFIRE_TASK_NUMBER` |
| **Task exclusivity** | A task can run in only one session of a project at a time (`ErrTaskBusy`) |
| **Limit** | `MaxSessionsPerProject` (16) bounds agents per project |
| **Stop** | `StopAgent` with a `session_id` stops that session. Without one it stops the project's *run*: the primary agent and every parallel run-all lane (`Manager.StopRunByUser`). Hand-started sessions are left alone |

#### Parallel run-all

`StartAgent(mode=start-all, parallel=N)` (N = 0 → the project's `max_parallel`, else 1) starts the primary lane as before and up to N−1 additional lanes, each picking the next ready task nobody is working on (`nextReadyTask` skips `Manager.BusyTasks`). Lanes chain independently in their own slot. "Pick next task and start it" is serialised per project (`Manager.laneLock`) so two lanes never pick the same task. `RUN_COMPLETE` is emitted once, by the last lane to stop. Wildfire stays single-lane: its refine and generate phases read merged results. A chained or parallel task inherits the sandbox the run was started with.

#### Hand-started sessions

`SessionService.StartSession` records a task with `kind: session` (title from the prompt's first line) and starts an agent in mode `session` in its own worktree, with the chat-style system prompt plus where it is working (`prompts.ComposeSessionSystemPrompt`) and the user's prompt as first message. Session tasks are excluded from run-all, wildfire and the refine phase (`task.ListOptions.QueueOnly`). There is no completion step: the agent runs until stopped, its worktree and branch are kept, and the session then waits for a finish action (or a resume — `StartSession` with `task_number`).

**Main-checkout sessions.** `StartSession` with `workspace: "main"` starts the session in the project's own checkout instead: an additional agent (mode `session`, no task) with the chat system prompt, the user's prompt as first message and an optional agent override (`StartOptions.Agent`). Nothing is recorded — no task, branch or worktree — so there is nothing to resume or finish: like chat, it is gone once stopped and its edits are simply in the checkout. A finish action or `task_number` on such a request is refused. It runs alongside the primary agent in the same directory; keeping the two out of each other's way is the user's call.

`SessionService.ListSessions` returns every unit of work in progress: running agents (`running`, or `needs_input` when the agent has an open issue such as an approval prompt) and finished work waiting for a finish choice (`ready_to_finish`). Each `Session` carries two classifications clients group by: `workspace` (`main` — the project's own checkout — or `worktree`) and `interactive` (true for chat and hand-started sessions, which a person talks to; false for automated runs — task, run-all, wildfire, generate).

#### Managed workspaces

A task uses a *managed* workspace when the project sets `finish_action`, `branch_template`, `worktree_root` or `base_ref`, or the task is a session or has a `finish` override (`models.UsesManagedWorkspace`). Otherwise it uses the legacy layout above.

| Aspect | Behavior |
|--------|----------|
| **Recorded once** | `agent.PlanWorkspace` assigns the branch and worktree path the first time the task runs and stores them on the task (`branch`, `worktree_path`). They are never recomputed — renaming the task or resetting task numbers cannot repoint them. `config.TaskWorkspace` is the single lookup every consumer uses (merge, diff, PR, branch service, insights) |
| **Branch name** | `branch_template` with `{number}` `{slug}` `{issue}` `{id}`; default `watchfire/{number}-{slug}`. Sanitised into a valid ref. If the name is taken, `-2`, `-3`, … — a managed workspace never takes over or deletes a branch it did not create |
| **Base** | `base_ref` (e.g. `upstream/main`) is fetched (best-effort) and the branch starts there with `--no-track`; empty = current HEAD |
| **Location** | `worktree_root` empty → `<project>/.watchfire/worktrees/<NNNN>-<slug>`. Set → `<root>/<project_id>/<NNNN>-<slug>` (`~` expands; a worktree outside the project is added to the sandbox's writable paths, and the task prompt gives the task file by absolute path) |
| **Retry** | A retry after the worktree was removed re-attaches the recorded branch instead of recreating it |
| **Setup command** | `setup_command` runs once per worktree, inside the PTY and the sandbox, before the agent (`agent.wrapWithSetup`; marker file in the worktree's git dir). Its output is visible in the session terminal; a failing setup exits before the agent starts and is retried on the next start |
| **User's checkout** | The pre-run auto-commit of a dirty checkout (`CommitDirtyMain`) happens only when work will be merged into it (legacy, or finish action `merge`) |

#### Finish actions

What happens to a session's branch and worktree once the work is done. Resolved task (`finish`) → project (`finish_action`); a hand-started session defaults to `ask`. With neither set the legacy path applies (`auto_merge` / `auto_delete_branch` / global GitHub auto-PR) — `HandleTaskDone` only consults finish actions when one resolves.

| Action | What happens | Worktree | Branch |
|--------|--------------|----------|--------|
| `ask` | Nothing; task gets `finish_state: pending` and waits for `FinishSession` | kept | kept |
| `pr` | Commit, push to `push_remote`, open a PR on `pr_base_repo`/`pr_base_branch` (draft if `pr_draft`); `Closes owner/repo#N` for imported issues | removed | kept locally |
| `push` | Commit and push | removed | kept locally |
| `merge` | `git merge --no-ff` into the branch checked out in the project | removed | deleted |
| `keep_branch` | Commit | removed | kept |
| `keep_worktree` | Commit | kept | kept |
| `discard` | Only via an explicit `FinishSession` | removed | deleted |

Rules:

- **No fallback to a local merge.** If a PR or push cannot be completed, the work stays exactly where it is, the task is left `pending` with `finish_error`, and a `TASK_FAILED`-shaped notification is raised. The run-all queue continues. (The legacy auto-PR path keeps its own fall-back-to-merge behaviour.)
- **Uncommitted edits are committed first**, whatever the action.
- **Failed work is not landed (v12.1).** When the agent reports `success: false`, neither the legacy path nor `merge`, `pr` or `push` runs. The task is parked (`verify_state: failed`, `finish_state: pending`) with its branch and worktree, also in projects without checks, and the run goes on. A task without any changes is cleaned up as usual.
- **The user's checkout is never reset or cleaned.** Git leaves uncommitted edits alone and refuses a merge that would touch them; a merge the user has in progress there is not aborted.
- **An empty branch is never published**: `pr`/`push` with no commits removes the worktree and records "no changes to publish".
- **A failed `merge`** sets `merge_failure_reason`, leaves the task `pending`, and halts the queue like the legacy merge failure.
- **Completion work is serialised per project** (`agent.lockProject`) because several sessions can finish at once and share one checkout.
- `SessionService.FinishSession(project, task_number, action)` applies a chosen action to waiting work, stopping a still-running agent on that task first and marking an unfinished session `done`.

#### GitHub issue import

`TaskService.ListGitHubIssues` and `ImportGitHubIssues` shell out to `gh api` (the auth the PR path already needs). Issues are read from `pr_base_repo` when set (the upstream in a fork workflow), else from the push remote's repository. Each imported issue becomes a task with `source: {kind: github_issue, repo, number, url}`, the issue body (optionally comments) as prompt, and status `draft` unless the caller asks for `ready` — issue text is written by other people. Re-import skips issues that already have a task. No status is synced back to GitHub beyond the PR's closing reference.

#### Pull request tracking and follow-ups

Once a finish action has opened a PR (`pr_url` on the task), the daemon keeps the task's view of it current.

| Aspect | Behavior |
|--------|----------|
| **Mechanism** | Polling through the `gh` CLI (`git.GetPRStatus`), the same login that opened the PR. No webhook and no admin rights on the repository are needed, so it works on repositories the user does not own. Strictly read-only towards GitHub |
| **Cadence** | `server.prTracker`: first pass 30 s after daemon start, then every 3 minutes, for every task with an open PR. A project with no open PR costs one directory scan and no `gh` call. `SessionService.RefreshPullRequests` does the same on demand |
| **What is recorded** | `pr_state` (`open` \| `draft` \| `merged` \| `closed`), `pr_checks` (`pending` \| `passing` \| `failing`; check runs and commit statuses both count, since CI systems use either), `pr_review` (`approved` \| `changes_requested`; latest verdict per reviewer, any outstanding change request wins), `pr_checked_at` |
| **Needs attention** | An open PR with failing checks or changes requested (`Task.PRNeedsAttention`, `pr_needs_attention` on the wire). The transition raises a `TASK_FAILED`-shaped notification; clients list it under "needs attention" |
| **On merge** | A `RUN_COMPLETE`-shaped notification, and the local branch kept by the `pr` finish action is deleted — unless any session on that branch is running or has unfinished work. A PR closed without merging keeps its branch. Merged and closed PRs are no longer polled |
| **gh unavailable** | Tracking pauses for that project with one log line; nothing else is affected |
| **Legacy webhook** | The v8 inbound `pull_request` webhook (`echo/handler_github.go`) is unchanged and independent of this |

**Follow-up sessions.** `SessionService.StartFollowUp(project, task_number, prompt)` opens a hand-started session on the PR's own branch. The daemon builds the session's prompt from the user's instruction, the failing checks and the review feedback (`git.FollowUpPrompt`; review text is marked as written by other people), records a session task with `follow_up_of: <n>` and default finish action `push`, and re-attaches the kept branch (fetching it from the push remote if the local copy is gone). Nothing is pushed until the user finishes the session; finishing with `push` updates the PR and triggers a re-read. One follow-up per PR at a time. Follow-ups are always started by a person, never automatically.

#### Task file integrity

Agents report completion by editing their task file, and an agent that rewrites the file from the schema drops the daemon's bookkeeping (`branch`, `worktree_path`, `kind`, `source`, …). The prompts tell agents to change only the status lines. As a backstop the agent manager snapshots the task when the agent starts and `agent.RestoreTaskBookkeeping` puts those fields back before the finish action runs.

#### Client surfaces

Every session capability is available from all three clients; the logic lives in the daemon.

| Capability | CLI | TUI | GUI |
|------------|-----|-----|-----|
| Start a session by hand | `session new` (`--main` for the project checkout) | `n` (prompt overlay; worktree only) | "New session" in the Sessions tab: new worktree (with a "Start from" branch), existing worktree (resume a stopped session) or main checkout |
| List sessions | `session list` | "Sessions (N)" group above the task groups | The project's Sessions tab (Interactive / Automated groups); the Sessions page for all projects |
| From MCP / Telegram | — | — | MCP: `list_sessions`, `start_session`, `stop_session`. Telegram: `/sessions`, `/session [main\|worktree] <prompt>`, `/session stop <slot>` (finishing stays on the three clients) |
| Follow a session's terminal | `session attach` (Ctrl+] detaches) | `Enter` on a session row; `Esc` back to the primary agent; `[` `]` / `Ctrl+p` `Ctrl+n` switch | Click a row in the Sessions tab (the project's chat is the first row) |
| Stop / resume | `session stop` / `session resume` | `S` / `s` on a session row | Row actions |
| Finish | `session finish --pr\|…` | `f` (finish menu; discard confirm-gated) | Finish bar above the terminal, or "Finish…" modal |
| Finish action per task | — | "Finish" selector in the task form | "When done" select in the task modal |
| Workflow settings | `workflow` | "Workflow" section in project settings | "Workflow" section in project settings |
| Issue import | `task import` | `g` (import overlay) | "Import" button in the Tasks tab |
| Parallel run-all | `run all --parallel N` | uses the project's `max_parallel` | "lanes" control next to Run All |
| No-trace init | `init --work-repo` | — | "Work repository (leave no trace)" in Add Project |
| PR status | `pr list` (`--cached` skips GitHub); shown in `task list` | PR badge on the task | PR badge on the task; failing checks and change requests under Needs attention |
| Follow-up on a PR | `pr fix <n> [instruction]` | follow-up key on a task with an open PR | "Follow up" on the task |

The TUI and GUI terminals follow an *attached session* (empty = the primary agent). Their chat auto-start only ever considers the primary agent. Starting a task while the primary agent is doing real work runs it alongside (`new_session`) on projects with a finish action; an idle chat is replaced as before, and legacy projects always replace.

#### Version skew

`DaemonStatus` reports `version` and `api_level` (11 = everything in this section; a pre-v11 daemon reports 0). A client newer than the daemon hides session features and asks for a daemon restart; an older client against a v11 daemon works unchanged because every agent RPC defaults to the primary agent.

### System Tray

The menu buckets projects by status (`internal/daemon/tray/menu.go`):

| Section | Content |
|---------|---------|
| **⚠ Needs attention** | Projects with failed tasks (failed count as subtitle); click focuses the Tasks tab |
| **● Working** | Projects with a running agent — **chat included** (subtitle: task title, or "chat session"). "Working" simply means "an agent is running"; the same rule drives the GUI's `isAgentWorking` (dashboard dots, activity sort, mini monitor) |
| **○ Idle** | Everything else, capped with an overflow row |
| **Notifications** | Recent notifications.log entries + latest weekly digest |
| **Update / Quit** | Update-available row when applicable; quit shuts the daemon down |

The tray icon switches to its active variant while anything is working. Rebuilds are event-driven (agent lifecycle onChange + watcher fs events), coalesced to ≤ 4 Hz.

**Tooltip**: "Watchfire — {n} projects, {m} active agents"

### Desktop Notifications

The daemon sends desktop notifications on agent completion/error via the `internal/daemon/notify` package. Platform-abstracted:

| Platform | Backend |
|----------|---------|
| **macOS** | Native `UNUserNotificationCenter` via CGo (sets `NSApp` icon so notifications show Watchfire logo) |
| **Linux** | `github.com/gen2brain/beeep` |
| **Other** | No-op (logs to stderr) |

The `tray` package calls `notify.Send(title, message)` — the icon is embedded in the `notify` package.

### Verified Merge (v12)

A project may say what finished work must pass: `checks` (commands) and `reviewer` (an agent), stored in `project.yaml`. **With neither set, nothing in this section applies** and tasks finish as in v11.

When a task with something to pass is done and its finish action is merge, pr or push, the daemon verifies the work before the finish step (`internal/daemon/agent/verify.go`):

1. Commit what the agent left uncommitted.
2. **Merge:** merge the target branch's current commit into the task's branch, in the task's own worktree (its dependencies are installed there). **PR / push:** the branch is checked as it is.
3. Run the checks one after the other in the worktree, under the project's sandbox, with `CI=1`, a time limit (`check_timeout`, 15 minutes by default) and their own process group. All checks run even if one fails, so the agent sees every failure at once.
4. If they pass and a reviewer is set, that agent reads the diff against the acceptance criteria and answers `VERDICT: PASS` or `FAIL`. A reviewer that cannot answer (not installed, out of quota) is recorded as an error and does not hold work back.
5. **Merge:** land exactly the tested commit. The merge commit is made first (`git commit-tree`) and the target is only fast-forwarded to it, so git itself refuses when anybody, inside Watchfire or not, has committed there. If the target branch moved meanwhile, go back to 2. The merge never resets the user's checkout; git refuses it when it would touch a file with uncommitted edits, and the work then waits as `finish_state: pending`.

Verifications of one project run one at a time (`verifyQueues`). The project lock (`lockProject`) is only held while state is saved or the merge lands, never while checks run.

| Outcome | What happens |
|---------|--------------|
| Passed | Finish step runs; `verify_state: passed` |
| Failed, attempts left | `ready` + `verify_state: fixing`; the same slot starts the agent on the same branch with the failing output, the conflicting files or the review in its prompt |
| Failed after 3 fixes | **Parked:** `verify_state: failed`, `finish_state: pending`, `success: false`. The user is notified and the run goes on. Retrying starts from the failure; choosing merge, PR or push takes the work as it is (`overridden`) |
| Merge conflict | Counts as a failure; the agent repairs it |
| Agent reported `success: false` | Not checked; parked with its reason |
| Checks stopped by the user | Kept, `finish_state: pending`, no verdict |
| Daemon stops during checks | Not waited for. The next daemon verifies again (run journal); a verification a person started is handed back as pending |

**Sessions.** A hand-started session whose agent ends by itself is verified and merged like a task, unless it is a follow-up on a pull request or started from another branch. Stopping a session still means "wait for me". Choosing merge, PR or push for unchecked work verifies it first (`Manager.VerifyThenFinish`): `FinishSession` returns with `verify_state: checking`, and a repair runs in a session of its own.

**Agents cannot change what they must pass.** An automated run snapshots the checks when it starts and restores them afterwards, unless they were changed through Watchfire, which records a digest under `~/.watchfire/approved-checks/`, outside the agent's sandbox. In a project without a sandbox this guards against accidents, not against an agent that sets out to change the digest.

**Dependencies.** `depends_on` on a task keeps Run All and wildfire from starting it until those tasks have landed (`Task.Landed`). A parked task blocks only what depends on it. Starting one task by hand ignores it.

Results are stored as `<n>.checks.yaml` next to the task. `config.SuggestChecks` proposes checks from build files (Makefile, package.json, Go, Cargo, Python, Gradle, Maven); the user confirms them.

### Inbox and Review (v12)

`ReviewService` answers two questions for every client: what waits for the user, and what became of one task's work.

**Inbox** (`internal/daemon/server/inbox.go`). `ListInbox` returns, for one or all projects, first what needs the user — agents with an open question, work that failed its checks or could not be merged, failed tasks, work waiting for a finish choice, pull requests that need attention — then results nobody has reviewed. It is computed from the tasks and running agents; only two things are stored: `reviewed_at` on a task, and `~/.watchfire/inbox.yaml` with the time the Inbox was first asked for, so that work from before v12 does not flood it.

The answer also has `recent` (dealt with in the last 7 days, at most 20) and `projects`: for each one the runs at work, the ready, blocked and draft counts, and whether it has checks and a definition. From these the clients say something useful when nothing waits: what is running, and what could be done next. `ProjectLine` in `internal/review` and `projectLine` in `gui/src/renderer/src/lib/inbox-home.ts` word it alike.

**Review.** `GetReview` gives the task, its last checks, the merge commit, why an undo or running the app is not possible, and the app's state. `GetTaskDiff` gives the changes. What a task's state is called and which actions it offers is decided in the clients by one rule set, kept in step in two places: `internal/review` (TUI, CLI) and `gui/src/renderer/src/lib/review.ts`.

| Action | What the daemon does |
|--------|----------------------|
| Mark reviewed | `SetReviewed` stamps or clears `reviewed_at` |
| Request changes | `RequestChanges` with a message and line comments. Work that has not landed: the same task is queued again on its own branch (`retry`); refused when that branch is only on GitHub or belongs to an auto-PR, which the task does not record. An open pull request: a follow-up session starts (`follow_up`). Merged work: a new task is queued (`new_task`) |
| Undo merge | `UndoMerge` reverts the task's merge commit with a new commit on the checked-out branch and records it as `undone_commit`. Refused while the task is worked on, when the checkout has edits in the way, or when the revert conflicts |
| Run the app | `StartApp` runs the project's `run_command` in the task's worktree, or in the project folder when the work is merged there, with a free port in `PORT` (`agent/app.go`). The address is read from its output. Stopped by `StopApp`, by any action that changes the work, and with the daemon |
| Merge, merge anyway, discard, other finish actions | `SessionService.FinishSession` |

### Agent State (v12)

What an agent is doing is taken from the agent where it says so, and read from its screen otherwise.

| Backend | Source |
|---------|--------|
| Claude Code | Hooks passed with `--settings` at launch, next to the user's own. Each appends one line to `~/.watchfire/agent-events/<uuid>/events.jsonl`, which the daemon follows and removes afterwards. Not on Windows |
| Codex | The session's own rollout file. Codex hooks are not used: the user would have to trust them |
| Others | The screen |

A backend takes part by implementing `backend.StateReporter` (`backend/state.go`): where the file is, and how a line reads as a `StateEvent`. `agent/state.go` turns events into `Process` state:

- **`activity`** on `AgentStatus` and `Session`: `working`, `waiting` (its turn is over) or empty (not known). Clients show "Working" and "Your turn".
- **Issues**: a question, a permission request, a usage limit or a missing login. While an agent reports that it works, text on its screen that merely looks like a limit or a login prompt is ignored.
- **The transcript's path**, for history, tokens and resuming. Codex conversations can be resumed; the stored rollout is put into the new session's `CODEX_HOME`.

**Folder trust.** Claude Code and Codex ask before the first session in a folder whether it can be trusted, and Claude Code preselects no. Watchfire does not answer for the user: the session waits as "needs you" (`agent/trustquestion.go`). Older dialogs, which preselect yes, are still accepted.

**Agents that stop halfway** (`agent/stall.go`). An automated agent whose turn ended without marking its task done is reminded after 2 minutes, twice at most. Then the task is marked failed and waits for the user with its branch — also in a project without checks, since nobody said that this work is finished — and the run goes on. Nothing happens for 10 minutes after a person typed, or while the agent's own background work runs. Without a task to give up, the session is marked as waiting instead.

**The task file belongs to the agent from its launch on.** The daemon records the start before launching; written afterwards, it would undo the "done" of a quick agent.

### Live Changes (v12)

`DaemonService.SubscribeChanges` streams `{project_id, topics}` with the topics `tasks`, `sessions` and `project`. It says what to read again, not what changed. `server/changes.go` collects changes for 150 ms and never drops one for a slow reader. They come from the file watcher, from agent state, and from every call that changes something (the auth interceptor sees them all).

In the app the main process follows the stream and passes it on to every window. Views use `useFresh` (`lib/live.ts`): they read when something they show changed, once a minute regardless, and at the old intervals when nobody reports changes (an older daemon, a lost connection).

**Connections.** A browser opens at most six connections to one host name, for all windows together, and a stream holds one. `lib/grpc-client.ts` therefore gives each stream a name of its own, `s<n>.localhost`, which the daemon accepts as a host but not as an origin.

### Automated Tests

| What | Where | Runs in |
|------|-------|---------|
| Daemon with a scripted agent, restarts and crashes included | `internal/daemon/server/*_e2e_test.go` | `make test`, on macOS and Linux |
| Both Linux sandboxes, with real commands | `internal/daemon/agent/sandbox_linux_test.go` | `make test` on Linux. `WATCHFIRE_REQUIRE_SANDBOX=landlock,bwrap` makes a missing one a failure |
| Webhooks of the three Git hosts and the Slack OAuth flow, set up over the authenticated API | `internal/daemon/server/inbound_git_e2e_test.go` | `make test` |
| The app's interface in headless Chrome against a real daemon | `gui/test/` | `npm run test:render` in `gui/`. Needs Chrome and Go |

All of them use a throwaway `HOME` and never start a coding agent.

### Crash Recovery

| Scenario | Behavior |
|----------|----------|
| **Agent crashes** | Daemon detects PTY exit, stops task |
| **Daemon stops or crashes mid-run** (v12) | The next daemon reads the run journal (`agents.yaml`) and resumes task, Run All and wildfire runs in the slot and worktree they had |
| **Daemon stops between "done" and "merged"** (v12) | The next daemon runs the finish step for that task, then resumes the run |
| **Agent process survives the daemon** (v12) | Stopped first, only if both its PID and its start time match the journal (not on Windows) |
| **Daemon crashes during checks** (v12) | `cleanInterruptedChecks` ends the check still running (PID and start time are in `<n>.checks.yaml`) and resets the worktree to the tested commit, before anything is committed there. It acts only on a result that says `running` and a branch still at that commit, so such a result must never outlive its checks |
| **Terminal output breaks the emulator** (v12) | The panic is logged and that chunk is dropped; the daemon and other agents go on |

**What does not resume** (v12): a run the user stopped; anything after the tray's "Quit Watchfire" (`quit: true` in the journal); a run interrupted more than an hour ago, or three times in a row without finishing a task (both raise a "run interrupted" notification); chats and hand-started sessions. `watchfire daemon stop` and app updates do resume at the next start.

**Never guessed:** recovery acts on the journal alone. A leftover branch that is not in it is left as it is. With v10 auto-PR, a branch that was already pushed is not merged locally.

Code: `internal/daemon/agent/journal.go` (writing), `internal/daemon/server/recovery.go` (reading).

### Task Metrics & Code-Output Analytics

On every task completion the daemon writes a per-task metrics sidecar next to the task file — `<project>/.watchfire/tasks/<n>.metrics.yaml` (`internal/daemon/metrics/capture.go`, struct `models.TaskMetrics`). Base fields: `task_number`, `project_id`, `agent`, `duration_ms`, `exit_reason` (`completed` | `failed` | `stopped` | `timeout`), `captured_at`, plus per-backend token/cost (`tokens_in`, `tokens_out`, `cost_usd`, all nullable).

**Code-output fields (v8 Inferno).** The task-done merge path (`internal/daemon/agent/taskdone.go`) computes what the agent actually shipped *before* the worktree is cleaned up, and records it onto the same sidecar:

| Field | Source |
|-------|--------|
| `commits` | `git rev-list --count <merge-base>..watchfire/<n>` |
| `files_changed`, `lines_added`, `lines_removed` | the `internal/daemon/diff` package (the same stats used for the Inspect viewer and the auto-PR body) |
| `net_lines` | `lines_added − lines_removed` |
| `merged` | `true` when the local silent merge succeeds; `false` for auto-PR (push pending, not merged to default) |
| `merge_kind` | `silent` or `auto_pr` — the two task-completion paths (see CLAUDE.md task-completion lifecycle) |

Capture is best-effort and backward compatible: metrics files written before v8 have no code fields and read back as zeros.

**Insights rollup.** `internal/daemon/insights` aggregates the sidecars into `ProjectInsights` / `GlobalInsights`. Beyond the task-throughput totals (tasks done/failed, duration, tokens, cost), v8 adds shipped-code totals — `TotalCommits`, `TotalFilesChanged`, `TotalLinesAdded`, `TotalLinesRemoved`, `NetLines`, `TasksMerged`, `TasksViaPR`, and a `MetricsMissingCode` coverage counter (so the UI can honestly say "based on N of M tasks"). Per-day buckets gain `lines_added` / `lines_removed` (a code-churn sparkline alongside tasks-by-day), per-agent rows gain commits/lines (output per agent, not just task count), and the global top-projects list gains commits/lines/net/merges (top by churn).

**Sessions and tokens (v11).** The headline of every insights surface is *sessions run*, *lines changed* and *tokens spent*; tasks done is a planning figure and sits in the second row. `internal/daemon/insights/sessions.go` layers this onto the task rollup:

- A **session** is one agent run. Every run (chat, hand-started session, task run, wildfire phase, generate mode) leaves one session log under `~/.watchfire/logs/<project_id>/`, so the logs are the count. A session is windowed and bucketed by its end time; `chat` and `session` modes are *interactive*, the rest *automated*.
- **Tokens** come from the session's JSONL transcript (`metrics.TranscriptUsage`): input, output, cache reads and cache writes, counted once per model response (a transcript repeats a response's usage on each of its lines). The result is stored next to the log as `<logID>.usage.json` — written when the session ends, or lazily the first time a rollup sees an older log — so a rollup never re-parses a transcript. Claude Code and, since v12, Codex transcripts carry usage, and a session with no user message has no transcript; `sessions_with_tokens` lets a surface say "tokens from N of M sessions".
- `SessionTotals` (sessions total / interactive, session duration, the four token figures, sessions with tokens) is embedded in `ProjectInsights` and `GlobalInsights`. Day buckets gain `sessions` and `tokens`; agent rows gain `sessions` and the cache figures (their `total_tokens_in` / `total_tokens_out` are now filled); top-project rows gain `sessions` and `tokens`, are ranked by sessions, and include projects that ran sessions without completing a task.
- Lines changed still come from the per-task code metrics, so a main-checkout session's edits are not measured.
- The rollup cache is dropped when a session log is written, as well as on task and metrics changes. Cache files carry a schema number (3) so entries from an older daemon are recomputed.

**Session history (v11).** The GUI's Sessions tab lists ended sessions under *History*, from `LogService.ListLogs` (`LogEntry.tokens` carries the session's token total). Selecting one shows its transcript (`GetLog`) in place of the terminal, drawn as a conversation (`TranscriptView`: the user's messages set apart, the agent's replies as formatted text, runs of tool calls folded into one line), opened at its end. History replaced the GUI's Logs tab, which listed the same logs. Because the list is the logs on disk, it survives daemon and app restarts. Interactive sessions that left no transcript (a chat opened and closed without a word) are hidden behind a "Show N empty chats" toggle, and their view says so instead of dumping the raw terminal capture. Live sessions do not survive a daemon restart — their processes are children of the daemon.

**Resuming a past session (v11).** `StartSessionRequest.resume_log_id` continues the conversation behind a session log. The daemon reads the agent's own session ID and working directory out of the stored JSONL transcript (`backend.Resumer.ResumeInfo`) and starts a session **where that one ran**: the main checkout (a main-checkout session, forced to the agent that had the conversation), or the worktree of a hand-started session that is still waiting (its task is resumed). The agent is started with its resume flag (Claude Code: `--resume <session-id>`); when the agent has pruned its own copy of the transcript, the stored one is put back first (`EnsureResumable`, never overwriting an existing copy). It is refused, with the reason, when the folder is gone, the log has no conversation, the run was an automated task run, or the backend does not implement `Resumer` (only Claude Code does). Resuming a stopped worktree session by `task_number` also continues its latest conversation when there is one, and otherwise starts fresh as before. A resumed session appends to the transcript it continues, so its token usage is counted from its own start time only (`metrics.TranscriptUsageSince`). The GUI offers **Resume** on a History transcript; the CLI has `session new --resume <log-id>`. `LogEntry.has_transcript` tells clients a log can be resumed.

**Conversations (v11).** Every session belongs to a conversation, identified by a `conversation_id`: a new session gets a fresh UUID, a resumed one takes the ID of the conversation it continues. It is on the running session (`Session.conversation_id`) and written to the session log's header (`conversation_id:`, surfaced as `LogEntry.conversation_id`). A log written before conversation IDs existed is given one the first time it is listed (`config.ListLogs`), recorded by adding the header line in place: the agent's own session ID when a transcript was kept — so a session and one that resumed it land in the same conversation without ever having been linked — else a new UUID. Clients list conversations, not runs: the GUI's History shows one row per conversation (opened on its newest transcript, which holds the whole exchange; tokens and time summed over its runs; "resumed N×"), leaves out a conversation that is live right now — that one is among the running sessions — and deletes all of a conversation's logs together. Insights still count runs.

**Starting from a branch (v11).** `StartSessionRequest.base_ref` is the ref a new worktree session's branch starts from; it is stored on the session task as `base_ref` (omitted when empty) and wins over the project's `base_ref`. The chosen branch is never modified. A PR opened by the session's finish action targets that branch (the remote branch for `origin/x`, the same-named branch for a local `x`) unless the project pins `pr_base_branch`. `GitInfo.local_branches` / `remote_branches` list the choices (most recently committed first, capped at 200 each). The GUI's New session dialog has **Start from** for a new worktree and an **Existing worktree** choice that resumes a stopped session; the CLI has `session new --from <ref>`, the MCP tool `start_session` takes `base_ref`.

**Reports & digest.** These still report tasks; sessions and tokens are not in the exports yet. The CSV/Markdown export (`internal/daemon/insights/csv.go`, `internal/daemon/insights/templates/*.tmpl`, the GUI `useExportReport()` hook, the `Ctrl+e` TUI picker) gains the code-output columns/section, and the weekly digest gains a code-output summary (commits, ±lines, net, merged / via-PR).

---

## CLI/TUI (`watchfire`)

### Overview

The CLI/TUI is the primary interface for developers. A single binary (`watchfire`) operates in two modes: CLI commands for scripting/automation, and TUI mode for interactive work. It's project-scoped — run from within a project directory.

### Modes

| Mode | Entry | Description |
|------|-------|-------------|
| **TUI** | `watchfire` (no args) | Interactive split-view: task list + agent terminal |
| **CLI** | `watchfire <command>` | Scriptable commands, returns to shell |

### Daemon Interaction

| Scenario | Behavior |
|----------|----------|
| **Daemon not running** | CLI/TUI starts daemon automatically before proceeding |
| **Daemon shuts down** | CLI/TUI closes |
| **Multiple instances** | Can run multiple `watchfire` instances in different projects simultaneously |
| **Project not in index** | CLI auto-registers the project in `~/.watchfire/projects.yaml` on any project-scoped command |

### Commands

#### Global

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire` | | Start TUI |
| `watchfire version` | `--version`, `-v` | Show version (all components) |
| `watchfire help` | `-h` | Show help |
| `watchfire update` | | Update all components (daemon, CLI/TUI, GUI) |
| `watchfire init` | | Initialize project in current directory. v11: `--work-repo` preset for a repository the user does not own (`--git-exclude`, worktrees under `~/.watchfire/worktrees`, finish action `pr`); individual workflow flags as for `watchfire workflow` |

#### Project Lifecycle

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire define` | `def` | Edit project definition in $EDITOR |
| `watchfire configure` | `config` | Configure project settings (interactive) |
| `watchfire sandbox` | | v11.1: show or change whether agents run sandboxed — `on` / `off` / `global` for the project, `--global on|off` for the default. No argument = print the setting and what it resolves to |
| `watchfire inbox` | | v12: what waits for the user in every project (`--here`: only this one) |
| `watchfire review <task>` | | v12: where a task's work stands and what can be done with it. `--diff`; `done <task...>\|--all`, `changes <task> <text>`, `undo <task>`, `run <task>` |
| `watchfire checks` | | v12: show the project's checks. `suggest [--apply]`, `add <name> <command>`, `remove <name>`, `set --reviewer --timeout --run`, `result <task>` |
| `watchfire workflow` | | v11: show or change workflow settings — `--finish`, `--pr-draft`, `--base`, `--branch-template`, `--push-remote`, `--pr-base`, `--pr-base-branch`, `--worktree-root`, `--setup`, `--max-parallel`; `--reset` returns to v10 behaviour. No flags = print current settings |

#### Task

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire task list` | `task ls` | List tasks (excludes soft-deleted) |
| `watchfire task list --deleted` | | List soft-deleted tasks |
| `watchfire task add` | | Add new task (interactive prompts) |
| `watchfire task quick` | | v10 Torch quick-add: opens `$EDITOR` with a bullet-list template — one task per top-level bullet, created through the validated `CreateTasksBatch` path. `--stdin` reads the list from stdin; tasks default to `ready` (`--draft` to opt out); `#` comment lines are stripped |
| `watchfire task <taskid>` | | Edit task (interactive) |
| `watchfire task delete <taskid>` | `task rm <taskid>` | Soft delete task (sets deleted_at) |
| `watchfire task restore <taskid>` | | Restore soft-deleted task |
| `watchfire task import [issue...]` | | v11: create tasks from GitHub issues. With numbers imports those; otherwise lists issues matching `--query` / `--label` / `--assignee` / `--state` / `--limit` (`--repo` overrides the repository) and asks which to import (`--all` imports every listed one, `--list` only lists). Drafts unless `--ready`; `--comments` includes comments; `--finish` sets the tasks' finish action |

#### Execution

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire run [taskid\|all]` | | No arg = chat mode. taskid = run task. `all` = run all ready tasks in sequence. v11: `run all --parallel N` works through the queue in N sessions; `run <taskid> --alongside` runs the task in a new session next to the running agent |
| `watchfire chat` | | Start interactive chat session with project context |
| `watchfire plan` | | Generate tasks from project definition |
| `watchfire generate` | `gen` | Generate project definition using agent |
| `watchfire definition retrofit` | | v10 Torch: run a `retrofit-definition` session that folds completed tasks back into the definition. `--archive` offers to archive the folded tasks afterwards (confirm-gated; `--yes` skips the prompt) |
| `watchfire wildfire` | `fire` | Autonomous three-phase loop until no new tasks or Ctrl+C |

#### Sessions (v11)

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire session new [prompt]` | | Start a session in its own worktree and attach. `--title`, `--agent`, `--finish`, `--detach`, `--from <ref>` (branch to start from), `--resume <log-id>` (continue a past session's conversation) |
| `watchfire session list` | `session ls` | Running sessions and work waiting for a finish action (`--all` = every project) |
| `watchfire session attach <ref>` | | Attach to a running session by slot, session ID or task number. Ctrl+] detaches without stopping it |
| `watchfire session stop <ref>` | | Stop a session's agent; worktree and branch are kept |
| `watchfire session resume <taskid>` | | Restart a stopped session's agent in the same worktree |
| `watchfire session finish <taskid>` | | Apply a finish action: `--pr`, `--push`, `--merge`, `--keep-branch`, `--keep-worktree`, `--discard` (confirm-gated; `--yes` skips) |
| `watchfire pr list` | `pr ls`, `pr status` | Re-read this project's pull requests and show state, checks and review for each (`--cached` = last known, no GitHub call) |
| `watchfire pr fix <taskid> [instruction]` | `pr follow-up` | Open a follow-up session on the PR's branch (`--agent`, `--detach`); finish it with `session finish <n> --push` to update the PR |

Session and PR commands refuse to run against a daemon older than API level 11 and say how to restart it.

#### Daemon

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire daemon start` | | Start the daemon (no-op if already running) |
| `watchfire daemon status` | | Show daemon host, port, PID, uptime, and active agents |
| `watchfire daemon stop` | | Stop the daemon via SIGTERM |

#### MCP

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire mcp serve` | | Run the stdio MCP server (spawned by MCP clients, not by users; auto-starts daemon). `--read-only` serves observation tools only |
| `watchfire mcp install [client]` | | Register the MCP server with a client: `claude-code`, `codex`, `gemini`, `opencode`, `copilot`. No arg = interactive picker. `--print` emits generic JSON config |

#### Telegram (v10 Torch)

| Command | Alias | Description |
|---------|-------|-------------|
| `watchfire integrations add telegram` | | Store the bot token (keyring) + enable the bridge — the only integration kind addable from the CLI |
| `watchfire telegram pair` | | Begin pairing: prints the one-time code + `t.me` deep link, polls until paired/expired |
| `watchfire telegram status` | | Show bridge status and the paired-chats list |

### `watchfire init` Flow

```
1. Check for git → if missing, initialize git repo
2. Create .watchfire/ directory structure
3. Create initial project.yaml (generated UUID, name from folder)
4. Append .watchfire/ to .gitignore (create if missing)
5. Commit .gitignore change
6. Prompt: agent, if settings name none
7. Prompt: "Run agents in a sandbox?" (default: the global setting)
8. Save project.yaml
9. Register project in ~/.watchfire/projects.yaml
```

### TUI Layout

```
┌──────────────────────────────────────────────────────────────────────┐
│ ● project-name  Tasks | Definition | Settings    Chat | Logs  ● Idle│
├────────────────────────────────────────┬─────────────────────────────┤
│  Task List                             │  Agent Terminal / Logs      │
│                                        │                             │
│  Draft (2)                             │  > Starting session...      │
│    #0001 Setup project structure       │                             │
│    #0004 Add authentication            │  Claude Code v2.1.31        │
│                                        │  ~/source/my-project        │
│  Ready (1)                             │                             │
│  ● #0002 Implement login flow    [▶]   │  > Working on task...       │
│                                        │                             │
│  Done (3)                              │                             │
│    #0003 Create database schema  ✓     │                             │
│    #0005 Add unit tests          ✓     │                             │
│    #0006 Fix bug in auth         ✗     │                             │
│                                        │                             │
├────────────────────────────────────────┴─────────────────────────────┤
│ Ctrl+q quit  Ctrl+h help  Tab switch panel           a add  s start │
└──────────────────────────────────────────────────────────────────────┘
```

**Header bar:**

| Element | Position | Description |
|---------|----------|-------------|
| **Project dot** | Far left | Colored dot using `project.color` |
| **Project name** | After dot | Project name from `project.yaml` |
| **Tabs** | After the name | `Sessions`, `Tasks`, `Definition`, `Settings` — active tab highlighted; `1`–`4` or a click selects one. The TUI opens on **Sessions** (v11) |
| **Branch** | After the tabs | Current branch, cut to the space left; `✱` when dirty |
| **Agent badge** | Far right | `● Idle`, `● Working`, `● Wildfire`, `⚠ Issue` |

**Status bar:**

| Element | Position | Description |
|---------|----------|-------------|
| **Key hints** | Left | Context-sensitive shortcuts for current focus/state |
| **Connection status** | Right | `Connected` or `⚠ Disconnected` (with reconnect indicator) |

**Panel divider:** Draggable with mouse to resize left/right split.

The header and the status bar are exactly one line each and the view exactly as tall as the terminal: a wrapped bar or an extra row scrolls the tab bar off the top. The status bar builds its right side first (update notice, connection state) and fits the key hints into what is left; `oneLine` cuts either bar as a last resort (`TestViewFitsTheTerminalHeight`, `TestHeaderIsAlwaysOneLine`, `TestStatusBarNeverWraps`).

**Left panel tabs:**

| Tab | Content |
|-----|---------|
| **Sessions** (v11) | Everything at work, as in the GUI's Sessions tab (`sessionstab.go`): **Interactive** (the project's chat first, then hand-started sessions), **Automated** (task runs, Run All, wildfire, and work waiting for a finish choice) and **History** — one row per past conversation (see "Conversations (v11)"), without the conversations that are live and without chats nobody typed into. `Enter` attaches the terminal to a running row, opens the finish menu on waiting work, and opens a History row's transcript in the right panel (`Esc` returns to the terminal). `r` on a History row resumes that conversation. `n` new session, `S` stop, `s` resume a stopped session, `f` finish, `w` wildfire, `!` start all |
| **Tasks** | The task queue grouped by status (Draft, Ready, Done). Sessions are not listed here |
| **Definitions** | Markdown editor for project definition |
| **Settings** | Git config, automation toggles |

**Right panel:** the agent terminal (live stream from the daemon) of the attached session. While a History row is open it shows that session's transcript instead. There are no right-panel tabs.

### TUI Navigation

| Input | Action |
|-------|--------|
| `Tab` | Switch between left/right panels |
| `j/k` or `↓/↑` | Move up/down in lists |
| `h/l` or `←/→` | Switch tabs |
| `1/2/3/4` | Switch left panel tabs (Sessions/Tasks/Definition/Settings) |
| `Enter` | Select/edit item |
| `Esc` | Close overlay / cancel / go back |
| `Ctrl+s` | Save in overlay forms |
| `Mouse click` | Select item, switch panels/tabs |
| `Mouse scroll` | Scroll lists and terminal |
| `Ctrl+q` | Quit |
| `Ctrl+h` | Help overlay |

**Task actions (when task list focused):**

| Key | Action |
|-----|--------|
| `a` | Add new task |
| `e` / `Enter` | Edit selected task |
| `s` | Start task (move to Ready + start agent) |
| `r` | Move task to Ready |
| `t` | Move task to Draft |
| `d` | Mark done; on a done task, open its review |
| `v` | Inbox (also from the Sessions tab) |
| `x` | Delete (soft) |

**Note:** Single-letter shortcuts only work when task list panel is focused. When agent terminal is focused, all input goes to the agent.

**Output is opened once per process.** An agent whose process ended still counts as running while its work is checked; `Model.terminalRun` / `endedRun` keep the terminal from opening, and so replaying, its output again.

### TUI Features

- Mouse enabled (click, scroll)
- Vim-like + arrow key navigation
- Resizable panels
- Scroll support in all panels
- Real-time updates from daemon
- Type into agent terminal when Chat panel focused

### TUI Architecture

**Pattern:** Bubbletea Elm architecture (Model → Update → View).

| Concept | Role |
|---------|------|
| **Model** | Application state: tasks, agent status, terminal buffer, focus, overlays |
| **Update** | Processes messages (key events, mouse events, gRPC responses, window resize) → returns new model + commands |
| **View** | Renders model to string using lipgloss styling → Bubbletea writes to terminal |

**Component hierarchy:**

```
App (root model)
├── Header              — project dot, name, tab selectors, agent badge
├── LeftPanel
│   ├── TaskList        — grouped task list with status sections
│   ├── DefinitionView  — read-only viewport of project definition
│   └── SettingsForm    — editable project settings fields
├── RightPanel
│   ├── Terminal        — raw PTY output viewport
│   └── LogViewer       — log list + log content viewport
├── StatusBar           — key hints, connection status
└── Overlays
    ├── HelpOverlay     — keybinding reference
    ├── TaskAddForm     — title, prompt, criteria, status fields
    ├── TaskEditForm    — edit existing task fields
    └── ConfirmDialog   — inline y/n confirmation in status bar
```

**Message routing:** Global keybindings (Ctrl+q, Tab, Ctrl+h) are handled at root level first. If an overlay is active, it captures all remaining input. Otherwise, input routes to the focused panel.

**Custom message types:**

| Message | Source | Purpose |
|---------|--------|---------|
| `DaemonConnectedMsg` | Init command | Daemon gRPC connection established |
| `DaemonDisconnectedMsg` | Connection monitor | Lost connection to daemon |
| `ProjectLoadedMsg` | `GetProject` RPC | Project data loaded |
| `TasksLoadedMsg` | `ListTasks` RPC | Task list refreshed |
| `AgentStatusMsg` | `GetAgentStatus` RPC | Agent status polled |
| `ScreenUpdateMsg` | `SubscribeScreen` stream | Pre-rendered ANSI screen from agent |
| `AgentIssueMsg` | `SubscribeAgentIssues` stream | Auth/rate limit issue detected or cleared |
| `TaskSavedMsg` | `CreateTask`/`UpdateTask` RPC | Task save confirmed |
| `ProjectSavedMsg` | `UpdateProject` RPC | Settings/definition save confirmed |
| `LogsLoadedMsg` | `ListLogs` RPC | Log list loaded |
| `LogContentMsg` | `GetLog` RPC | Single log content loaded |
| `ErrorMsg` | Any RPC | gRPC error to display |

**Command pattern:** All gRPC calls are wrapped as `tea.Cmd` functions. Streaming RPCs (`SubscribeScreen`, `SubscribeAgentIssues`) run in goroutines that call `Program.Send()` to push messages back into the update loop.

### TUI State Management

| State | Source RPC | Cache Strategy |
|-------|-----------|----------------|
| **Project config** | `GetProject` | Load once on startup, refresh on `ProjectSavedMsg` |
| **Task list** | `ListTasks` | Load on startup, refresh after any task mutation |
| **Agent status** | `GetAgentStatus` | Poll every 2s while agent running |
| **Terminal output** | `SubscribeScreen` | Pre-rendered ANSI screen snapshots (viewport displays latest) |
| **Agent issues** | `SubscribeAgentIssues` | Latest issue held in model, cleared when issue resolves |
| **Past sessions** | `ListLogs` | Loaded when the Sessions tab is selected and when the number of running sessions changes |
| **Past session content** | `GetLog` | Loaded when a History row is opened |

**Note:** The TUI does NOT use the `Subscribe` event stream. That stream is designed for the GUI's multi-project view. The TUI is project-scoped and uses targeted RPCs: `SubscribeScreen` for pre-rendered ANSI content, `SubscribeAgentIssues` for issue notifications, and polling `GetAgentStatus` for agent state.

### TUI gRPC Usage

Full mapping of TUI actions to gRPC RPCs:

| TUI Action | RPC | Service |
|------------|-----|---------|
| Load project | `GetProject` | ProjectService |
| Save definition | `UpdateProject` | ProjectService |
| Save settings | `UpdateProject` | ProjectService |
| List tasks | `ListTasks` | TaskService |
| Add task | `CreateTask` | TaskService |
| Edit task | `UpdateTask` | TaskService |
| Change task status | `UpdateTask` | TaskService |
| Delete task | `DeleteTask` | TaskService |
| Restore task | `RestoreTask` | TaskService |
| Start agent | `StartAgent` | AgentService |
| Stop agent | `StopAgent` | AgentService |
| Poll agent status | `GetAgentStatus` | AgentService |
| Stream terminal | `SubscribeScreen` | AgentService |
| Send keystrokes | `SendInput` | AgentService |
| Resize terminal | `Resize` | AgentService |
| Stream issues | `SubscribeAgentIssues` | AgentService |
| Clear issue | `ResumeAgent` | AgentService |
| List logs | `ListLogs` | LogService |
| View log | `GetLog` | LogService |
| Check daemon | `GetStatus` | DaemonService |

**Note:** The TUI uses `SubscribeScreen` (pre-rendered ANSI from vt10x), not `SubscribeRawOutput` (raw PTY bytes). Since Bubbletea's Elm architecture requires deterministic rendering via the `View()` method, raw bytes cannot be cleanly integrated — they would need a separate terminal emulator. Instead, the daemon's vt10x terminal emulates the PTY output and sends pre-rendered ANSI SGR text, which the TUI displays in a lipgloss viewport. `SubscribeRawOutput` is used by the CLI's direct-attach mode, where raw bytes can be written to stdout.

### TUI Terminal Panel

The right panel's Chat tab renders live agent output.

**Rendering approach:** Pre-rendered ANSI screen snapshots arrive via `SubscribeScreen`. The daemon's vt10x terminal emulator parses raw PTY output and renders the visible screen as ANSI SGR text. The TUI stores the latest snapshot and displays it in a lipgloss viewport, fitting naturally into Bubbletea's Elm update/view cycle.

| Aspect | Behavior |
|--------|----------|
| **Scrollback** | Viewport supports scrollback via mouse scroll and `PgUp`/`PgDn` when terminal focused |
| **Input mode** | When Chat panel focused, all keystrokes sent to agent via `SendInput` RPC |
| **Global shortcuts** | `Ctrl+q`, `Tab`, `Ctrl+h` intercepted before input reaches agent |
| **Resize** | Right panel size change → `Resize` RPC (debounced 100ms) → daemon resizes PTY → agent receives SIGWINCH |
| **Empty state** | "No agent running. Press `s` on a task to start." |
| **Agent exited** | "Agent stopped." with last output visible in scrollback |
| **Wildfire display** | Shows current phase badge above terminal: `Execute #0001`, `Refine`, `Generate` |

### TUI Task Status Display

| Internal Status | Display Label | Terminal Visual |
|-----------------|---------------|-----------------|
| `draft` | Draft | `[ ]` default style |
| `ready` (no agent) | Ready | `[R]` highlighted |
| `ready` (agent active) | Active | `[●]` animated spinner |
| `done` (success: true) | Done | `[✓]` green |
| `done` (success: false) | Failed | `[✗]` red |

**Task list item format:**
```
[●] #0002 Implement login flow
[R] #0007 Add search feature
[ ] #0001 Setup project structure
[✓] #0003 Create database schema
[✗] #0006 Fix bug in auth
```

Tasks are grouped by status section (Draft, Ready, Done) with section headers showing count.

### TUI Agent Issue Display

Agent issues (auth errors, rate limits) appear as colored banners above the terminal viewport in the right panel.

| Issue Type | Banner Color | Banner Text | Recovery Action |
|------------|-------------|-------------|-----------------|
| `auth_required` | Yellow | `⚠ Authentication required — switch to Chat and run /login` | User switches to terminal, runs `/login` in agent |
| `rate_limited` | Yellow | `⚠ Rate limited — resets at {time}` | Wait for reset, or press `R` to resume (`ResumeAgent` RPC) |
| `input_required` | Yellow | `⚠ Waiting for your approval — answer the prompt in the terminal (Yes / … / No)` | Answer the Claude Code dialog in the terminal; clears when it leaves the screen |
| (cleared) | (none) | Banner removed | Automatic on issue clear |

The agent badge in the header also changes to `⚠ Issue` when an issue is active.

### TUI Definition Editor

The Definition tab displays the project definition text.

| Aspect | Behavior |
|--------|----------|
| **Display** | Read-only `bubbles/viewport` showing definition markdown as plain text |
| **Edit** | Press `e` or `Enter` → launches `$EDITOR` via `tea.ExecProcess` |
| **Suspend/resume** | TUI suspends (Bubbletea gives up terminal), external editor takes over, TUI resumes when editor exits |
| **Save** | On editor exit, TUI reads temp file content, calls `UpdateProject` RPC with new definition |
| **Pattern** | Same approach as existing CLI `definition.go` — external editor for multiline content |

### TUI Secrets Editor

The Secrets tab displays the secrets/instructions.md content.

| Aspect | Behavior |
|--------|----------|
| **Display** | Read-only `bubbles/viewport` showing secrets instructions as plain text |
| **Edit** | Press `e` or `Enter` → launches `$EDITOR` via `tea.ExecProcess` |
| **Storage** | `.watchfire/secrets/instructions.md` — plain Markdown file on disk (not embedded in project.yaml) |
| **Agent injection** | Content appended to system prompt under `## Secrets & Setup Instructions` section |
| **GUI** | Textarea with 1s debounced auto-save, same pattern as Definition tab |

### TUI Settings View

The Settings tab shows an inline form for project configuration.

| Field | Type | Maps To |
|-------|------|---------|
| **Name** | Text input | `project.name` |
| **Color** | Text input (hex) | `project.color` |
| **Auto-merge** | Toggle (on/off) | `project.auto_merge` |
| **Auto-delete branch** | Toggle (on/off) | `project.auto_delete_branch` |

**Navigation:** `j/k` moves between fields. `Enter` or `Space` edits text fields or toggles booleans. Changes saved immediately via `UpdateProject` RPC. Brief "Saved" indicator shown in status bar on success.

### TUI past sessions

Past sessions are the Sessions tab's History group; opening one shows its log in the right panel. (Before v11 this was a right-panel Logs tab with its own list.)

| Aspect | Behavior |
|--------|----------|
| **List** | The History group of the Sessions tab: one row per conversation, newest first — title, when it ended, time, tokens, "resumed N×" |
| **View** | `Enter` on a row → the right panel switches to a `bubbles/viewport` with the session's transcript and takes focus |
| **Back** | `Esc` returns the right panel to the terminal and focus to the list |
| **Loading** | `ListLogs` when the Sessions tab is selected and whenever the number of running sessions changes; `GetLog` when a row is opened |

### TUI Overlays & Modals

Overlays render on top of the main layout and capture all input until dismissed.

**Architecture:** Root model has an `activeOverlay` field. When set, the view function renders the overlay on top, and the update function routes all input to the overlay first.

| Overlay | Trigger | Fields / Content | Dismiss |
|---------|---------|------------------|---------|
| **Help** | `Ctrl+h` | Keybinding reference table | `Esc` or `Ctrl+h` |
| **Add Task** | `a` (task list focused) | Title (text), Prompt (textarea), Criteria (textarea), Status (draft/ready) | `Ctrl+s` saves, `Esc` cancels |
| **Edit Task** | `e` or `Enter` (task list focused) | Same fields as Add, pre-filled | `Ctrl+s` saves, `Esc` cancels |
| **Inbox** | `v` | What waits for the user in every project (`inbox.go`), refreshed every 5 s; the status bar shows how many. `Enter` opens a review or the agent's terminal, `e` marks reviewed, `E` all | `Esc` |
| **Review** | `Enter` in the Inbox, `d` on a done task, `Enter` on waiting work | Checks, app and diff on one page (`review.go`) with a cursor on its lines: `c` comments on a line, `s` sends the request for changes, `e` `r` `m` `u` `x` `f` `o` act on the work. Shows only the diff against a daemon older than v12 | `Esc` (back to the Inbox) |
| **Confirm Delete** | `x` (task list focused) | Inline in status bar: `Delete task #0001? (y/n)` | `y` confirms, `n` or `Esc` cancels |
| **Quit Confirm** | `Ctrl+q` (if agent running) | Inline in status bar: `Agent running. Quit? (y/n)` | `y` quits, `n` or `Esc` cancels |

**Multiline fields** (Prompt, Acceptance Criteria) use `bubbles/textarea`. Submit with `Ctrl+s`, cancel with `Esc`. `Tab` in textarea inserts a tab character (panel switching disabled while overlay active).

### TUI Header & Status Bar

**Header format:**
```
● project-name  Tasks | Definition | Settings    Chat | Logs  ● Working
```

| Element | Description |
|---------|-------------|
| **Project dot** | Circle in project's configured color |
| **Project name** | From `project.yaml` |
| **Left tabs** | Active tab is bold/highlighted, inactive is dimmed |
| **Right tabs** | Same styling as left tabs |
| **Agent badge** | Current agent state (see below) |

**Agent badge states:**

| State | Badge |
|-------|-------|
| No agent | `● Idle` (dim) |
| Agent running (task) | `● Task #0001` (green) |
| Agent running (chat) | `● Chat` (green) |
| Agent running (wildfire) | `● Wildfire` (orange) |
| Agent issue | `⚠ Issue` (yellow) |

**Status bar key hints by context:**

| Context | Key Hints |
|---------|-----------|
| Task list | `Ctrl+q quit  Ctrl+h help  Tab switch  a add  e edit  s start  r ready  d done  x delete` |
| Terminal | `Ctrl+q quit  Ctrl+h help  Tab switch  (input goes to agent)` |
| Definition | `Ctrl+q quit  Ctrl+h help  Tab switch  e edit  (opens $EDITOR)` |
| Settings | `Ctrl+q quit  Ctrl+h help  Tab switch  j/k navigate  Enter edit  Space toggle` |
| Overlay | `Ctrl+s save  Esc cancel` |

### TUI Focus Management

The TUI has two focus zones: left panel and right panel.

| Aspect | Behavior |
|--------|----------|
| **Switch focus** | `Tab` toggles between left and right panel |
| **Visual indicator** | Focused panel has highlighted/bright border, unfocused panel has dimmed border |
| **Mouse click** | Clicking inside a panel focuses it; clicking a tab switches to that tab |
| **Chat focus** | When Chat (right panel) is focused, all input routes to agent via `SendInput` except global shortcuts (`Ctrl+q`, `Tab`, `Ctrl+h`) |
| **Left panel focus** | Single-letter shortcuts (`a`, `e`, `s`, `r`, `t`, `d`, `x`) active only when left panel focused |
| **Tab switching** | `1/2/3/4` switches left panel tabs, `h/l` or `←/→` switches tabs in focused panel |

### TUI Resize Behavior

| Aspect | Behavior |
|--------|----------|
| **Window resize** | `tea.WindowSizeMsg` → recalculate panel dimensions → propagate to all children |
| **Default split** | 40% left / 60% right |
| **Draggable divider** | Mouse drag on divider adjusts split ratio |
| **Minimum terminal size** | 80 columns × 24 rows. Below this, display "Terminal too small" message |
| **Agent resize** | Right panel dimension change → `Resize` RPC (debounced 100ms) → daemon resizes PTY |

### TUI Styling

| Element | Color / Style |
|---------|---------------|
| **Focused border** | Bright white or project color |
| **Unfocused border** | Dim gray |
| **Active tab** | Bold, underlined |
| **Inactive tab** | Dim |
| **Task: draft** | Default foreground |
| **Task: ready** | Cyan/blue |
| **Task: active (agent)** | Green with spinner |
| **Task: done (success)** | Green |
| **Task: done (failed)** | Red |
| **Issue banner** | Yellow background, dark text |
| **Status bar** | Inverted (light text on dark background) |
| **Header** | Bold project name, styled tabs |

**Color approach:** ANSI 256 colors (not true color) for broad terminal compatibility. Use `lipgloss.AdaptiveColor` to provide both light and dark terminal variants for each color.

### TUI Startup Flow

Step-by-step sequence when `watchfire` is invoked with no arguments:

```
1. Cobra detects no subcommand → launches Bubbletea program
2. Init() returns startup commands:
   a. Check/start daemon (read daemon.yaml, verify PID, start if needed)
   b. Connect to daemon via gRPC
3. On DaemonConnectedMsg:
   a. Load project (GetProject RPC)
   b. Load tasks (ListTasks RPC)
   c. Check agent status (GetAgentStatus RPC)
4. On data loaded:
   a. If agent running → subscribe to SubscribeRawOutput + SubscribeAgentIssues
   b. If no agent → auto-start chat session (StartAgent RPC, mode=chat)
5. Render initial view
6. Enter main update/view loop
```

**Auto-reconnect:** If daemon connection drops, TUI shows "Disconnected" in status bar and attempts reconnection every 3 seconds. On reconnect, reloads project/tasks and resubscribes to streams.

### TUI Error States

| Error | Display | Recovery |
|-------|---------|----------|
| **Daemon not running** | "Starting daemon..." progress in center | Auto-start daemon, retry connection |
| **Connection lost** | "⚠ Disconnected" in status bar | Auto-reconnect every 3s |
| **Daemon shut down** | "Daemon shut down. Press any key to exit." | Exit TUI |
| **Agent crashed** | "Agent stopped unexpectedly." in terminal panel | User restarts via `s` |
| **Project not found** | "Not a Watchfire project. Run `watchfire init` first." → exit | User runs `watchfire init` |
| **gRPC error** | Brief error flash in status bar (3s) | Automatic retry for transient errors |
| **Git not found** | "Git is required. Install git and try again." → exit | User installs git |
| **Agent binary missing** | "Claude Code not found. Configure path in settings." → exit | User configures agent path |

### TUI v1 Scope

**Included:**
- Split-view layout (left panel + right panel)
- Task CRUD with full status transitions (draft ↔ ready → done)
- Agent terminal streaming via raw PTY bytes
- Agent start/stop (chat, task, start-all, wildfire modes)
- Wildfire phase display in terminal panel
- Project definition editing via external `$EDITOR`
- Settings form with inline editing
- Help overlay with keybinding reference
- Issue banners (auth required, rate limited) with recovery actions
- Mouse support (click, scroll, drag divider)
- Keyboard navigation (vim-style + arrows)
- Context-sensitive status bar with key hints
- Connection status with auto-reconnect
- Log list and log viewer

**Excluded (future):**
- Inline definition editor (always uses `$EDITOR` in v1)
- Trash tab (soft-deleted tasks managed via CLI commands)
- Branch management tab
- Log deletion from TUI
- Task search/filter
- Multi-project switching
- Theme customization
- Notifications
- Split terminal (multiple agents visible)

### Task Work Order

When multiple tasks are in `ready` status, agent picks next by:
1. Sort by `position` (ascending)
2. If equal, sort by `task_number` (ascending)
3. Pick first

New tasks are appended to the bottom of the queue (`position = max(position)+1`). Manual reorder via `ReorderTasks` rewrites positions densely 1..N.

### Wildfire Mode

Three-phase autonomous loop. Each phase is a separate agent process. The daemon manages transitions.

| Phase | Working Dir | Completion Signal | Description |
|-------|-------------|-------------------|-------------|
| **Execute** | Worktree | Task YAML `status: done` | Work on ready tasks (same as task mode). One agent per task. |
| **Refine** | Project root | `.watchfire/refine_done.yaml` | Analyze codebase, improve a draft task's prompt/criteria, set status: ready. |
| **Generate** | Project root | `.watchfire/generate_done.yaml` | Analyze project, create new tasks if meaningful work remains. |

**State machine:**
```
Execute (ready tasks) → Refine (draft tasks) → Generate (no tasks left)
         ↑                      ↑                         |
         └──────────────────────┘─────────────────────────┘
                                                (if new tasks created → loop)
                                                (if no new tasks → chat mode)
```

| Aspect | Behavior |
|--------|----------|
| **Entry** | `watchfire wildfire` |
| **Phase selection** | Daemon picks phase based on available tasks: ready → execute, draft → refine, none → generate |
| **Phase completion** | Agent creates signal file → daemon detects, deletes file, stops agent → next phase |
| **Stop conditions** | Generate phase creates no new tasks → transitions to chat mode, OR Ctrl+C |
| **Autonomy** | Fully autonomous, no human approval between cycles |

---

## GUI (Electron)

### Overview

The GUI is a multi-window, multi-project client built with Electron, connected to the daemon via gRPC-Web. v8 "Inferno" replaced the single-window-with-sidebar-navigation model with **independent OS windows**: a persistent **home window** (dashboard / mission control) anchors the set, and each project opens in its **own per-project window** that can live on a separate monitor. An optional always-on-top **mini-monitor** gives an ambient fleet view. A main-process **window registry** tracks every window, and PTY output, lifecycle events, and notification/focus clicks are all routed per-window.

### Multi-Window Model

#### Window registry (main process)

`gui/src/main/windows.ts` holds the registry, keyed by Electron `BrowserWindow.id`:

```ts
interface WfWindow { win: BrowserWindow; kind: 'home' | 'project' | 'monitor'; projectId?: string }
const windows = new Map<number, WfWindow>()
```

- `kind: 'home'` — dashboard / mission-control singleton.
- `kind: 'project'` — one window per project (carries `projectId`).
- `kind: 'monitor'` — always-on-top mini-monitor singleton.

A module-level `lastFocusedId` tracks the most-recently-focused window (via a `win.on('focus')` listener) for tray/notification fallback routing. Accessors: `getProjectWindow(projectId)`, `getHomeWindow()`, `getMonitorWindow()`, `allWindows()`, `getOpenProjectWindowIds()`.

#### Window creation

| Function | Behavior |
|----------|----------|
| `createHomeWindow()` | Dashboard / mission control. Singleton — focuses the existing window if open. Restores bounds via `loadWindowState('home')` (default 1280×800). Renderer loaded with no query (home scope). |
| `createProjectWindow(projectId)` | One window per project — focuses the existing one if already open. Title = project name (from `projects.yaml`, fallback `Watchfire`). Renderer loaded with `?project=<id>` so it boots straight into the project (no dashboard flash). Records the project in `openProjects[]` for session restore; removed on close. |
| `createMonitorWindow()` | Always-on-top mini-monitor singleton. Sets `alwaysOnTop: true` + `setVisibleOnAllWorkspaces(true, { visibleOnFullScreen: true })`; small (default 320×460, min 240×200). Renderer loaded with `?monitor=1`. Excluded from the window-cycle shortcut. |

`restoreOpenProjectWindows()` runs at startup to reopen the project windows that were open at last quit, validating each id against `projects.yaml` (stale ids skipped, so deleted projects aren't resurrected).

#### Per-window PTY routing

The integrated terminal's PTYs run in the Electron main process (`gui/src/main/pty-manager.ts`, node-pty) — not the daemon. Each session is keyed to the window that created it:

```ts
interface PtySession { pty: IPty; id: string; windowId: number }
const sessions = new Map<string, PtySession>()   // keyed by session UUID
```

- `pty-create` resolves the originating window via `BrowserWindow.fromWebContents(ev.sender)`; output (`pty-output` / `pty-exit`) is sent back **only** to that window's `webContents`.
- On window close, `destroyForWindow(windowId)` kills only that window's sessions; other windows' terminals persist. `window-all-closed` / `before-quit` tear down everything.

#### Window state & session restore

`gui/src/main/window-state.ts` persists geometry to `~/.watchfire/window-state.json`:

```ts
interface WindowStateFile {
  home?: WindowBounds                      // singleton dashboard
  monitor?: WindowBounds                   // singleton mini-monitor
  projects?: Record<string, WindowBounds>  // keyed by projectId
  openProjects?: string[]                  // reopened on relaunch
}
```

- Saves are debounced (500ms) on resize/move/close.
- `isOnVisibleDisplay(bounds)` discards off-screen bounds (e.g. an unplugged monitor) so a window never restores out of view.
- The pre-v8 flat `{x, y, width, height}` shape (single home window) is migrated to `{ home: bounds }` on read.

#### Single-instance lock

`app.requestSingleInstanceLock()` (`gui/src/main/index.ts`) ensures a single GUI process. A second launch quits immediately; the running instance receives `second-instance` and opens/focuses the home window. (Two GUI processes would each run a daemon watcher and double-merge worktrees.)

#### IPC fan-out & routing

| Event | Routing |
|-------|---------|
| `daemon-ready`, `daemon-shutdown`, the four `update-*` events, `project-windows-changed` | `broadcast(...)` in `windows.ts` — sent to every window in the registry |
| Notification click (TASK_FAILED, RUN_COMPLETE) | Open/focus the project's **own** window via `createProjectWindow(projectId)`, then send `notifications:click` (deferred to `did-finish-load` if the window is still loading) |
| Notification click (WEEKLY_DIGEST) | Surface the home window (global event) |
| Tray focus event (`DaemonService.SubscribeFocusEvents`) | Project events → `focusProjectWindow(projectId, target, taskNumber)` (open/focus, route to tab/task); global/digest → home window |

**Single-notifier election (decision D1).** With N windows subscribed to the daemon's notification stream, only the **home window** plays the sound and fires the OS toast — guarded by `isHomeWindow()` in both the notifications store's `start()` and `App.tsx`. The home window is likewise the sole subscriber to the tray focus stream (`startFocus()` gated on `isHomeWindow()`), so a single event never fans out into N toasts or N focus attempts. Project and monitor windows skip these streams entirely.

#### Renderer boot-scoping

`gui/src/renderer/src/lib/window-scope.ts` derives the scope from the URL the main process set when creating the window:

```ts
type WindowScope = { kind: 'home' } | { kind: 'project'; projectId: string } | { kind: 'monitor' }
```

`?monitor=1` → monitor, `?project=<id>` → project, no query → home. The app-store reads this **once** at boot (`windowScope`), so a project window pre-selects its project and renders `ProjectView` full-bleed — no sidebar project list, no dashboard flash. `isHomeWindow()` / `isMonitorWindow()` gate window-specific behaviour (e.g. the single-notifier election).

### Views

#### Home Window

A sidebar (Go to…, four pages, the project list, Settings). The app opens on Home. Each page answers one question about all projects:

- **Home** (`views/Home/`) — how things are going. A line with what waits, what is at work and what was done today; the main numbers (sessions, lines, tokens, time) over a chosen period with the calendar grid of sessions per day; and **Projects** (`Dashboard/ProjectsSection.tsx`), rows or cards with status dot, task counts, current task, live PTY preview, timers, wildfire phase, sorted by activity, with filters. The period also applies to what each project row says it shipped. A modifier-click opens the project's window.
- **Inbox** (`views/Inbox/`) — what asks for attention: *Needs you*, *To review*, and *Next*, the next useful step for each project (run its ready tasks, write one, set up checks). An agent's question opens its session. A result opens beside the whole list (`InboxView.tsx`): *Needs you*, *To review* and *Earlier* on the left, the review on the right. Escape, or Inbox in the sidebar, leads back. `j`/`k` move, `e` marks reviewed. The badge counts what needs the user, or else what is to review.
- **Sessions** (`views/Sessions/SessionsPage.tsx`) — every running agent, plain chats included: project, task, agent, branch, whose turn it is, for how long, and the end of its live screen (`SubscribeScreen`, one shared stream per agent in `stores/agent-preview-store.ts`). Those that need the user come first. A click opens the session.
- **Insights** (`views/Insights/InsightsPage.tsx`) — everything Home shows of the numbers, plus weekly, monthly and "vs lines" bars, commits, and tables of all projects and agents, with export. Both pages render `Dashboard/InsightsRollupCard.tsx` and share the chosen period.

After an absence a line on Home or the Inbox says what happened meanwhile. `stores/inbox-store.ts` feeds every needs-attention mark in the app (`useAttention`). The Review tab of a project uses the same list and result, with an overview of that project (`InboxHome.tsx`). Without projects Home is the first-run page.

**Review** (`components/review/`): `ReviewScreen` is the same in the Inbox and in a project's Review tab. The diff is highlighted (`lib/highlight.ts`) and goes side by side when there is room; a line number opens a comment on that line. Unsent comments are kept per task (`stores/review-draft-store.ts`).

**Go to…** (Cmd+K, `components/CommandPalette.tsx`) finds pages, projects, tasks and actions in any window. Dialogs trap focus and give it back (`hooks/useDialog.ts`).

#### Add Project Wizard (2 steps)

**1 — Project:** folder (the picker opens by itself), name, agent, and "I share this repository with others" (`init --work-repo`). A folder that already has `.watchfire/` is added at once, with the settings it has.

**2 — Sandbox:** on or off, preselected from the global setting.

Merge and delete-branch come from the settings for new projects. The definition is written later, by hand or by an agent, from *Get started*.

#### Project View (per-project window)

Each project window is one project's cockpit: four tabs, each full-width (`lib/project-nav.ts`), with pages inside a tab on its right.

| Tab | Pages |
|-----|-------|
| **Work** | Where a project opens: the agents at work, the queue, ended sessions and the selected terminal — see below. The badge counts sessions, amber when one needs the user |
| **Review** | **Results** — this project's part of the Inbox plus what was reviewed earlier, with the Review screen. **Insights** — sessions, lines, tokens, time, a calendar grid, per-agent numbers, export |
| **Plan** | **Tasks** — by status, search, quick add, issue import; a done task opens its review. **Definition** — markdown editor. A project without work shows *Get started* (`GetStarted.tsx`) above them |
| **Settings** | **General** — name, color, agent, sandbox, parallel tasks, mute, remove. **Checks** — checks, reviewer, run command. **Finished work** — what happens to it (one choice, stored as `finish_action` and `auto_merge`), pull requests, branches and worktrees. **Secrets**, **Worktrees** (every worktree Watchfire made: merge, remove, prune), **Trash** |

Cmd+, opens Settings. The rows and groups of both settings areas are `components/ui/SettingsGroup.tsx`. Focus requests from notifications, the tray and other windows name a target (`review`, `task`, `tasks`, `new-task`, `definition`, `insights`, `settings`, `checks`, `main`) that `pageForTarget` turns into a page.

**Work tab** (`views/ProjectView/SessionsTab/`). A session is an agent at work in the project. There are two types:

| Type | What it is | How it starts |
|------|------------|---------------|
| **Interactive** | The user chats with it: the project's chat (the primary agent in `chat` mode, auto-started as before), and sessions started by hand | "New session" — the user picks **where it works**: a *new worktree* (own branch, finished with a finish action) or the *main checkout* (the project folder itself; nothing to finish) |
| **Automated** | It runs by itself: wildfire, Run All lanes, single task runs, Generate / Plan. Once ended, its work is in Review | The "Automate" cluster in the tab's toolbar (Wildfire first, confirm-gated), or Run on a task |

Layout: a toolbar that starts either type; on the left the session list (`SessionsList.tsx`, resizable, width in `wf-sessions-list-width`), grouped Interactive / Automated, each row showing state, title, workspace (main checkout or branch), agent and slot, with Stop / Resume / Finish…; on the right the terminal of the selected session (`SessionTerminal.tsx`) with its finish bar and issue banner. The grouping uses `Session.interactive` and `Session.workspace` from the daemon (`lib/sessions.ts:groupSessions`).

**Bottom panel (footer bar, expands upward):**

- **Integrated terminal** — Always-visible footer bar at the bottom of the project view. Clicking it or pressing Cmd+` spawns a shell session via node-pty (runs in the Electron main process, not the daemon). Supports up to 5 tabbed sessions per project with resizable panel height. Per-window PTY routing (above) keys each session to its window. Sessions persist across panel collapse and are cleaned up when the user closes the tab (X button) or closes the window.

#### Wildfire (GUI)

Autonomous wildfire mode (Execute → Refine → Generate) runs in the GUI (v8 Inferno — parity with the TUI/daemon). It reuses the existing gRPC surface — `StartAgent` with `mode = "wildfire"` and the `AgentStatus.wildfire_phase` field (`"execute" | "refine" | "generate" | ""`) — so no new RPC was needed.

- **`views/ProjectView/WildfireControl.tsx`** — a start control in the Work tab toolbar, a **confirm-before-start modal** ("Start Wildfire?" — autonomous, runs unattended, spends tokens continuously), a live phase indicator, the current task number, and a stop control.
- **`components/WildfirePhaseBadge.tsx`** — an Execute → Refine → Generate stepper (a flame icon pulses on the active phase), plus a `compact` single-line variant ("Wildfire · Execute" / "Idle") for space-constrained surfaces.
- **Mission control:** the home window's project cards (`Dashboard/ProjectCard.tsx`) and rows (`Dashboard/ProjectRow.tsx`) render the compact badge, so you can see which projects are looping and where.

#### Rich Markdown Editor

`components/ui/MarkdownEditor.tsx` is the standard editing surface for all markdown / long-text fields (closes issue #22). It is built on **CodeMirror 6** (`@codemirror/lang-markdown`) and is **source + preview, not WYSIWYG** — deliberately, so exact markdown/whitespace round-trips cleanly into the daemon-written YAML block scalars (`prompt`, `acceptance_criteria`, project `definition`). It offers three view modes (edit / split / preview), a formatting toolbar (bold, italic, inline code, link, heading, bullet list), and `Cmd/Ctrl+B` / `Cmd/Ctrl+I` shortcuts. Surfaces: the project definition (`DefinitionTab.tsx`), the Add Project wizard's definition step (`AddProject/StepDefinition.tsx`), and the task modal's `prompt` + `acceptance_criteria` fields (`TasksTab/TaskModal.tsx`). Each swap preserves the surface's existing save semantics (DefinitionTab's debounced autosave, the wizard's value plumbing + Skip path, the modal's create/update flow); short fields like the task title stay plain inputs.

#### Mini Monitor (v8 Inferno — stretch)

An always-on-top, floating mini-window that gives a glanceable, ambient view of the whole fleet without keeping the full dashboard in front. Opened from the **Window → Mini Monitor** menu item (Cmd/Ctrl+Shift+M) or the sidebar's "Mini Monitor" button, and persisted/restored by geometry like the other windows.

- **Window**: created by `createMonitorWindow()` in `gui/src/main/windows.ts` as a separate registry entry of `kind: 'monitor'` (singleton). It bypasses the 900×600 `baseWindowOptions` floor (default 320×460, min 240×200), sets `alwaysOnTop: true`, and `setVisibleOnAllWorkspaces(true, { visibleOnFullScreen: true })` so it floats above other apps and over fullscreen spaces. It is excluded from the Cmd+Shift+]/[ window-cycle. Bounds are saved under the `monitor` key in `window-state.json`.
- **Scope**: the renderer boots with `?monitor=1`; `lib/window-scope.ts` resolves this to `{ kind: 'monitor' }` (`isMonitorWindow()`). `App.tsx` renders only `views/MiniMonitor/MiniMonitor.tsx` for this scope — no sidebar, header, or reconnect overlays. Like project windows (and unlike the home window), it does **not** subscribe to the daemon notification/focus streams, so it never adds a duplicate OS toast (D1).
- **Content**: one compact row per project (activity-sorted via `sortProjectsByActivity`): a status dot that pulses when the agent is working, the name, and a one-line status — what the agent is doing, a red needs-attention flag (from the Inbox), or the ready/idle task counts. Clicking a row opens (or focuses) that project's own window. It owns its own light poll of the project list + agent statuses while open.

#### Global Settings

| Section | Content |
|---------|---------|
| **General** | Theme, terminal shell, updates, version |
| **Agents** | Agent for new projects, sandbox, program paths |
| **New projects** | Merge finished work, delete branches once merged |
| **Notifications** | What to notify about, weekly digest, sounds, quiet hours |
| **Integrations** | Telegram, GitHub, Slack, Discord and webhooks (outgoing), and commands coming in from Slack, Discord and GitHub |
| **MCP server** | Install Watchfire in other coding agents |

The search finds single settings (`searchIndex.ts`); a test checks that every entry leads to a row. `#names` from before v12 still open the right page.

#### Files in terminals (v12)

Files dropped on a terminal, and images pasted into it, are inserted as a paste of their escaped path (`lib/terminal-files.ts`) — the way agents recognise an image. For an agent's terminal, an image from outside the project is first copied to `~/.watchfire/dropped/` (`gui/src/main/dropped-files.ts`; removed after a week), because a sandboxed agent cannot read the Desktop and the file behind a dragged screenshot soon disappears. The TUI does the same with the paste its terminal sends for a drop (`internal/tui/paste.go`), and forwards every paste with its bracketed-paste marks.

### Task Status Display

| Internal Status | Display Label | Visual |
|-----------------|---------------|--------|
| `draft` | Todo | Default style |
| `ready` | In Development | Highlighted |
| `ready` + agent active | In Development | Animated indicator (pulsing/spinner) |
| `done` (success: true) | Done | Green indicator |
| `done` (success: false) | Failed | Red indicator |

### Scope

**Included:**
- Multi-window model: home window (dashboard / mission control) + independent per-project windows + optional mini-monitor (window registry, per-window PTY routing, `window-state.json` + session restore, single-instance lock)
- Home window: Home, Inbox, Sessions and Insights pages + tray click-through
- Add Project wizard
- Chat-primary Project View (Chat/Branches/Logs left; Tasks/Definition/Insights/Secrets/Trash/Settings right; integrated terminal footer)
- Wildfire mode in the GUI (control + confirm modal + Execute/Refine/Generate phase indicator)
- Rich markdown editor (`MarkdownEditor`) across definition, wizard, and task fields
- Per-project + global Insights (task throughput + code-output) with CSV/Markdown export
- OS notifications + sounds (single-notifier election) + system tray sections
- Global Settings (Defaults, Appearance, Claude CLI, Updates)

**Excluded (future):**
- Generate Tasks / Auto-fill Definitions buttons in the GUI (available via TUI/CLI)
- Branch mode toggle (always "new branch per task")

---

## MCP Server (`watchfire mcp`) — v9.0 Firestorm

### Overview

The MCP server turns Watchfire into a **factory for other coding agents**. Any MCP client — Claude Code, Codex, Gemini CLI, opencode, Copilot CLI, or a custom agent — can connect to Watchfire and delegate work: file tasks, launch sandboxed agent runs, await completion, and inspect the resulting diff. The outer agent plans and reviews; Watchfire manufactures the code.

It is the **fourth thin client**. It contains no orchestration logic of its own: every tool call is a translation to an existing daemon gRPC RPC, exactly like the TUI and GUI. The daemon remains the single brain (worktrees, sandboxing, merging, chaining, notifications all keep working unchanged — a task created over MCP is indistinguishable from one created in the TUI).

```
MCP client (Claude Code / Codex / …)
   │  stdio (JSON-RPC, MCP)
   ▼
watchfire mcp serve            ← thin translation layer, no state
   │  gRPC (localhost)
   ▼
watchfired                     ← all orchestration
```

### Transport & Lifecycle

- **Transport**: stdio only in v9.0. The MCP client spawns `watchfire mcp serve` as a subprocess; the server auto-starts the daemon if needed (same path as the CLI) and connects via `config.LoadDaemonInfo()`.
- **SDK**: official `github.com/modelcontextprotocol/go-sdk` (v1.6.1).
- **Shutdown**: the MCP spec shuts a stdio server down by closing its stdin. `Serve` wraps the transport so it can tell a clean end-of-input (or a cancelled context from SIGINT/SIGTERM) from a real fault, and exits **0** in that case — the SDK reports the same condition as a session error, and a nonzero exit would make clients log every normal shutdown as a crash. `mcp serve` also sets `SilenceUsage` so a genuine startup failure is not buried under a flag dump.
- **Scoping**: tools take an optional `project` argument (project id or name). When `watchfire mcp serve` is started inside a registered project directory, that project is the default and `project` may be omitted — mirroring the CLI's project resolution (cwd walk-up + auto-register). A single server instance can address **all** registered projects.
- **Concurrency**: the server is stateless; concurrent tool calls are safe because the daemon already serializes per-project agent operations.

### Tool Catalog

Tool names are unprefixed (clients namespace by server name). Kept deliberately small: **25 tools** in six documented groups.

The Telegram group (v10.1 Torch) is the exception to "every tool is a thin translation of one RPC": `telegram_status` and `telegram_configure` each compose two RPCs, because the pairing status and the integration document are separate reads and Save needs the current document to avoid resetting unspecified fields. No proto change was needed — every Telegram RPC already existed for the CLI and the settings UIs.

The "Group" column below is the documented grouping. It is *not* always the registry group in code: `--read-only` filtering keys off a per-tool registry group, and the three pure reads that live in write-heavy documented groups (`get_agent_status`, `list_tasks`, `get_task`) carry the `inspect` registry group so a read-only server keeps them. Each tool declares its own `readOnly` flag in `toolSpec`, and a test asserts the flag and the registry group can never disagree.

| Group | Tool | Backing RPC | Notes |
|-------|------|-------------|-------|
| Project | `list_projects` | `ProjectService.ListProjects` + `AgentService.GetAgentStatus` | Status summary per project (agent running, mode, current task) |
| Project | `get_project` | `ProjectService.GetProject` + `GetGitInfo` + `TaskService.ListTasks` | Definition, default agent, branch, task counts |
| Task | `create_task` | `TaskService.CreateTask` | `title`, `prompt`, `acceptance_criteria?`, `status` (`draft`\|`ready`, default `draft`), `agent?` override, `position?`. Validated daemon write path — never authors YAML directly. Does **not** start anything |
| Task | `list_tasks` | `TaskService.ListTasks` | Optional `include_deleted`. Read-only ⇒ served under `--read-only` |
| Task | `get_task` | `TaskService.GetTask` | Full task incl. `status` / `success` / `failure_reason`. Read-only ⇒ served under `--read-only` |
| Task | `update_task` | `TaskService.UpdateTask` | Edit fields, flip `draft`⇄`ready` (`done` is the executing agent's to write) |
| Task | `delete_task` | `TaskService.DeleteTask` | Soft delete (trash); restorable from TUI/GUI |
| Run | `run_task` | `AgentService.StartAgent` (`mode=task`) | Pre-checks `GetAgentStatus` and refuses if an agent is running — the daemon's `StartAgent` would otherwise *replace* it |
| Run | `run_all` | `AgentService.StartAgent` (`mode=start-all`) | Run all ready tasks in sequence; same refusal pre-check |
| Run | `start_wildfire` | `AgentService.StartAgent` (`mode=wildfire`) | Autonomous three-phase loop; same refusal pre-check |
| Run | `stop_agent` | `AgentService.GetAgentStatus` + `StopAgent` | No-op (`stopped: false`) when nothing is running, not an error |
| Run | `get_agent_status` | `AgentService.GetAgentStatus` | Mode, task, wildfire phase, blocking issue if any. Read-only ⇒ served under `--read-only` |
| Session | `list_sessions` | `SessionService.ListSessions` | Every session of a project with its `type` (`interactive` \| `automated`), `workspace` (`main` \| `worktree`), state, slot, task, branch; `main_agent: true` marks the primary agent. Read-only ⇒ served under `--read-only` |
| Session | `start_session` | `SessionService.StartSession` | `prompt` (required — nobody types into it), `workspace` (`worktree` default \| `main`), `title?`, `agent?`, `base_ref?` (branch the new worktree starts from). Starts an interactive session NEXT TO the running agent: no refusal pre-check, nothing replaced, and no merge when it ends |
| Session | `stop_session` | `SessionService.ListSessions` + `StopSession` | By `session_id`. No-op (`stopped: false`) when it is not running; never stops the main agent (that is `stop_agent`) |
| Run | `wait_for_task` | polls `TaskService.GetTask` + `GetAgentStatus` | Blocking with `timeout_seconds` (default 300, max 600). Returns terminal task state, or current state + `timed_out: true`. Clients re-call to keep waiting — this is the factory loop's synchronization point |
| Inspect | `get_task_diff` | `InsightsService.GetTaskDiff` | `FileDiffSet` rendered as unified diff text, honoring the daemon's truncation cap |
| Inspect | `get_agent_screen` | `AgentService.GetScrollback` | Tail of the live agent terminal (plain text, ANSI stripped) — lets the outer agent peek at a stuck run |
| Inspect | `get_insights` | `InsightsService.GetProjectInsights` / `GetGlobalInsights` | Sessions run, tokens spent, code-output and task summary; `scope` = `project` (default) \| `global` |
| Inspect | `list_logs` | `LogService.ListLogs` | Past session transcripts (metadata) |
| Inspect | `get_log` | `LogService.GetLog` | One transcript, tail-capped at 64 KiB |
| Telegram | `telegram_status` | `IntegrationsService.GetTelegramPairingStatus` + `ListIntegrations` | Bridge running, enabled, token stored, bot username, pairing state, paired chats — plus a `next_step` naming the one action that unblocks setup. Read-only ⇒ served under `--read-only` |
| Telegram | `telegram_configure` | `IntegrationsService.ListIntegrations` + `SaveIntegration` | Flip `enabled`, optionally store the `bot_token`. Reads current state first because Save replaces the whole document; an omitted token keeps the stored one. Refuses to enable with no token anywhere |
| Telegram | `telegram_pair` | `IntegrationsService.BeginTelegramPairing` | Mints the one-time code + deep link and returns immediately — pairing is observed by polling `telegram_status`, not by blocking |
| Telegram | `telegram_unpair` | `IntegrationsService.RevokeTelegramChat` | Removes one `chat_id` from the allowlist. The only surface that exposes revocation — the CLI has no `unpair` |

**Descriptions are part of the contract.** The catalog is the only thing an outer model reads before choosing a call, so every tool carries a paragraph stating consequences (not just capability), a `title`, and MCP `annotations` (`readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint: false` — the tools' world is this machine). `internal/mcpserver/catalog_test.go` asserts these properties over the real `tools/list` payload: argument naming is uniform (`project`, `task_number`, `log_id`), the schema constraints are published (enums, defaults, min/max), and the specific sentences an outer agent needs are present.

### The Factory Loop

The canonical outer-agent workflow the tool surface is designed around:

1. `create_task` — files the work; **creating a task never starts it**
2. `run_task` — starts a sandboxed agent on it in an isolated worktree
3. `wait_for_task` — blocks until the daemon's reactive lifecycle finishes (agent writes `status: done` → watcher → stop → merge/auto-PR → cleanup); on `timed_out: true` the client simply calls again
4. `get_task` — check `success` / `failure_reason` (`done` ≠ succeeded)
5. `get_task_diff` — review what was merged
6. Iterate: file follow-up tasks or fix-ups

`status: ready` only *queues* a task: it makes the task eligible for `run_all` and for an in-flight `run_all`/`wildfire` chain to pick up. Nothing in the daemon starts an agent in response to a task becoming ready (`Project.AutoStartTasks` is persisted and exposed in the settings UIs but is not read by any daemon codepath), so the tool descriptions must not promise otherwise.

Escape hatches: `get_agent_screen` to diagnose a stuck agent, `stop_agent` to abort, `update_task`/`delete_task` to reshape the queue.

### Error Contract

Tool errors are read by a model, not by a human tailing a log, so they name the problem *and* the way out. `internal/mcpserver/errors.go` centralises this:

- Daemon RPC failures go through `rpcErr`, which strips the gRPC envelope (`rpc error: code = … desc = …`) and passes the daemon's own specific message through.
- `Unavailable` / `DeadlineExceeded` / `Canceled` are reported as *the daemon is not reachable* — a different failure from a bad argument, with `watchfire daemon start` as the fix.
- A daemon that cannot be started or reached during handshake fails through `startupErr`, which explains that the MCP server is a thin client needing a local `watchfired`.
- Argument errors enumerate the valid values: unknown project → the registered projects, unknown agent backend → the registered backends, busy project → the running mode and task number plus `stop_agent` / `wait_for_task`.

### Safety & Limits

- **Local-only, by construction**: the MCP server **never opens a listening socket**. Its only transport is stdio, spawned as a subprocess by an MCP client running on the same host as the daemon. It runs as the invoking user and talks to the localhost daemon over the same token-authenticated channel as the CLI. Nothing in v9.0 makes Watchfire reachable from outside the host machine. This is enforced, not just asserted: `local_only_test.go` parses the package's own source (plus `cmd/watchfire/mcp.go`) and fails on any `net.Listen*` / `http.ListenAndServe` / `grpc.NewServer` call or any HTTP/SSE MCP transport, and pins that `Serve` wires the transport to `os.Stdin`/`os.Stdout`; the e2e test checks the same property from outside by `lsof`-ing the live server process for listening or non-loopback sockets.
- **`--read-only` flag**: `watchfire mcp serve --read-only` registers only the observation tools — 10 of the 18: `list_projects`, `get_project`, `list_tasks`, `get_task`, `get_agent_status`, `get_task_diff`, `get_agent_screen`, `get_insights`, `list_logs`, `get_log`. Filtering happens at *registration* time, so the eight write/run tools are absent from `tools/list` and unknown when called by name, not merely refused. An observation-only deployment for dashboards or less-trusted callers.
- **Recursion**: a Watchfire-managed agent could itself call the Watchfire MCP server (the sandbox permits local exec + network). This is permitted but not the designed pattern; the designed pattern is outer agent → Watchfire. Documentation warns about unbounded task-spawning loops.
- **Destructive scope**: no tool deletes projects, edits settings/integrations, empties trash, or touches secrets. That surface stays in the human-facing clients.

### Client Onboarding

Setup follows one UX rule everywhere: **pick one of the most-used harnesses and Watchfire does the whole process for you, or pick Custom and get the generic snippet to paste into any MCP client.**

The installer logic lives in `internal/mcpserver/install/` as pure, dependency-light config writers (detect client → parse existing config → merge `watchfire` entry → write back). It is shared by every surface:

| Surface | Mechanism |
|---------|-----------|
| **CLI** | `watchfire mcp install [client]` — direct; no-arg shows an interactive picker (five clients + Custom) |
| **Daemon** | `SettingsService.GetMcpClientStatus` (per-client: detected? configured? config path) + `SettingsService.InstallMcpClient` — the daemon runs as the same user, so it can write the same config files. This is the **only proto/daemon change in Firestorm** |
| **TUI** | Settings view → "MCP" section: client list with detected/configured badges, Enter to install, Custom shows the copyable snippet |
| **GUI** | Global Settings → "MCP" panel: same list with one-click Install buttons + copy-snippet for Custom, via gRPC-Web |

Per-client mechanisms:

| Client | Mechanism |
|--------|-----------|
| `claude-code` | `claude mcp add watchfire -- watchfire mcp serve` (user scope) |
| `codex` | `~/.codex/config.toml` `[mcp_servers.watchfire]` entry |
| `gemini` | `~/.gemini/settings.json` `mcpServers` entry |
| `opencode` | opencode config `mcp` entry |
| `copilot` | Copilot CLI MCP config entry |
| _custom_ | Show/print the standard `{"command": "watchfire", "args": ["mcp", "serve"]}` JSON block for any other MCP client (`--print` in the CLI) |

Each installer is best-effort and idempotent: if the client CLI/config is absent or unparseable, surface the manual snippet instead of failing or clobbering the file.

### Package Layout

```
cmd/watchfire/mcp.go            # cobra: watchfire mcp serve|install
internal/mcpserver/
├── server.go                   # SDK wiring, toolSpec registry, --read-only filtering, stdio transport
├── errors.go                   # rpcErr / startupErr / isCleanShutdown — the tool error contract
├── conn.go                     # daemon ensure+connect (reuses/exports internal/cli helpers)
├── resolve.go                  # project argument → project_id resolution (id, name, cwd default)
├── tools_project.go
├── tools_task.go
├── tools_run.go                # incl. wait_for_task polling
├── tools_inspect.go            # diff/scrollback/insights/logs rendering
├── catalog_test.go             # tools/list audit: naming, consequences, annotations, schemas
├── local_only_test.go          # source guard: no listener, no HTTP/SSE transport
├── e2e_test.go                 # //go:build mcpe2e — real binary + real daemon (make test-mcp-e2e)
└── install/                    # per-client config writers — shared by cmd/watchfire (CLI) AND the daemon's SettingsService
```

`internal/mcpserver` imports the generated proto client + `internal/config` only — no daemon-internal packages. The exception is `internal/mcpserver/install/`, which is deliberately standalone (stdlib + config parsing only) so the daemon can import it without pulling in the MCP runtime.

### Testing

| Layer | Where | Runs in |
|-------|-------|---------|
| Handler unit tests | `tools_*_test.go` — handlers against fake gRPC clients | `make test` |
| Catalog audit | `catalog_test.go` — registers the real tools over an in-memory transport and asserts the `tools/list` payload | `make test` |
| Local-only guard | `local_only_test.go` — AST + source scan of the serve path | `make test` |
| End-to-end | `e2e_test.go` — spawns the real `watchfire mcp serve` against a real `watchfired` under an isolated `HOME`, speaks MCP over stdio: initialize → tools/list → list_projects → create_task(draft) → update_task(ready) → get_task → delete_task, plus the actionable-error, `--read-only`, no-listening-socket and onboarding-consistency checks | `make test-mcp-e2e` |

The e2e test sits behind the `mcpe2e` build tag (so `make test` never compiles it) and skips itself when the binaries are absent. It **never starts a coding agent**: the run tools are exercised only through refusal paths that fail before a process is created, and it asserts that flipping a task to `ready` starts nothing.

### Scope

**Included (v9.0):** stdio server (local-only — no listening socket), the 18-tool catalog above, `--read-only`, client onboarding from all four surfaces (CLI `mcp install`, daemon RPCs, TUI Settings section, GUI Settings panel) for the five known harnesses + Custom snippet, and the test layers above (catalog audit, local-only guard, end-to-end factory loop).

**Excluded (future):**
- Streamable HTTP transport + auth (would build on the Echo inbound server infrastructure)
- MCP resources (task files, logs, digests as subscribable resources) & prompts
- MCP-driven project creation/registration (`watchfire init` remains interactive)
- Sampling / elicitation (server-initiated requests to the client)

---

## Telegram Bridge (`internal/daemon/telegram/`) — v10.0 Torch

### Overview

The Telegram bridge lets a user supervise Watchfire from their phone: pick a project from chat, see status, get pushed events, watch the agent conversation live, and reply into a running session — without disturbing whatever the TUI/GUI is doing. It is daemon-internal (not a separate client binary): a long-polling goroutine inside `watchfired`, started beside the Discord registrar and the Echo inbound server.

Command routing reuses the transport-agnostic inbound router from v4/v5: `echo.Route(...)` plus the production `echo.CommandContext` callbacks (`internal/daemon/server/command_context.go`, built in v10 task 0133 and shared by Slack, Discord, and Telegram — one implementation, three transports).

### Local-only by long polling

Every other inbound provider (GitHub/Slack/Discord/GitLab/Bitbucket) requires a **public HTTPS endpoint** — a real obstacle for a local-first daemon on a laptop. Telegram's Bot API supports **long polling** (`getUpdates`): the daemon dials out; no listener, no tunnel, no port forward. This is the same local-only posture as the v9 MCP stdio decision. The bridge therefore does **not** go through the Echo HTTP server at all — it is an outbound-dialing goroutine like the Discord Gateway.

The bridge is **fully inert unless configured**: `startTelegramBridge()` (`internal/daemon/server/server.go`) is a no-op unless Telegram is `enabled` in `~/.watchfire/integrations.yaml` AND the bot token resolves from the keyring — an unconfigured install starts no goroutine and dials nothing. `SaveIntegration`/`DeleteIntegration` restart the bridge against the fresh config, mirroring `restartEchoServer`/`restartDiscordRegistrar`.

### Components

```
internal/daemon/telegrambot/        # Thin Bot API client (stdlib HTTP only, like slackbot/discordbot)
    client.go                       # getUpdates (long-poll, default 45s, Telegram max 50s), sendMessage,
                                    # editMessageText, setMyCommands, answerCallbackQuery, getMe
internal/daemon/telegram/           # The bridge (mirrors internal/daemon/discord/ in shape)
    bridge.go                       # Long-poll loop, offset tracking, graceful shutdown, restart-on-config-change
    commands.go                     # Per-chat dispatch: echo.Route verbs + Telegram-only verbs, /help, setMyCommands
    pairing.go                      # One-time pairing codes (crypto/rand, 8 chars, 10-min TTL, single active code)
    render.go                       # echo.CommandResponse → Telegram HTML (parse_mode=HTML; 4096-char chunking)
    runcontrol.go                   # /run /wildfire /generate /plan /new /stop /say + plain-text conversation — write side through the RunController seam
    login.go                        # /login — drives the session's OAuth dialog end to end: link to phone, code pasted back via injectSay, confirming Enter
    agents.go                       # /agent — AgentSelector seam (backend list + project default_agent)
    watch.go                        # Live conversation relay ("watch mode"): tailer, screen deltas, chatSender
    prompt.go                       # Approval-prompt relay: forwards input_required dialogs, inline answer buttons, /approve /deny /answer
internal/daemon/relay/telegram.go   # Outbound relay.Adapter: TASK_FAILED / RUN_COMPLETE / WEEKLY_DIGEST → paired chats
internal/daemon/server/
    command_context.go              # Production echo.CommandContext (shared by Slack/Discord/Telegram)
    integrations_telegram.go        # BeginTelegramPairing / GetTelegramPairingStatus / RevokeTelegramChat RPCs
    telegram_sessions.go            # telegram.SessionSource impl over agent.Manager (read-only seam)
    telegram_runcontrol.go          # telegram.RunController impl (StartAgent path + refusal backstop)
```

### Configuration & secrets

Optional `telegram:` section in `~/.watchfire/integrations.yaml` (`models.TelegramIntegration`): `enabled`, `bot_token_ref`, per-event toggles, and the `paired_chats` list (chat id, user id, display-only username, `default_project_id`, `muted`, `watch_off` — negative polarity so an absent field means watching, live relay being the default). The bot token lives in the OS keyring under `watchfire.integration.telegram.bot_token` — **never in YAML** — via the existing `LookupIntegrationSecret`/`PutIntegrationSecret` path, and `ListIntegrations` serves only a `token_set` boolean. Old daemons ignore the new key (non-strict YAML); new daemons without it behave exactly as before.

### Pairing (the security boundary)

Telegram bots are globally reachable — anyone can DM the bot. Pairing is the allowlist:

```
1. User creates a bot with `@BotFather`, pastes the token into Watchfire
   (GUI Settings → Integrations / TUI integrations overlay / CLI)
   → token goes to the keyring; daemon validates via getMe and starts the poller
2. User clicks Pair (any surface) → BeginTelegramPairing RPC returns a one-time
   code (8 chars, crypto/rand, 10-min TTL, single active code) + deep link
   https://t.me/<bot_username>?start=<code>  (rendered as a QR in the GUI)
3. User opens the link (or sends /pair <code>) → poller matches the code,
   persists the chat to paired_chats, replies with a welcome + command list,
   and invalidates the code
4. Unpaired chats: every message is ignored except /start and /pair, which reply
   with pairing instructions only. No project data ever flows to an unpaired chat.
5. Revoke = RevokeTelegramChat RPC (GUI/TUI list, revoke affordance);
   the poller drops the chat immediately
```

Clients poll `GetTelegramPairingStatus` to flip the UI from "code pending" to "paired" (states: `NONE | PENDING | PAIRED | EXPIRED`).

### Command set

Routing: `/status`, `/tasks`, `/retry`, `/cancel` are pure dispatch through `echo.Route` with the Telegram `CommandContext` (which sees all registered active projects — pairing binds the chat to the daemon owner, so no per-guild/team scoping applies). The remaining verbs are Telegram-only, implemented in the bridge. `setMyCommands` registers the full set for Telegram's autocomplete.

| Command | Behavior |
|---|---|
| `/projects` | Numbered list of registered projects (with agent-running glyphs) + inline keyboard buttons |
| `/use <name\|number>` | Select the active project for this chat (fuzzy name match; number indexes the last `/projects` listing). Persisted as `default_project_id` — survives daemon restarts |
| `/status` / `/status all` | Bare: the existing router status handler for the active project (agent state, current task, todo/in-dev/done counts, needs-attention). `all`: the fleet view — one line per project with its live session state resolved through `SessionSource.ActiveSession` (wildfire phase, current task, "chat session", idle) plus a working count |
| `/tasks` | Top active tasks (`ListTopActiveTasks`) |
| `/run <n>` / `/run all` | Start task n / run-all (`/runall` remains a hidden alias). **Replaces a running agent** — a mode switch from Telegram has the same semantics as the GUI's mode buttons and the TUI: the daemon's `StartAgent` does its atomic kill+restart, and the confirmation names what was replaced ("Replaced the running task #0007 — …"). The MCP `run_task` never-replace contract is MCP-only, where the caller is another agent |
| `/generate` / `/plan` | Start a generate-definition / generate-tasks session for the chat's project (replaces a running agent like `/run`, naming it); with watch on, the session streams like any other |
| `/new` | Start a FRESH chat session, clearing the conversation context. A running chat is replaced atomically via `RunController.RestartChat`. This is the **one remaining refusal**: `/new` never displaces a working non-chat agent (the daemon's own guard enforces it too) — the reply says to `/stop` first |
| `/login` | Re-authenticate Claude **from the phone**. Claude's OAuth token is revoked periodically ("Please run /login · 401 OAuth access token has been revoked"), and the CLI's sign-in URL carries a per-process PKCE `code_challenge` — it cannot be pre-generated, so the bridge drives the live session's own `/login` dialog through the two primitives it already has: screen snapshots (read) and `injectSay` (write). It types `/login`, confirms the method picker (Enter → Claude subscription), scrapes the `…/oauth/authorize?…` URL off the (possibly line-wrapped) screen, sends it to the chat, and **arms the chat** so its next plain-text message is pasted into the session as the code ("cancel" disarms). The dialog does not end there: Claude answers a good code with "Login successful. Press Enter to continue…" and holds the session until that keystroke arrives, so the flow waits for that screen, **presses the final Enter**, verifies the dialog closed, and reports the account it logged in as (a rejected code is named as rejected). The URL is rebuilt only from the run of consecutive unbroken screen lines starting at `https://` — joining the whole screen welded the "Paste code here if prompted >" line onto the `state` parameter (v10.0.4). When a watched session raises `auth_required`, the relay posts a one-time hint pointing at `/login`. Dialog markers ("Select login method", "Use the url below to sign in", "Paste code here", "Press Enter to continue") were pinned from live captures of Claude Code v2.1.238/v2.1.239 |
| `/sessions` | v11 — the active project's sessions, grouped like the GUI's Sessions tab: **Interactive** then **Automated**, each row with state, title, workspace (main checkout or branch), agent and slot. Through the `SessionController` seam (`telegram/sessions.go`; server adapter `telegram_sessionctl.go` over `SessionService`) |
| `/session [main\|worktree] <prompt>` / `/session stop <slot>` | v11 — start an interactive session next to the main agent (its own worktree unless `main`), or stop the one in a slot (the main agent's slot is refused — that is `/stop`). A prompt is required. Start/stop/list only: **no PTY access** — watch, `/say`, `/screen` and the approval relay still follow the project's main agent, so a session started here is followed from the GUI, TUI or `watchfire session attach` |
| `/stop` | User-stop whatever agent is running for the chat's project — task, run-all, wildfire (the chain ends), or chat — via `RunController.StopAgent`; the reply names what was stopped, and the next plain-text message auto-starts a fresh chat |
| `/wildfire` / `/wildfire off` | Bare `/wildfire` starts the autonomous loop ("on"/"start" are aliases; replaces a running agent like `/run`, while an already-running wildfire is reported rather than restarted); `off` is a user-stop so the chain doesn't continue. While watch is on, wildfire sessions relay a **milestone feed** instead of a raw stream: planning phases post "🔥 wildfire — generating new tasks…" / "…reviewing the plan and refining the backlog…" and close with "✚ generated task NNNN — title" (via `SessionSource.TasksCreatedSince`); execute-phase sessions post "🔥 wildfire — implementing task NNNN — title" and the usual outcome marker |
| `/retry <n>` / `/cancel <n>` | Existing router verbs (retry re-queues done+failed; cancel stops the agent then marks failed, reason "cancelled via Telegram") |
| `/screen` | One-shot plain-text snapshot of the live session (last 40 normalized lines, `<pre>` block) |
| `/say <text>` | Inject `<text>` + `\r` into the running agent's PTY. The argument is re-carved **verbatim** from the raw message (internal whitespace preserved), not the whitespace-normalized dispatcher rest |
| `/approve` / `/deny` | Answer the approval prompt the chat's session is parked on (see "Approval prompts" below). `/approve` picks option 1 and only when it is a "Yes…" — on an open question it refuses and lists the options. `/deny` picks the dialog's plain "No" option, or presses **Esc** when it has none (plan approvals, questions) |
| `/answer <n> [text]` | Pick option *n* of the waiting prompt. Trailing text is the typed answer for a free-text option ("Type something.", "Tell Claude what to change"); without text such an option arms the chat so its next plain message is the answer ("cancel" backs out). Text on a plain option is refused |
| *(plain text)* | Any non-command message from a paired chat talks to a **chat agent** through the same `injectSay` path — Telegram is a conversation surface, so no `/say` prefix is needed. Three cases, resolved against the session watch mode streams (the chat's `/use` selection, or the auto-attached live session): a live **chat**-mode session → inject; a live **non-chat** session (task/run-all/wildfire/generate) → never typed into implicitly — the reply names what's running and offers options (`/watch on`, `/screen`, explicit `/say`, `/cancel <n>`); **nothing running** → the bridge auto-starts a chat agent on the chat's `/use` project (via `RunController.StartChat`, queued per project so concurrent messages don't double-start) and injects the queued messages once the session paints its first screen plus a settle delay. With watch off, deliveries ack with a `/watch on` hint. **A session parked on an approval / question dialog is never typed at**: text + Enter would accept the dialog's highlighted option, so with a prompt waiting the message is either the typed answer (chat armed by a free-text option, or an open question that has a "Type something." option) or it is refused with a pointer to the buttons |
| `/watch on\|off` | Toggle live conversation relay for this chat (persisted per chat; **on by default for fresh pairings** — a newly paired chat that stays silent while an agent runs reads as broken) |
| `/mute on\|off` | Pause/resume outbound event pushes to this chat (honored per send by the relay adapter; `/unmute` remains a hidden alias) |
| `/pair <code>` | Redeem a pairing code |
| `/agent [name]` | Show or switch the project's `default_agent` backend via the `AgentSelector` seam (backend registry + project YAML write). Exact/unique-prefix match on key or display name; uninstalled backends are refused. Applies to NEW sessions — `/new` restarts chat with it |
| *(inline buttons)* | Two callback namespaces share the pipe: `use:<project>` (the `/projects` picker) and `ans:<project>:<instance>:<n>` (a forwarded prompt's option buttons) |
| `/help` | The FULL grouped command list. `setMyCommands` (Telegram's autocomplete menu) registers the same canonical set; only the hidden aliases (`/runall`, `/unmute`) stay out of the menu |

### Watch mode (live conversation relay)

Three fidelity tiers, cheapest first:

- **Events (always on unless muted)** — the outbound relay adapter (below) pushes TASK_FAILED / RUN_COMPLETE / WEEKLY_DIGEST.
- **On-demand (`/status`, `/screen`)** — pull, no background cost.
- **Live (`/watch on`)** — the bridge relays the agent's *conversation* — not raw PTY bytes — to the chat:
  - **Primary source — transcript tail.** A polling `TranscriptTailer` (1s interval; tolerates file-not-yet-created and truncation; final drain on session end) tails the agent-native JSONL transcript via the backend's existing `LocateTranscript`, emitting assistant text blocks, one-line summaries for path-shaped tool uses ("⚒ Edit internal/tui/model.go", capped at 300 runes), and — for command-shaped tool uses (Bash and anything else with a `command` input) — the **whole command** as a `ToolBlock`: a "⚒ Bash:" label line over an HTML-escaped `<pre>` body, every line preserved, never truncated (issue #58; the v10.0 relay cut commands to their first 120 runes). Claude Code is first-class; backends without a tailable transcript (or a tailer that errors mid-session) fall to tier 2 behind the same `TailableTranscript` interface. The Claude locator derives the transcript directory with Claude's own encoding (every non-alphanumeric character of the work dir → `-`, so `n9o.xyz` → `n9o-xyz`); because session names are reused ("<slug>:chat" every run), it only accepts transcripts touched at/after the session's start and picks the freshest; and since a tailer can still locate before the session's own file exists, it re-runs `Locate` after ~8 no-growth polls and switches to the fresh path, draining it from the top — it can never stay locked on a dead predecessor's file.
  - **Fallback — screen deltas.** Debounced (≥5s) plain-text vt10x snapshots (same normalization as the MCP `get_agent_screen` tool), sent as `<pre>` blocks only when the content actually changed.
  - **Rate discipline (per-chat `chatSender`):** 4096-char chunking at line boundaries (tags never split — a tool block or screen snapshot is chunked on its escaped body so every message closes its own `<pre>`, a block only joins a shared message when the result still fits the cap, and a forced split of an overlong line never lands inside an HTML entity or a multi-byte rune); consecutive tool lines (one-liners and blocks) pack one per line; coalescing to ≤1 send per 2.5s; consecutive assistant text grows the current message in place via `editMessageText` until 3500 rendered chars or an edit failure — and a real user turn in the transcript emits a TurnBreak that ends the grown message, so the answer to a new question always arrives as a new bubble after the user's own; a flood cap sends one "output is heavy" notice and throttles to 1 send/30s, recovering when the rolling 60s window drains.
  - **Session markers:** "▶ task NNNN — title" when the reconciler first sees a task-mode session; the end marker ("✔ merged" / "✔ done" / "⚠ merge failed" / "✖ failed: reason" / "■ session ended") is resolved from the task YAML via `SessionSource.TaskOutcome` — deliberately *not* the notify bus, so watching chats don't get duplicates of the relay adapter's pushes.
  - **Lifecycle:** a reconciler loop (2s) matches watching chats against live sessions; each watching chat gets its own relay + sender state; a finished relay stays registered until its session disappears so a session is never relayed twice. A watching chat with no `/use` selection **auto-attaches** to the most recently started live session anywhere (`resolveWatchSession`), so a fresh pairing streams activity without setup; `/use` pins it to one project.
  - **Typing indicator:** while a relayed session is recently active (an emission within the last 15s — seeded at session start, so boot counts), the relay re-sends the `sendChatAction` "typing…" status every 4s, so the user sees the agent working between coalesced sends. The plain-text paths also show it right after an injection and while an auto-started chat agent boots.
  - **Watch defaults ON.** Persisted as a negative-polarity `watch_off` flag on the paired chat, so the zero value (including chats paired before the field existed) means watching; `/watch off` opts out.

### Approval prompts (`prompt.go`, v10.2)

When a Claude Code session stops on an interactive dialog the daemon raises `input_required` (see "Agent issues"); nothing else would tell a phone user the agent is blocked. The bridge forwards the dialog and lets the chat answer it.

- **Read seam.** `WatchedSession.Prompt()` returns a `SessionPrompt` — the prompt text *without* the option list (`AgentIssue.Prompt`), the ordered option labels, the per-option detail text (`AgentIssue.OptionDetails`, AskUserQuestion descriptions) and `DetectedAt` — or nil. Read-only like `Snapshot`/`IssueType`; the production adapter is `server/telegram_sessions.go`.
- **One message per dialog instance per chat.** `reconcilePrompts` runs on the watch-loop tick (2s) and right after every answer. An *instance* is a hash of (session key, `DetectedAt`, prompt text, options), so a later dialog with identical wording is a new instance. The message is a "⏸ Waiting for your approval|answer on **project** · task #NNNN — title" header, the prompt (more than two lines → a `<pre>` block, chunked on its body with balanced tags like the relay's tool blocks, so a multi-line command, diff or plan is never cut), the numbered options with their details, and a hint line. The options + hint always ride the last message, which carries the keyboard.
- **Not chatter.** Prompts go to every paired, un-muted chat whose session resolves to the dialog's — the chat's `/use` selection or the auto-attached live session — **whether or not watch is on**. Muted chats get nothing.
- **Inline buttons.** One button per option (up to 9 — the CLI selects by a single digit). Callback data is `ans:<project>:<instance>:<n>`, which fits the Bot API's 64-byte cap for UUID project ids; an id too long for the cap sends the prompt without a keyboard and the text commands still work.
- **Answering** (`answerPrompt`) re-reads the live dialog, refuses when the instance is not the one on screen ("That prompt is no longer waiting." — nothing is typed), records who answered, types the answer through `injectSay`, then **verifies the dialog left the screen** (polling up to 4s). Only then is it reported as answered; a dialog that is still up is reported as such and its message stays open.
- **Closing out.** A forwarded message whose instance left the screen is edited — which also drops its keyboard — to "✅ **option** — answered by @user" (answered from Telegram, in every chat that was shown it) or "☑ No longer waiting — answered or dismissed somewhere else" (GUI/TUI, session ended).
- **Edit-in-place discipline.** A prompt is a bridge-authored message: the chat's relay is force-flushed first (the tool call reads above the question it led to) and its growth anchor dropped, like every bridge reply since v10.1.

Keys, pinned from live captures of Claude Code v2.1.322 (2026-11-12):

| Answer | Bytes written | Why |
|---|---|---|
| Option *n* | the digit, **no Enter** | A digit selects *and submits* the instant it arrives — the dialog is gone ~50ms later. An Enter 250ms behind it would land on whatever is on screen next: a second queued permission dialog (accepting its highlighted "Yes" unseen) or the input box (submitting the CLI's ghost-text suggestion) |
| Decline / dismiss | `Esc`, no Enter | Cancels any of the three dialogs ("Interrupted · What should Claude do instead?" / "User declined to answer questions") |
| Free-text option *n* + text | the digit, a beat, then the text and Enter as an ordinary typed line | The digit only moves focus into the option's text field; Enter submits what was typed |

Known limit: while a free-text option holds focus in the CLI its footer changes and the daemon's detector no longer recognizes the frame, so a user who parks the cursor there in the GUI/TUI makes the forwarded prompt read "no longer waiting" until they move off it.

### Invariants (enforced, not asserted)

The bridge observes sessions only through the `telegram.SessionSource` seam (plain screen lines, the current detected issue type, the pending approval prompt, task YAML outcomes, the active-project list for auto-attach, and created-task summaries for the wildfire milestone feed — no `Process`, no PTY handle) and writes only through `telegram.RunController`. Mode starters on that seam **replace** the running agent (GUI/TUI semantics, v10.0.2); only the plain-text chat auto-start is refusal-gated, and `/new` refuses to displace a working agent:

1. **The bridge never calls `Resize`.** Terminal size is global per project; an external bridge resizing would fight the attached TUI/GUI.
2. **`injectSay` is the only PTY write.** The single sanctioned `SendInput` call site is `Bridge.injectSay`. It writes exactly two shapes (`sayKind`):
   - **a typed line** (`sayLine`) — the user's text verbatim plus exactly one `\r`, as two separate writes with a ~250ms beat between them, because a single text+`\r` chunk trips the agent CLI's paste detection and the Enter never submits. Callers: the `/say` verb, plain-text chat forwarding, the `/login` dialog, and the typed answer of a prompt's free-text option.
   - **a bare keystroke** (`sayKeystroke`) — the bytes alone, **no Enter**. One caller: answering an approval / question dialog with a digit or Esc (`prompt.go`). The CLI submits on the key itself, so an Enter would hit whatever is on screen next.

   Answering a dialog is a new *caller* of `injectSay`, never a second write path.

`watch_guard_test.go` parses the package source and fails on any `Resize` reference, any `SendInput` reference outside the one allowlisted call site (and fails if that call-site count ≠ 1), and any import of the agent-manager package. A TUI/GUI attached simultaneously sees zero difference; per-subscriber cursors mean a slow Telegram consumer can only drop its own bytes.

### Outbound events (relay adapter)

`relay.TelegramAdapter` (`internal/daemon/relay/telegram.go`) is a normal `relay.Adapter` registered in `buildRelayAdapters()` — it inherits the dispatcher's retry and circuit breaker for free. It formats TASK_FAILED / RUN_COMPLETE / WEEKLY_DIGEST for every paired, un-muted chat, gated on the config's per-event toggles; per-chat failures are aggregated. `TestIntegration` supports the `telegram` kind for the settings-UI test button.

### Surfaces

| Surface | What it offers |
|---------|----------------|
| **gRPC** | `IntegrationKind TELEGRAM`, `TelegramIntegration` (masked, `token_set`), `IntegrationsService.BeginTelegramPairing` / `GetTelegramPairingStatus` / `RevokeTelegramChat` — see the gRPC API section |
| **GUI** | Settings → Integrations → `TelegramDetail.tsx`: token entry + test, Pair with QR + deep link, paired-chats table with revoke and per-chat watch/mute toggles; settings-search entries |
| **TUI** | Integrations overlay (`Ctrl+i`): Telegram row in the add-form kind cycle, pairing-code display, per-chat rows with revoke/watch/mute |
| **CLI** | `watchfire integrations add telegram`, `watchfire telegram pair`, `watchfire telegram status` |

---

## Directory Structures

### Global (`~/.watchfire/`)

```
~/.watchfire/
├── daemon.yaml         # Connection info (host, port, PID, started_at, access token; mode 0600)
├── agents.yaml         # Run journal: running agents, kept across restarts for recovery
├── projects.yaml       # Projects index (id, path, name, position)
├── settings.yaml       # Global settings (agent paths, defaults)
├── installation_id     # Stable UUID for analytics (decoupled from settings)
└── logs/               # Session logs
    └── <project_id>/
        ├── <task_number>-<session>-<timestamp>.log      # PTY scrollback (fallback)
        └── <task_number>-<session>-<timestamp>.jsonl     # Agent JSONL transcript (preferred)
```

**Log filename examples:**
- `0001-1-2026-02-03T13-05-00.log` — task 1, session 1 (PTY scrollback)
- `0001-1-2026-02-03T13-05-00.jsonl` — task 1, session 1 (agent JSONL transcript)
- `chat-1-2026-02-03T15-00-00.log` — chat mode (no task)

**Transcript discovery:** On agent exit, the daemon calls the active backend's `LocateTranscript` to find the session's JSONL file (Claude Code: `~/.claude/projects/<encoded-cwd>/<sessionId>.jsonl` matched by `customTitle`; Codex: `<CODEX_HOME>/sessions/**/rollout-*.jsonl`; opencode: collates per-message JSON files under `<OPENCODE_DATA_DIR>/storage/message/**/*.json` into a synthesized `transcript.jsonl`). The JSONL is copied to the logs directory. `ReadLog` prefers the `.jsonl` and dispatches to the backend's `FormatTranscript` for rendering; falls back to `.log` if no transcript exists.

### Per-Project (`<project>/.watchfire/`)

```
<project>/
├── .gitignore              # Daemon appends .watchfire/ here on init
└── .watchfire/             # Gitignored
    ├── project.yaml        # Project definition
    ├── tasks/
    │   ├── 0001.yaml        # Task files (4-digit padded task_number)
    │   └── 0001.metrics.yaml # Per-task metrics sidecar (duration, tokens, cost, code-output)
    ├── memory.md            # Persistent project knowledge across agent sessions
    ├── secrets/
    │   └── instructions.md # Agent-readable instructions for external services/credentials
    └── worktrees/
        └── 0001/           # Git worktrees (named by task_number)
```

**On project init**, daemon:
1. Creates `.watchfire/` directory structure
2. Appends `.watchfire/` to project's `.gitignore` (creates if missing)
3. Commits the `.gitignore` change (prevents worktree circular dependencies)
4. Adds project to `~/.watchfire/projects.yaml`

---

## Data Structures

### Screen Buffer (daemon → client)

```json
{
  "timestamp": "2026-02-03T13:05:00.123Z",
  "rows": 24,
  "cols": 80,
  "cursor": {"row": 5, "col": 12, "visible": true},
  "cells": [
    [{"char": ">", "fg": 7, "bg": 0, "bold": true, "italic": false, "underline": false, "inverse": false, "blink": false, "strikethrough": false, "dim": false}, ...]
  ],
  "scrollback_available": 150
}
```

- `cells` is a 2D array: `cells[row][col]`
- `fg` and `bg` are ANSI color codes (0-15 for standard, 16-255 for extended)
- Attributes: `bold`, `italic`, `underline`, `inverse`, `blink`, `strikethrough`, `dim`
- Full buffer sent each time (no diff mechanism)
- `scrollback_available`: lines in history, retrievable via separate RPC

### Task File Format

Tasks are YAML files in `<project>/.watchfire/tasks/`.

**Filename:** `<task_number_4digit>.yaml` (e.g., `0001.yaml`, `0012.yaml`)

```yaml
version: 1
task_id: "k7xm2nq9"                   # 8-char alphanumeric, internal only
task_number: 1                        # Sequential within project, user-facing
title: "Create HTML structure"
prompt: |
  Detailed instruction for the agent...
acceptance_criteria: |
  - index.html exists with valid HTML5 structure
  - 9 cells are rendered in a 3x3 layout
status: "draft"                       # draft | ready | done
success: true                         # Only when status=done
failure_reason: "..."                 # Only when success=false
position: 1                           # Display/work ordering
agent_sessions: 2                     # How many times agent worked on this
retrofit_archived: true               # v10 Torch, optional — soft-deleted by the definition-retrofit
                                      # archive; still counted in insights (Task.HiddenFromInsights())
created_at: "2026-02-03T13:05:00Z"
started_at: "2026-02-03T14:00:00Z"    # When agent first started
completed_at: "2026-02-03T15:30:00Z"  # When status changed to done
updated_at: "2026-02-03T22:16:32Z"
deleted_at: null                      # Soft delete timestamp

# v11 — all optional, omitted when empty. A v10 file has none of them and
# round-trips byte-for-byte.
kind: "session"                       # "" (queue task) | "session" (started by hand)
finish: "pr"                          # Finish-action override; empty = project default
source:                               # Import origin
  kind: "github_issue"
  repo: "owner/name"
  number: 412
  url: "https://github.com/owner/name/issues/412"
branch: "fix/412-crash-on-empty-input"   # Recorded when the task first runs; never recomputed
worktree_path: "/Users/me/.watchfire/worktrees/<project_id>/0007-crash-on-empty-input"
finish_state: "pending"               # "" | "pending" (work kept, awaiting a choice) | "finished"
finished_with: "pr"                   # Finish action that ran
pr_url: "https://github.com/owner/name/pull/431"
finish_error: "..."                   # Why the last finish attempt was not carried out
pr_state: "open"                      # open | draft | merged | closed — refreshed by the daemon
pr_checks: "failing"                  # pending | passing | failing
pr_review: "changes_requested"        # approved | changes_requested
pr_checked_at: "2026-12-02T09:00:00Z"
follow_up_of: 7                       # Session that follows up on task 7's pull request

# v12 — optional
depends_on: [3, 4]                    # Not started by a run until these have landed
verify_state: "fixing"                # checking | fixing | passed | failed | overridden — written by the daemon
verify_attempts: 1                    # Fix attempts used
reviewed_at: 2026-12-28T10:00:00Z     # When the user marked the result reviewed
undone_commit: "<sha>"                # Merge commit the user undid
```

**Task Status Flow:**
```
draft → ready → done (success: true)
                  └→ done (success: false, failure_reason: "...")
```

| Status | Meaning |
|--------|---------|
| `draft` | Created, not ready for agent |
| `ready` | Agent can pick up OR agent currently working |
| `done` | Completed. Check `success` flag for outcome |

**User reference:** `watchfire task 1` (uses task_number, not task_id)

### Project File Format

Project configuration in `<project>/.watchfire/project.yaml`:

```yaml
version: 1
project_id: "53760635-1694-4cd1-8c30-5e705350f577"
name: "my-project"
status: "active"                      # active | archived (future)
color: "#22c55e"                      # Project color for GUI (hex)
default_agent: "claude-code"
sandbox: "auto"                         # v11.1: "auto" (follow global) | "on" | "none" | "seatbelt" | "landlock" | "bwrap"
auto_merge: true
auto_delete_branch: true
auto_start_tasks: true                  # stored for older versions; nothing reads it, and no client shows it since v12
definition: |
  # Project Name

  Description of what this project is...

  ## Technical Stack
  - React, Node.js, etc.

  ## Goals
  - Feature 1
  - Feature 2
created_at: "2026-02-03T13:02:52Z"
updated_at: "2026-02-03T14:30:00Z"
next_task_number: 6
last_retrofit_task_number: 4          # v10 Torch, optional — definition-retrofit watermark
                                      # (0/absent = never retrofitted). Advanced by the daemon's
                                      # handleRetrofitDone; agents never write it

# v11 workflow settings — all optional, omitted when empty. With none set
# the project behaves exactly as in v10.
finish_action: "pr"                   # ask | pr | push | merge | keep_branch | keep_worktree
pr_draft: true
base_ref: "upstream/main"             # New branches start here (fetched); empty = current HEAD
branch_template: "fix/{issue}-{slug}" # {number} {slug} {issue} {id}; default watchfire/{number}-{slug}
push_remote: "fork"                   # Default origin
pr_base_repo: "elastic/kibana"        # Default: the push remote's repository
pr_base_branch: "main"                # Default: branch part of base_ref, else the remote default
worktree_root: "~/.watchfire/worktrees"  # Default <project>/.watchfire/worktrees
setup_command: "yarn kbn bootstrap"   # Run once per new worktree, before the agent
max_parallel: 3                       # Default run-all lanes (0/1 = one at a time)

# v12 — what finished work must pass (all optional; see "Verified Merge")
checks:
  - name: "test"
    command: "npm test"
check_timeout: 15                     # Minutes per check
reviewer: "codex"                     # Agent that reviews the diff; absent = no review
run_command: "npm run dev"            # Starts the app, for trying work out
```

### Global Settings File Format

Global configuration in `~/.watchfire/settings.yaml`.

> **Note:** The `installation_id` (analytics UUID) is stored separately in `~/.watchfire/installation_id` to prevent accidental loss during settings save/load cycles.

```yaml
version: 1

agents:
  claude-code:
    path: null                    # null = lookup in PATH, or absolute path
  # future agents here

defaults:
  auto_merge: true
  auto_delete_branch: true
  auto_start_tasks: true
  default_sandbox: "none"             # "none" (default since v12) | "auto" (sandboxed) | backend name; projects set to "auto" follow this
  default_agent: "claude-code"

updates:
  check_on_startup: true
  check_frequency: "every_launch"  # every_launch | daily | weekly
  auto_download: false
  last_checked: "2026-02-03T13:00:00Z"

appearance:
  theme: "system"                  # system | light | dark
```

### Projects Index File Format

Registry of all projects in `~/.watchfire/projects.yaml`:

```yaml
version: 1
projects:
  - project_id: "53760635-1694-4cd1-8c30-5e705350f577"
    name: "my-project"
    path: "/Users/me/code/my-project"
    position: 1
  - project_id: "a1b2c3d4-5678-90ab-cdef-1234567890ab"
    name: "another-project"
    path: "/Users/me/code/another"
    position: 2
```

**Notes:**
- `path` updated if same `project_id` opened from new location
- `position` used for GUI ordering
- **Self-healing:** Every project-scoped CLI command calls `EnsureProjectRegistered()`, which reads the local `.watchfire/project.yaml` and re-registers the project in the global index if missing, updates the path if the project moved, and reactivates it if archived. This means deleting `projects.yaml` or moving a project directory is automatically repaired on first use.

### Daemon Connection File Format

Written by daemon on startup (`~/.watchfire/daemon.yaml`):

```yaml
version: 1
host: "127.0.0.1"
port: 52431
pid: 12345
started_at: "2026-02-03T13:02:52Z"
token: "<random, new at every start>"   # v12 — the file is mode 0600
```

**Port allocation:** Daemon starts with port `0` → OS auto-allocates free port → daemon writes actual port here.

**Daemon discovery logic:**

| Condition | Meaning | Action |
|-----------|---------|--------|
| File doesn't exist | No daemon running | Client starts daemon |
| File exists, PID alive | Daemon running | Client connects |
| File exists, PID dead | Daemon crashed | Client deletes stale file, starts daemon |

PID check: `kill -0 <pid>` (returns 0 if process exists)

### Agent State File Format

Written by daemon agent manager (`~/.watchfire/agents.yaml`):

```yaml
version: 1
updated_at: "2026-02-03T13:40:00Z"  # v12 — refreshed every minute while agents run
quit: true                          # v12, optional — the user quit on purpose; nothing resumes
agents:
  - project_id: "abc12345"
    project_name: "my-project"
    project_path: "/home/user/my-project"
    mode: "task"              # chat | task | start-all | wildfire |
                              # generate-definition | generate-tasks | retrofit-definition
    task_number: 1            # Only when mode is task or wildfire
    task_title: "Add auth"    # Only when mode is task or wildfire
    issue_type: "rate_limited"  # auth_required | rate_limited | trust_dialog | sandbox_denied | input_required | "" (optional)
    issue_message: "You've hit your limit"  # Original error message (optional)
    session_id: "k3x9m2aa"    # v11, optional — set for sessions running beside the primary agent
    slot: 2                   # v11, optional — per-project session slot (1..N)
    # v12, all optional — what recovery needs
    worktree_path: "/home/user/my-project/.watchfire/worktrees/1"
    sandbox: "auto"
    run_started_at: "2026-02-03T13:10:00Z"
    pid: 4242
    process_start: "Tue Feb  3 13:10:00 2026"
    task_finished: true       # the merge / PR step already ran
    stopped: true             # the user stopped it
    resumes: 1                # consecutive restarts it was resumed after
```

- Updated by daemon agent manager whenever agents start or stop
- Read by `watchfire daemon status` to display active agents
- Kept on daemon shutdown: it is what the next daemon recovers from (see Crash Recovery)
- `issue_type` and `issue_message` reflect current blocking issue if any

---

## Agent Detection & Error Handling

### Issue Detection Architecture

The daemon detects issues (auth errors, rate limits) in real-time by scanning PTY output in the read loop. Detection happens in `Process.detectIssues()` which is called after each PTY read. Lines are buffered and scanned for known patterns.

```
PTY Read → detectIssues() → Pattern Match → AgentIssue → Broadcast to Subscribers
```

Claude Code's interactive dialogs are detected on a different surface (v10.2 Torch, issue #58): after each PTY read the loop also hands the vt10x **screen snapshot** to `Process.scanInputDialog()` (`internal/daemon/agent/inputdialog.go`). Matching the rendered grid rather than the line stream means a task prompt, diff or markdown file that merely *quotes* the dialog wording can never trip it — only a complete frame on the current screen does: the question/header marker, the consecutively numbered option rows (first-option wording pinned), and the dialog's footer row. Three frames are recognized, pinned from live captures of Claude Code v2.1.322: tool permission (`Do you want to proceed?` / `Do you want to make this edit to …?` + `1. Yes` … + `Esc to cancel · Tab to amend`), plan approval (`Would you like to proceed?` + `1. Yes, and use auto mode` … + `ctrl+g to edit in Vim ·`) and `AskUserQuestion` (`☐ <header>` + question + numbered options ending in `Chat about this` + `Enter to select · ↑/↓ to navigate · Esc to cancel`). The frame must be stable for 250 ms (`inputDialogSettle`) before the issue is raised or cleared, so Ink's multi-write redraws don't flap it. The resulting `input_required` issue carries the prompt text (including a multi-line command or diff under approval) in `message` and the ordered option labels in `options`; it is owned by the screen scanner — the line-based "3 clean batches" auto-clear skips it — and clears, with a nil broadcast to issue subscribers, as soon as the frame leaves the screen, whichever client answered. The daemon never answers an approval dialog itself (unlike the folder-trust dialog, which it auto-accepts).

```
PTY Read → vt10x.Write → snapshotScreen() → scanInputDialog() → settle 250 ms → input_required raised / cleared
```

### Issue Types

| Type | Constant | Patterns |
|------|----------|----------|
| **Auth Required** | `auth_required` | "API Error: 401", "OAuth token expired", "Please run /login" |
| **Rate Limited** | `rate_limited` | "You've hit your limit", "rate limit", "too many requests", "API Error: 429" |
| **Trust Dialog** | `trust_dialog` | Claude Code folder-trust frame recurring after the daemon's one-time auto-accept (`trustdialog.go`) |
| **Sandbox Denied** | `sandbox_denied` | Preflight: project path under a sandbox-denied root; no agent is started (`sandbox_preflight.go`) |
| **Input Required** | `input_required` | Claude Code approval/question dialog frame on the vt10x screen: tool permission, plan approval, `AskUserQuestion` (`inputdialog.go`); `message` = prompt, `options` = ordered labels; never auto-answered |

### Auth Issues

| Aspect | Behavior |
|--------|----------|
| **Detection** | Daemon parses agent PTY output for auth-required patterns |
| **Claude Code** | Detects "401 authentication_error", "OAuth token expired", "/login" prompts |
| **Agent state** | Agent keeps running (user needs terminal access for `/login`) |
| **Notification** | Clients receive issue via `SubscribeAgentIssues` stream |
| **Recovery** | User runs `/login` in terminal, issue auto-clears on successful auth |

### Rate Limits

| Aspect | Behavior |
|--------|----------|
| **Detection** | Daemon parses agent output for rate limit patterns |
| **Reset time parsing** | Extracts reset time from messages like "resets 4am (Europe/Lisbon)" |
| **Agent state** | Agent keeps running (allows user to wait or take action) |
| **Automatic resume** (v12) | Task, Run All and wildfire agents are restarted in the same worktree one minute after the announced reset time, or after 30 min (doubling up to 4 h) when none was announced — only if the limit is still showing. These restarts do not count towards Restart Protection. Chats are left to the user (`internal/daemon/agent/ratelimit.go`) |
| **Notification** | Clients receive issue with `reset_at` and `cooldown_until` timestamps |
| **User override** | Call `ResumeAgent` RPC to clear cooldown and retry |

### Restart Protection

If the same task is restarted multiple times without completing (e.g., due to rate limits, crashes, or auth errors that aren't detected as issues), the daemon stops chaining and transitions to chat mode.

| Aspect | Behavior |
|--------|----------|
| **Trigger** | Same task restarted 3+ times consecutively without reaching `status: done` |
| **Action** | Stop wildfire/start-all chaining, start chat-mode agent instead |
| **Counter** | Per-project in `Manager.taskRestarts` memory map (reset on task progression) |
| **Reset** | Counter resets when a different task is chained (successful progression) or agent is stopped by user |
| **Logging** | Warning logged with task number and restart count when limit reached |

### gRPC RPCs for Issues

| RPC | Purpose |
|-----|---------|
| `SubscribeAgentIssues` | Stream of `AgentIssue` messages when issues detected/cleared |
| `ResumeAgent` | Clear current issue (e.g., after rate limit cooldown) |
| `GetAgentStatus` | Includes current `AgentIssue` if any |

### AgentIssue Message

```protobuf
message AgentIssue {
  string issue_type = 1;                    // "auth_required" | "rate_limited" | "trust_dialog" | "sandbox_denied" | "input_required" | ""
  google.protobuf.Timestamp detected_at = 2;
  string message = 3;                       // Original error message from agent, or the dialog prompt (input_required)
  optional google.protobuf.Timestamp reset_at = 4;      // When limit resets
  optional google.protobuf.Timestamp cooldown_until = 5; // When to auto-resume
  repeated string options = 6;              // Ordered option labels of the dialog (input_required only)
}
```

### Startup Checks

On `watchfire init`, TUI launch, or GUI launch:

| Check | Required | Action if missing |
|-------|----------|-------------------|
| **Git** | Yes | Block with error: "Git is required. Install git and try again." |
| **Coding agent** | Yes | Block until user configures agent path in settings |

### Update Check

On every client startup:

| Aspect | Behavior |
|--------|----------|
| **When** | Every client startup (configurable: every launch / daily / weekly) |
| **Source** | Check GitHub releases for new version |
| **Scope** | Updates entire stack (daemon, CLI/TUI, GUI) together |
| **If update available** | Prompt user to download and install |
| **If daemon running** | After update, prompt user to restart daemon |
| **Settings** | Check on startup, check frequency, auto-download toggle |

The GUI's electron-updater (`gui/src/main/auto-updater.ts`) re-reads `updates` from `~/.watchfire/settings.yaml` before every check (policy in `update-policy.ts`): no launch-time check when `check_on_startup` is off or the frequency window has not elapsed (tracked by the GUI's own stamp in `userData/update-check.json`, not the daemon's `last_checked`), and nothing is downloaded without a click on the banner's Download button unless `auto_download` is on.

### Daemon Lifecycle

| Aspect | Behavior |
|--------|----------|
| **Startup** | `watchfire daemon start`, or started automatically by any client command if not running. `daemon.yaml` is written only after the gRPC port is accepting connections. CLI and GUI verify port readiness before proceeding |
| **Persistence** | **Stays running** when clients close |
| **Shutdown** | `watchfire daemon stop`, or system tray "Quit" |
| **Rationale** | Agents can continue working in background; system tray provides visibility |

---

## Git Behavior

| Rule | Description |
|------|-------------|
| **Push only on request** | Watchfire pushes only when the user opted in: the `pr` or `push` finish action (v11), or the GitHub auto-PR integration (v7.0). Otherwise nothing leaves the machine. Agents never push; the task prompt says so when Watchfire will publish the branch |
| **Local by default** | Without one of those options all changes and merges happen locally |
| **Never merges uninvited** | A failed `pr`/`push` finish action keeps the branch; it never falls back to merging into the user's checkout |
| **Root reflection** | After merge, changes appear in project root (main worktree) |
| **Worktrees** | Tasks run in `.watchfire/worktrees/<task_number>/`, branch `watchfire/<task_number>` (legacy layout). Managed workspaces (v11) record their own branch and path on the task |
| **No trace (v11)** | `CreateProject` with `git_exclude` hides `.watchfire/` through `.git/info/exclude` instead of appending to and committing `.gitignore` |

---

## gRPC API

Defined in `proto/watchfire.proto`.

### Request Metadata

Every request includes origin for analytics:

```protobuf
message RequestMeta {
  string origin = 1;        // "cli" | "tui" | "gui" | "api"
  string client_id = 2;     // Unique client instance ID
  string version = 3;       // Client version
}
```

### Services

| Service | Purpose |
|---------|---------|
| `ProjectService` | Project CRUD |
| `TaskService` | Task CRUD + bulk operations |
| `AgentService` | Agent control, terminal streaming |
| `ReviewService` | v12: the Inbox, the review of a task's work, undo a merge, request changes, run the app |
| `SessionService` | v11: list sessions, start sessions by hand, stop, apply finish actions |
| `BranchService` | Worktree/branch management |
| `LogService` | Session logs |
| `DaemonService` | Daemon status, shutdown |
| `SettingsService` | Global settings |
| `NotificationService` | Live notification stream (`Subscribe`) for client-side notification centers (v4 Pulse) |
| `InsightsService` | Per-project/global insights, task diffs, report exports (v4 Inspect) |
| `IntegrationsService` | Outbound relay + inbound endpoints + Telegram pairing (v4 Relay / v10 Torch) |

### ProjectService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `ListProjects` | `Empty` | `ProjectList` | All registered projects |
| `GetProject` | `ProjectId` | `Project` | Single project details |
| `CreateProject` | `CreateProjectRequest` | `Project` | Init new project |
| `UpdateProject` | `UpdateProjectRequest` | `Project` | Update settings/definition |
| `DeleteProject` | `ProjectId` | `Empty` | Unregister project |
| `SuggestChecks` | `ProjectId` | `CheckSuggestion` | v12: checks read from the repository's build files; nothing is applied |

### TaskService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `ListTasks` | `ListTasksRequest` | `TaskList` | Filter by status, include deleted |
| `GetTask` | `TaskId` | `Task` | Single task |
| `CreateTask` | `CreateTaskRequest` | `Task` | Add new task |
| `UpdateTask` | `UpdateTaskRequest` | `Task` | Edit task, change status |
| `DeleteTask` | `TaskId` | `Task` | Soft delete |
| `RestoreTask` | `TaskId` | `Task` | Restore soft-deleted |
| `EmptyTrash` | `ProjectId` | `Empty` | Permanent delete all |
| `BulkUpdateStatus` | `BulkUpdateStatusRequest` | `TaskList` | Update status for list of tasks |
| `BulkDelete` | `BulkDeleteRequest` | `TaskList` | Soft delete multiple |
| `BulkRestore` | `BulkRestoreRequest` | `TaskList` | Restore multiple |
| `ReorderTasks` | `ReorderTasksRequest` | `TaskList` | Update positions |
| `CreateTasksBatch` | `CreateTasksBatchRequest` | `TaskList` | v10 Torch quick-add: server-side `task.ParseQuickAdd` splits a free-text bullet list into tasks (one per top-level bullet; `AC:`/`Acceptance:` lines become acceptance criteria; title derived from the first sentence, ≤70 runes). Creates through the same validated path as `CreateTask` — a bad item fails the whole batch atomically. `status` is `draft`\|`ready` only |
| `ListGitHubIssues` | `ListGitHubIssuesRequest` | `GitHubIssueList` | v11: issues of the project's repository via `gh api` search (`query`, `labels`, `assignee`, `state`, `limit`; `repo` overrides). `imported_task_number` marks issues that already have a task |
| `ImportGitHubIssues` | `ImportGitHubIssuesRequest` | `ImportGitHubIssuesResponse` | v11: one task per issue number (`status` `draft` default \| `ready`, `include_comments`, `finish`). Already-imported issues come back in `skipped` |
| `GetVerifyResult` | `TaskId` | `VerifyResult` | v12: the task's latest verification, with check output; empty status if never verified |
| `StopVerification` | `TaskId` | `Task` | v12: end running checks; the work waits for the user |
| `ArchiveRetrofitTasks` | `ArchiveRetrofitRequest` | `TaskList` | v10 Torch definition retrofit: soft-deletes the folded done tasks at or below the project's retrofit watermark. The request never names task numbers (server-authoritative window); `dry_run: true` returns candidates for the confirm prompt. Archived tasks carry `retrofit_archived: true` and keep counting in insights (`Task.HiddenFromInsights()`) |

```protobuf
message BulkUpdateStatusRequest {
  RequestMeta meta = 1;
  string project_id = 2;
  repeated int32 task_numbers = 3;  // List of task numbers
  string new_status = 4;            // "draft" | "ready" | "done"
}
```

### AgentService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `StartAgent` | `StartAgentRequest` | `AgentStatus` | Start agent. Modes: `chat` \| `task` \| `start-all` \| `wildfire` \| `generate-definition` \| `generate-tasks` \| `retrofit-definition` (v10 Torch — folds done tasks above the project's retrofit watermark back into the definition; completion signalled via `.watchfire/retrofit_done.yaml`, which advances `last_retrofit_task_number`) |
| `StopAgent` | `ProjectId` | `AgentStatus` | Stop running agent |
| `GetAgentStatus` | `ProjectId` | `AgentStatus` | Is agent running? Which task? Includes current issue. |
| `SubscribeScreen` | `SubscribeScreenRequest` | `stream ScreenBuffer` | Live terminal stream (parsed via vt10x, for GUI) |
| `SubscribeRawOutput` | `SubscribeRawOutputRequest` | `stream RawOutputChunk` | Raw PTY bytes stream (for CLI) |
| `GetScrollback` | `ScrollbackRequest` | `ScrollbackLines` | Historical terminal lines |
| `SendInput` | `SendInputRequest` | `Empty` | Send keystrokes to agent |
| `Resize` | `ResizeRequest` | `Empty` | Resize terminal |
| `SubscribeAgentIssues` | `SubscribeAgentIssuesRequest` | `stream AgentIssue` | Real-time auth/rate limit issue notifications |
| `ResumeAgent` | `ProjectId` | `AgentStatus` | Clear current issue (e.g., after rate limit) |

v11: every request above carries an optional `session_id` (on `ProjectId` too); empty addresses the project's primary agent, so pre-v11 clients are unaffected. `StartAgentRequest` adds `session_id`, `new_session` (mode `task`: run alongside in a new session) and `parallel` (mode `start-all`: lanes). `AgentStatus` adds `session_id`, `slot`, `agent`.

### SessionService (v11)

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `ListSessions` | `ListSessionsRequest` | `SessionList` | Running agents plus work waiting for a finish action, for one project or all (`project_id` empty). States: `running` \| `needs_input` \| `ready_to_finish`; needs-input first |
| `StartSession` | `StartSessionRequest` | `Session` | Start a hand-started session in its own worktree (`prompt`, `title`, `agent`, `finish`); `task_number` resumes a stopped one |
| `StopSession` | `SessionRef` | `Empty` | Stop one session's agent; work is kept. Empty `session_id` = stop the project's run |
| `FinishSession` | `FinishSessionRequest` | `Task` | Apply `pr` \| `push` \| `merge` \| `keep_branch` \| `keep_worktree` \| `discard`. An error means nothing was lost and another action can be chosen |
| `RefreshPullRequests` | `ProjectId` | `TaskList` | Re-read the project's open PRs now; returns every task that has a PR |
| `StartFollowUp` | `StartFollowUpRequest` | `Session` | Open a session on a PR's branch with its failing checks and review feedback as the prompt |

### BranchService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `ListBranches` | `ProjectId` | `BranchList` | All watchfire branches |
| `GetBranch` | `BranchId` | `Branch` | Single branch |
| `MergeBranch` | `MergeBranchRequest` | `Branch` | Merge to target |
| `DeleteBranch` | `BranchId` | `Empty` | Delete single |
| `PruneBranches` | `ProjectId` | `BranchList` | Clean orphaned |
| `BulkMerge` | `BulkBranchRequest` | `BranchList` | Merge multiple |
| `BulkDelete` | `BulkBranchRequest` | `Empty` | Delete multiple |

### LogService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `ListLogs` | `ListLogsRequest` | `LogList` | Logs for project/task |
| `GetLog` | `LogId` | `Log` | Single log content |
| `DeleteLog` | `LogId` | `Empty` | Delete single |
| `BulkDelete` | `BulkLogRequest` | `Empty` | Delete multiple |
| `DeleteAllForTask` | `TaskId` | `Empty` | Delete all logs for task |
| `DeleteAllForProject` | `ProjectId` | `Empty` | Delete all logs for project |

```protobuf
message Log {
  string log_id = 1;
  string project_id = 2;
  int32 task_number = 3;        // 0 if chat mode
  int32 session_number = 4;     // Which session (1, 2, 3...)
  string agent = 5;             // "claude-code"
  string started_at = 6;
  string ended_at = 7;
  string content = 8;           // Simplified text from terminal
  string status = 9;            // "completed" | "failed" | "interrupted"
}
```

### DaemonService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `GetStatus` | `Empty` | `DaemonStatus` | Port, uptime, active agents, update info (`update_available`, `update_version`, `update_url`). v11: `version` and `api_level` (11; 0 from a pre-v11 daemon) for client-side version-skew detection |
| `Shutdown` | `Empty` | `Empty` | Graceful shutdown |
| `Ping` | `Empty` | `Empty` | Lightweight health check |

### SettingsService

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `GetSettings` | `Empty` | `Settings` | Global settings |
| `UpdateSettings` | `Settings` | `Settings` | Update global settings |
| `GetMcpClientStatus` | `Empty` | `McpClientStatusList` | v9.0 Firestorm — per-harness MCP setup state (detected? configured? config path) + Custom snippet |
| `InstallMcpClient` | `InstallMcpClientRequest` | `McpClientStatus` | v9.0 Firestorm — register `watchfire mcp serve` with the named harness via shared `internal/mcpserver/install` writers |

### IntegrationsService

Covers outbound relay endpoints (webhook/Slack/Discord/GitHub), inbound endpoint config (v4 Echo), OAuth flows (v5.x), and — new in v10 Torch — the Telegram pairing surface. `IntegrationKind` enum: `WEBHOOK | SLACK | DISCORD | GITHUB | TELEGRAM` (`TELEGRAM = 4`, appended in v10). Secrets are write-only over the wire: `SaveIntegration` accepts them, `ListIntegrations` returns only `*_set` booleans (the Telegram bot token is served as `token_set`).

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `ListIntegrations` | `ListIntegrationsRequest` | `IntegrationsConfig` | Secrets scrubbed to `*_set` booleans |
| `SaveIntegration` | `SaveIntegrationRequest` | `IntegrationsConfig` | Persists config + secret → keyring; restarts the affected bridge (Echo / Discord / Telegram) |
| `DeleteIntegration` | `DeleteIntegrationRequest` | `IntegrationsConfig` | Removes config + secret |
| `TestIntegration` | `TestIntegrationRequest` | `TestIntegrationResponse` | Fires a synthetic notification through the adapter (supports `telegram`) |
| `GetInboundStatus` / `SaveInboundConfig` | — | `InboundStatus` | v4 Echo inbound HTTP server config |
| `BeginOAuth` / `GetOAuthStatus` / `CancelOAuth` / `PostOAuthHello` | — | — | v5.x Slack/Discord OAuth bot-token flows |
| `BeginTelegramPairing` | `BeginTelegramPairingRequest` | `BeginTelegramPairingResponse` | v10 Torch — mints a one-time code (8 chars, 10-min TTL, single active code) + `https://t.me/<bot>?start=<code>` deep link. Requires the bridge to be running (Telegram enabled + token stored) |
| `GetTelegramPairingStatus` | `GetTelegramPairingStatusRequest` | `TelegramPairingStatus` | Poll for `NONE \| PENDING \| PAIRED \| EXPIRED`; carries the paired chat on success |
| `RevokeTelegramChat` | `RevokeTelegramChatRequest` | `IntegrationsConfig` | Removes a chat from the allowlist; the poller drops it immediately |

### Event Streaming (per-project)

| RPC | Request | Response | Notes |
|-----|---------|----------|-------|
| `Subscribe` | `SubscribeRequest` | `stream Event` | Real-time events |

```protobuf
message SubscribeRequest {
  RequestMeta meta = 1;
  string project_id = 2;
}

message Event {
  string event_type = 1;    // "task_created" | "task_updated" | "agent_started" | etc.
  string timestamp = 2;
  oneof payload {
    Task task = 3;
    AgentStatus agent = 4;
    Branch branch = 5;
  }
}
```

---

## Flows

### Daemon Flows

#### Shutdown Flow

```
1. User triggers shutdown (system tray "Quit" OR CLI command)
2. Daemon notifies all connected clients: "shutting down"
3. Clients display message and close gracefully
4. Daemon stops all running agents (sends SIGTERM)
5. Daemon waits up to 20 s for a merge or PR in progress, writes the run journal, cleans up (releases port, deletes daemon.yaml)
6. Daemon exits
```

#### System Tray

| Item | Action |
|------|--------|
| **Header** | "Watchfire Daemon" |
| **Port** | "Running on port: {port}" |
| **Separator** | — |
| **Active Agents** | Submenu per agent (see below) |
| **No active agents** | "No active agents" (greyed) |
| **Separator** | — |
| **Open GUI** | Launches GUI |
| **Quit** | Shutdown daemon |

**Active Agent Submenu:**
```
● project-name — Task #0001: Title
  ├─ Open in GUI
  └─ Stop Agent
```

**Agent display format:**

| Mode | Display |
|------|---------|
| Chat | "● project-name — Chat" |
| Task | "● project-name — Task #0001: Title" |
| Wildfire | "🔥 project-name — Wildfire (Task #0003)" |

**Tooltip:** "Watchfire — {n} projects, {m} active"

---

### CLI/TUI Flows

#### C1: Startup Flow

**Client-side:**
```
1. Check for updates (client checks GitHub)
   └─ If available → prompt, download, install

2. Check if daemon running
   └─ If not → start daemon in background
   └─ If stale → clean up, start daemon

3. Connect to daemon via gRPC

4. Call daemon's health/startup check
   └─ Daemon checks Git → returns error if missing
   └─ Daemon checks agent paths → returns error if none configured

5. If errors → display to user, exit (or prompt to configure)
```

**After successful connection:**
```
6. If no project (.watchfire/ missing):
   └─ CLI: exit with error
   └─ TUI: interactive init via daemon RPCs

7. TUI → subscribe, render
   CLI → execute RPC, display, exit
```

#### C2: `watchfire init` Flow

**Client-side:**
```
1. Run startup checks (C1 steps 1-5)
2. Check if already a project (.watchfire/ exists)
   └─ If yes → ERROR: "Already a Watchfire project." → exit
```

**Interactive prompts (client displays, daemon executes):**
```
3. Prompt: "Project name:" (default: folder name)
4. Prompt: agent, if settings name none
5. Prompt: "Run agents in a sandbox?" [default: the global setting]
   (merge and delete-branch come from settings; the definition is written later,
   by hand or with `watchfire generate`)

6. Client calls daemon CreateProject RPC with all inputs
```

**Daemon-side (CreateProject RPC):**
```
7. Check if git repo → if not, run `git init`
8. Create .watchfire/ directory structure
9. Add .watchfire/ to .gitignore (create if missing)
10. Commit .gitignore change
11. Register project in ~/.watchfire/projects.yaml
12. Return success to client
```

#### C3: Task Management Flows

**Add Task (`watchfire task add`):**
```
1. Prompt: Title, Prompt, Acceptance criteria, Status
2. Client calls daemon CreateTask RPC
3. Daemon creates task file, returns task
4. If status=ready AND auto_start → trigger agent
```

**Edit Task (`watchfire task <number>`):**
```
1. Call GetTask RPC
2. Display interactive editor
3. Call UpdateTask RPC
4. If status changed to ready AND auto_start → trigger agent
```

**Delete/Restore:**
```
DeleteTask → sets deleted_at timestamp
RestoreTask → clears deleted_at
```

**Status Transitions (TUI):**

| Key | Action |
|-----|--------|
| `r` | Move to Ready (status change only) |
| `t` | Move to Draft |
| `d` | Mark Done (success=true) |
| `s` | Start Agent (work on ready tasks) |

#### C4: `watchfire agent start` Flow

**Client-side:**
```
1. Call daemon StartAgent RPC (project_id, optional task_number)
2. If agent already running → attach to existing stream
3. Subscribe to SubscribeScreen
4. Terminal shows agent output
5. User can type (SendInput RPC)
6. Ctrl+C → detach (task/wildfire) or stop (chat only)
```

**Daemon-side (if not running):**
```
1. Check for ready tasks (or use specified task_number)
2. If task → create worktree, set status=ready
3. Spawn agent in sandbox + PTY
4. Stream to clients
5. On task done → check for more ready → continue or chat mode
```

**Agent behavior:**
```
1. Pick first ready task (by position, then task_number)
2. Work on it
3. When done → check for more ready tasks
   └─ If yes → pick next
   └─ If no → switch to chat mode
4. Agent keeps running until explicitly stopped
```

#### C5: `watchfire agent wildfire` Flow

**Wildfire three-phase loop (daemon-managed):**
```
1. Daemon checks for ready tasks
   └─ If found → Execute phase: spawn agent in worktree (same as task mode)
   └─ Agent completes → daemon loops back to step 1

2. Daemon checks for draft tasks
   └─ If found → Refine phase: spawn agent at project root
   └─ Agent analyzes codebase, improves task, sets status: ready
   └─ Agent completes → daemon loops back to step 1

3. If previous phase was Generate → wildfire complete
   └─ Transition to chat mode

4. Generate phase: spawn agent at project root
   └─ Agent analyzes: definition, codebase, existing tasks
   └─ Agent decides: create new tasks OR create nothing ("best version")
   └─ Agent completes → daemon loops back to step 1
   └─ If no new tasks found → step 3 triggers chat transition
```

Each phase is a separate agent process. The daemon manages all transitions.

**Restart protection:** If the same task is restarted 3 times without completing, wildfire stops and transitions to chat mode. See "Restart Protection" in the Agent Detection section.

**Ctrl+C in wildfire:** Detaches only (agent continues in background)

**Stop wildfire:** System tray "Stop Agent" or GUI

#### C6: TUI Interaction

**Startup:** See "TUI Startup Flow" subsection for the full step-by-step sequence (Cobra → Bubbletea → daemon connect → load data → subscribe/auto-start → render).

**Layout:**
```
┌─────────────────────────────────────────────────────────────┐
│ ● project-name  Tasks | Definition | Settings  Chat | Logs │
├────────────────────────────────┬────────────────────────────┤
│  LEFT PANEL                    │  RIGHT PANEL               │
│  (Task list / Definition /     │  (Agent terminal +         │
│   Settings)                    │   issue banners)           │
└────────────────────────────────┴────────────────────────────┘
```

**On TUI open:**
- If agent running → attach, show current state + stream via `SubscribeRawOutput`
- If no agent → auto-start chat session
- Subscribe to `SubscribeAgentIssues` for auth/rate limit banners

**Auto-reconnect:** If daemon connection drops, status bar shows "⚠ Disconnected" and TUI retries every 3s. On reconnect, reloads project/tasks and resubscribes to streams.

**Global shortcuts:**

| Key | Action |
|-----|--------|
| `Tab` | Switch panels |
| `Ctrl+q` | Quit TUI |
| `Ctrl+h` | Help overlay |

**Left panel — Tasks:**

| Key | Action |
|-----|--------|
| `j/k` / `↓/↑` | Move selection |
| `a` | Add task |
| `e` / `Enter` | Edit task |
| `r` | Move to Ready |
| `t` | Move to Draft |
| `d` | Mark Done |
| `x` | Delete |
| `s` | Start agent |
| `1/2/3` | Switch tabs |

**Right panel — Chat:**
- All input goes to agent (except global shortcuts)
- Issue banners (auth, rate limit) appear above terminal viewport when active
- Ctrl+C detaches (task/wildfire) or stops (chat)
- Mouse scroll for scrollback

**Mouse:** Click, scroll, drag divider to resize

#### C7: Update Flow

```
1. Check GitHub releases on startup
2. If update available → prompt user
3. Download all binaries (daemon, CLI/TUI, GUI)
4. If daemon running → prompt to restart
5. Replace binaries, restart daemon if requested
```

---

### GUI Flows

#### G1: Startup Flow

```
1. Launch Watchfire.app
2. Check for updates → show banner if available
3. Check/start daemon (poll daemon.yaml + verify port readiness)
4. Connect via gRPC-Web
5. Daemon health check (Git, agent)
6. Load projects list
7. Render Dashboard
```

**Disconnect behavior:** Views stay mounted during brief disconnects. A translucent overlay with reconnecting spinner appears on top. On reconnect, views re-fetch their data (e.g. settings). Only a full daemon shutdown replaces views with an exit message.

#### G2: Add Project Wizard

**Entry:** Sidebar "Add Project", or the first-run page

**Step 1 — Project:**
```
1. Folder picker opens ("New Folder" option available)
2. User selects/creates folder
3. If existing project (.watchfire/ exists):
   └─ Import project, register, navigate to Project View
   └─ Skip wizard
4. Name and agent are filled in; user can change them
5. Click "Next"
```

**Step 2 — Git Configuration:**
```
1. Target branch (default: main)
2. Automation toggles:
   └─ Auto-merge on completion (default: ON)
   └─ Delete branch after merge (default: ON)
   └─ Auto-start tasks (default: ON)
3. Click "Next"
```

**Step 3 — Project Definition:**
```
1. Markdown editor (optional)
2. Click "Create Project" or "Skip"
```

**On create:**
```
1. Call daemon CreateProject RPC
2. Daemon: init git, create .watchfire/, commit .gitignore, register
3. Success modal
4. Navigate to Project View
```

#### G3: Dashboard Interactions

**Project card displays:**
- Status dot (green=idle, orange=running, red=error)
- Project name
- Task counts (Todo, In Dev, Done)
- Active task (if agent running)

**Interactions:**

| Action | Result |
|--------|--------|
| Click card | Open Project View |
| Click active task | Open Project View, focus on task |
| Drag card | Reorder projects |

**Empty state:**
```
"No projects yet"
"Watchfire helps you orchestrate autonomous coding agent
sessions across your projects based on specs."
[Add Your First Project]
```

#### G4: Project View — Task Management

**Task list features:**
- Grouped by status: Done, In Development, Todo
- Search box
- Filters: Failed, With Issue
- Drag to reorder

**Task interactions:**

| Action | Result |
|--------|--------|
| Click task | Select, show in right panel |
| Double-click | Open editor modal |
| "→ Dev" button | Move to Ready |
| "Done" button | Mark success=true |
| "Todo" button | Move to Draft |
| 🗑 button | Soft delete |
| Drag | Reorder position |

**Add Task modal:**
- Title (required)
- Prompt (markdown)
- Acceptance criteria (markdown)
- Status: Draft / Ready

**Group actions:**
- 🗑 on group header → delete all in group
- "▶ Start" on In Development → start agent

#### G5: Project View — Agent Interaction

**Right panel tabs:**

| Tab | Content |
|-----|---------|
| **Chat** | Live agent terminal, user input |
| **Worktrees** | Worktrees (and leftover branches) for project — v11; was Branches |

**Right panel header:**
- Collapse/expand button
- Agent mode badge: "Chat" / "Task #0001: Title" / "🔥 Wildfire"

---

**Chat Tab**

**On project open:**
- If agent running → attach, show current state + stream
- If no agent → auto-start chat session

**Display:**
- Live terminal stream from daemon (gRPC-Web SubscribeScreen)
- User types → SendInput RPC
- Mode badge in header

**Agent controls:**

| Element | Action |
|---------|--------|
| **Stop** button | Stops agent (StopAgent RPC) |

**Starting task from GUI:**

| Entry point | Behavior |
|-------------|----------|
| "▶ Start" on task group | Agent picks ready tasks, works through queue |
| Right-click task → "Start" | Agent works on specific task |

**Note:** If agent in chat mode, starting a task transitions it to task mode. If already working on tasks, new task gets queued (set to ready).

---

**Worktrees Tab** (Branches until v11)

**Branch list displays:**
```
watchfire/0001 — Task #0001: Title
├─ Status: merged / unmerged / orphaned
├─ Created: 2026-02-03
└─ Actions: [Merge] [Delete]

watchfire/0003 — Task #0003: Another task
├─ Status: unmerged (agent working)
└─ Actions: — (disabled while agent working)
```

**Branch statuses:**

| Status | Meaning |
|--------|---------|
| merged | Branch merged to target, worktree cleaned |
| unmerged | Branch exists, not yet merged |
| orphaned | Worktree exists but no task reference |

**Branch actions:**

| Action | When available | Behavior |
|--------|----------------|----------|
| Merge | Unmerged, agent not working | MergeBranch RPC |
| Delete | Not currently in use | DeleteBranch RPC |
| Prune All | Orphans exist | PruneBranches RPC |

**Bulk actions:**
- Checkbox select multiple branches
- "Merge Selected" / "Delete Selected" buttons

---

**Logs Tab**

**Log list displays:**
```
Task #0001 — Session 2 — 2026-02-03 14:30
├─ Duration: 25m
├─ Status: completed
└─ [View]

Task #0001 — Session 1 — 2026-02-03 13:05
├─ Duration: 15m
├─ Status: completed
└─ [View]

Chat — Session 1 — 2026-02-03 12:00
├─ Duration: 10m
├─ Status: interrupted
└─ [View]
```

**Filter/sort:**
- Filter by task (dropdown)
- Sort by date (default: newest first)

**View log:**
- Click "View" → opens log viewer modal
- Simplified text rendering (no terminal colors)
- Scroll, search within log

**Log actions:**

| Action | Behavior |
|--------|----------|
| Delete single | DeleteLog RPC |
| Delete all for task | DeleteAllForTask RPC |
| Delete all | DeleteAllForProject RPC (confirmation required) |

#### G6: Settings

**Entry:** Sidebar "Settings" link

**Sections:**

| Section | Content |
|---------|---------|
| **Defaults** | Default values for new projects |
| **Appearance** | Theme selection |
| **Claude CLI** | Agent path configuration |
| **Updates** | Update preferences |

---

**Defaults Section:**
- Default branch (text input, default: "main")
- Auto-merge on completion (toggle, default: ON)
- Delete branch after merge (toggle, default: ON)
- Auto-start tasks (toggle, default: ON)

**Appearance Section:**
- Theme: System / Light / Dark (radio or dropdown)

**Claude CLI Section:**
- Status: "Detected at /usr/local/bin/claude" or "Not found"
- Custom path input (optional override)
- "Test" button → validates path
- Link to install instructions if not found

**Updates Section:**
- Check frequency: Every launch / Daily / Weekly (dropdown)
- Auto-download updates (toggle, default: OFF)
- "Check Now" button
- Last checked: timestamp

**Save behavior:** Auto-save on change (UpdateSettings RPC), show brief "Saved" toast

#### G7: Update Flow

**Update check triggers:**
- App startup (based on frequency setting)
- Manual "Check Now" in Settings

**If update available:**

```
1. Banner appears at top of window:
   "Update available: v1.2.0 → v1.3.0  [Download] [Dismiss]"

2. User clicks "Download":
   └─ Progress indicator
   └─ Downloads all components (daemon, CLI/TUI, GUI)

3. Download complete:
   └─ If daemon running with active agents:
      "Restart required. Active agents will be stopped. [Restart Now] [Later]"
   └─ If daemon idle or not running:
      "Ready to install. [Restart Now] [Later]"

4. User clicks "Restart Now":
   └─ Stop daemon (if running)
   └─ Replace binaries
   └─ Restart app
   └─ Start daemon
```

**"Later" behavior:**
- Banner persists: "Update downloaded. [Restart to Install]"
- Update applies on next manual restart

**Auto-download (if enabled):**
- Downloads silently in background
- Shows "Update ready" banner when complete

### Telegram Flows (v10 Torch)

#### T1: Pairing Flow

```
1. User pastes `@BotFather` token into any surface (GUI / TUI / CLI)
   └─ SaveIntegration → token to keyring → daemon validates via getMe
   └─ startTelegramBridge(): long-poll goroutine begins dialing api.telegram.org
2. User triggers Pair (GUI button / TUI action / `watchfire telegram pair`)
   └─ BeginTelegramPairing RPC → one-time code (8 chars, crypto/rand, 10-min TTL,
      single active code) + deep link https://t.me/<bot>?start=<code>
   └─ GUI renders the link as a QR; CLI prints code + link and polls
      GetTelegramPairingStatus every 2s
3. User opens the link on their phone (Telegram sends "/start <code>" for them)
   or sends /pair <code> manually
4. Bridge poller receives the message
   └─ Code matches → chat appended to paired_chats (config.SaveIntegrations),
      code invalidated, welcome + command list sent
   └─ Code wrong/expired → pairing instructions only; no project data
5. Surfaces flip to "paired" via GetTelegramPairingStatus (PENDING → PAIRED)
6. Revoke (any surface) → RevokeTelegramChat RPC → chat removed from
   paired_chats → poller drops the chat immediately
```

#### T2: Watch-Mode Relay Flow

```
1. Paired chat sends /watch on
   └─ TelegramPairedChat.Watch persisted via config.SaveIntegrations
2. Reconciler loop (2s) matches watching chats (Watch && DefaultProjectID)
   against live sessions from SessionSource.ActiveSession
   └─ Match → dedicated chatRelay + chatSender created for this chat
   └─ "▶ task NNNN — title" marker sent for task-mode sessions
3. Relay picks the fidelity tier:
   └─ Backend has a tailable transcript (Claude Code) →
      TranscriptTailer polls the JSONL every 1s, emits assistant text +
      one-line tool-use summaries
   └─ Otherwise (or tailer error mid-session) → debounced (≥5s) plain-text
      screen snapshots, sent only on change
4. chatSender applies the rate discipline per chat:
   └─ Coalesce to ≤1 send per 2.5s; chunk at 4096 chars on line boundaries
   └─ Consecutive assistant text grows the current message via editMessageText
      (up to 3500 rendered chars, then a fresh message)
   └─ Flood → one "output is heavy" notice, throttle to 1 send/30s, recover
      when the rolling 60s window drains
5. Session ends → tailer drains → outcome resolved from task YAML via
   SessionSource.TaskOutcome (polled briefly — the merge runs after process exit)
   └─ End marker: "✔ merged" / "✔ done" / "⚠ merge failed" / "✖ failed: reason"
      / "■ session ended"
   └─ Relay stays registered until the session disappears (never relayed twice)
6. Throughout: bridge reads only (transcript file + screen snapshots via the
   SessionSource seam); the sole PTY write path is injectSay (/say,
   plain-text chat forwarding, /login, and approval-prompt answers)
```

---

## Development

### Repository Structure

Monorepo containing all components:

```
watchfire/
├── cmd/
│   ├── watchfired/       # Daemon entry point
│   └── watchfire/        # CLI/TUI entry point
├── internal/
│   ├── buildinfo/        # Build-time version vars (injected via ldflags)
│   ├── updater/          # GitHub Releases update checker + binary replacer
│   ├── cli/              # CLI commands
│   ├── config/           # YAML loading/saving, path helpers
│   ├── daemon/           # Daemon packages
│   │   ├── agent/        # Manager, Process (PTY+vt10x), worktree, sandbox, prompts
│   │   ├── server/       # gRPC server + per-service files:
│   │   │   ├── server.go           # Server setup, listener, registration
│   │   │   ├── helpers.go          # Shared helpers (getProjectPath)
│   │   │   ├── project_service.go  # ProjectService RPCs
│   │   │   ├── task_service.go     # TaskService RPCs
│   │   │   ├── agent_service.go    # AgentService RPCs + mode helpers
│   │   │   ├── branch_service.go   # BranchService RPCs
│   │   │   ├── log_service.go      # LogService RPCs
│   │   │   ├── settings_service.go # SettingsService RPCs
│   │   │   ├── daemon_service.go   # DaemonService RPCs
│   │   │   ├── command_context.go  # Production echo.CommandContext (Slack/Discord/Telegram)
│   │   │   ├── integrations_telegram.go # Telegram pairing RPCs (v10 Torch)
│   │   │   ├── telegram_sessions.go     # SessionSource seam impl (v10 Torch)
│   │   │   ├── telegram_runcontrol.go   # RunController seam impl (v10 Torch)
│   │   │   └── converters.go       # Model-to-proto converters
│   │   ├── tray/         # System tray integration
│   │   ├── notify/       # Desktop notifications + event bus (platform-abstracted)
│   │   ├── relay/        # Outbound delivery adapters (webhook, Slack, Discord, GitHub PR, telegram.go)
│   │   ├── echo/         # Inbound HTTP server + transport-agnostic command router
│   │   ├── telegram/     # Telegram bridge: long-poll loop, pairing, render, watch mode (v10 Torch)
│   │   ├── telegrambot/  # Thin Telegram Bot API client, stdlib HTTP only (v10 Torch)
│   │   ├── watcher/      # fsnotify watcher with debouncing
│   │   ├── task/         # Task manager (+ quickadd.go batch parser, retrofit.go fold window — v10 Torch)
│   │   └── project/      # Project manager
│   ├── models/           # Data structures
│   └── tui/              # TUI (Bubbletea Elm architecture):
│       ├── model.go      # Model struct, Init, Update dispatch, View
│       ├── keyhandler.go # Key event routing
│       ├── mousehandler.go # Mouse event handling
│       ├── msghandler.go # Message processing (gRPC responses, etc.)
│       ├── actions.go    # Task action methods
│       └── ...           # Components: tasklist, terminal, panels, styles, etc.
├── proto/                # Protobuf definitions
├── gui/                  # Electron app
├── assets/               # Icons, images
├── scripts/              # Build & signing scripts
├── .github/workflows/    # CI/CD (ci.yml, release.yml)
├── version.json          # Version tracking (single source of truth)
├── CHANGELOG.md          # Release changelog
├── Makefile              # Dev commands
└── ...
```

**Separate repo:** Website and documentation

### Dev Commands

```makefile
make dev-daemon       # Run daemon in foreground with hot reload
make dev-tui          # Build and run TUI
make dev-gui          # Run Electron in dev mode
make build            # Build all Go binaries (native arch)
make build-universal  # Build universal (arm64+amd64) Go binaries via lipo
make sync-version     # Sync version.json → gui/package.json
make package-gui      # Build universal binaries + package Electron DMG
make test             # Run all tests (with a private HOME, never ~/.watchfire)
make lint             # Run all linters
```

Ad-hoc: `go run ./cmd/watchfire` or `go run ./cmd/watchfired`

### Linting & Formatting

| Component | Tools |
|-----------|-------|
| **Go** | `gofmt`, `golangci-lint` |
| **Electron** | `prettier`, `eslint` |
| **Proto** | `buf lint` |

---

## CI/CD (GitHub Actions)

### On Pull Request (`ci.yml`)

| Job | Runner | Description |
|-----|--------|-------------|
| `go-lint` | `macos-latest` | `golangci-lint` |
| `go-test` | `macos-latest` | `make test` |
| `go-build-arm64` | `macos-14` | Build daemon + CLI for arm64 (native, avoids CGO cross-compile) |
| `go-build-amd64` | `macos-latest` | Build daemon + CLI for amd64 (native, avoids CGO cross-compile) |
| `gui-lint-build` | `macos-latest` | `npm ci` + `npm test` + `npm run build` (macOS) — renderer unit tests run in CI since v10 Torch |
| `gui-build-linux` | `ubuntu-latest` | `npm ci` + `npm test` + `npm run build` (Linux) |
| `go-build-linux` | `ubuntu-latest` | Build CLI for linux-amd64 |
| `go-build-windows` | `ubuntu-latest` | Build CLI for windows-amd64 |
| `proto-lint` | `ubuntu-latest` | `buf lint` |

### On Push to Main (`release.yml`)

1. **`version`** job — read `version.json`, output version + codename for other jobs
2. **`build-go`** job — matrix `{macos-14/arm64, macos-latest/amd64}`. Build with ldflags, codesign, notarize, upload arch-specific artifacts
3. **`build-go-linux`** job — matrix `{amd64, arm64}` on `ubuntu-latest`. Build CLI + daemon for Linux
4. **`build-go-windows`** job — matrix `{amd64, arm64}` on `ubuntu-latest`. Build CLI + daemon for Windows
5. **`build-gui`** job — download both macOS arch artifacts, `lipo` universal binaries, sync version, `npm ci && npm run package` with signing env vars. Uploads DMG + zip + `latest-mac.yml`
6. **`build-gui-linux`** job — download Linux amd64 binaries, build AppImage + deb on `ubuntu-latest`. Uploads AppImage + deb + `latest-linux.yml`
7. **`build-gui-windows`** job — download Windows amd64 binaries, build NSIS installer on `windows-latest`. Uploads installer exe + `latest.yml`
8. **`release`** job — create/update draft GitHub Release with all artifacts + changelog notes

**Build artifacts:**
- `Watchfire.dmg` — macOS Universal installer (GUI + CLI + daemon)
- `Watchfire-x.y.z.AppImage` — Linux x64 AppImage (GUI + CLI + daemon)
- `watchfire_x.y.z_amd64.deb` — Linux x64 Debian package (GUI + CLI + daemon)
- `Watchfire-Setup-x.y.z.exe` — Windows x64 NSIS installer (GUI + CLI + daemon)
- `watchfire-darwin-arm64` / `watchfire-darwin-amd64` — CLI only (macOS)
- `watchfired-darwin-arm64` / `watchfired-darwin-amd64` — Daemon only (macOS)
- `watchfire-linux-amd64` / `watchfire-linux-arm64` — CLI only (Linux)
- `watchfired-linux-amd64` / `watchfired-linux-arm64` — Daemon only (Linux)
- `watchfire-windows-amd64.exe` / `watchfire-windows-arm64.exe` — CLI only (Windows)
- `watchfired-windows-amd64.exe` / `watchfired-windows-arm64.exe` — Daemon only (Windows)

### Required GitHub Secrets

| Secret | Purpose |
|--------|---------|
| `CSC_LINK` | Base64 .p12 certificate (Developer ID Application) |
| `CSC_KEY_PASSWORD` | .p12 password |
| `APPLE_ID` | Apple ID email |
| `APPLE_APP_SPECIFIC_PASSWORD` | App-specific password |
| `APPLE_TEAM_ID` | Developer Team ID |
| `CODESIGN_IDENTITY` | Signing identity string |

### Version Tracking

**`version.json`** is the single source of truth for version info. Go binaries receive the version via `-ldflags` at build time (`internal/buildinfo`). `gui/package.json` version is synced via `make sync-version`.

```json
{
  "version": "0.1.0",
  "codename": "Ember"
}
```

**CHANGELOG.md:**
```markdown
# Changelog

## [0.1.0] Ember — 2026-XX-XX

### Added
- Initial release
- Daemon with PTY management
- CLI/TUI client
- Electron GUI
- ...
```

### Publishing Release

Manual step: Edit draft release → Publish

---

## Packaging & Installation

### macOS DMG (Watchfire.dmg)

| Aspect | Behavior |
|--------|----------|
| **Binary bundling** | `watchfire` and `watchfired` bundled in `Watchfire.app/Contents/Resources/` via electron-builder `extraResources` |
| **Universal binaries** | Fat binaries created with `lipo` from separate arm64 + amd64 builds |
| **First-launch install** | App checks if `/usr/local/bin/watchfire[d]` exists and matches app version. If missing/outdated, shows install dialog. |
| **Admin privileges** | Tries direct copy; falls back to `osascript` with `administrator privileges` (macOS password prompt) |
| **Homebrew detection** | Checks if installed binary is a symlink from Homebrew (`/opt/homebrew/`, `/usr/local/Cellar/`). If so, skips and informs user. |
| **Version sync** | `version.json` is single source of truth. `gui/package.json` version synced via `make sync-version`. Go binaries get version via `-ldflags`. |

### Code Signing & Notarization

| Aspect | Behavior |
|--------|----------|
| **Certificate** | Developer ID Application (.p12), stored as GitHub Secret `CSC_LINK` |
| **Hardened runtime** | Required for notarization. Entitlements in `gui/entitlements.mac.plist` |
| **GUI signing** | electron-builder handles signing + notarization via env vars |
| **Standalone binaries** | Signed with `codesign --sign --options runtime --timestamp`, notarized via `xcrun notarytool` |

### Homebrew

```bash
brew tap watchfire/tap
brew install watchfire   # Installs CLI + daemon
```

Tap repo: `watchfire/homebrew-tap` (separate repo, auto-updated on release)

### Linux (AppImage + deb)

| Aspect | Behavior |
|--------|----------|
| **Formats** | AppImage (portable, no install) and `.deb` (Debian/Ubuntu) |
| **Architecture** | x64 only for GUI; CLI binaries available for amd64 + arm64 |
| **Binary bundling** | `watchfire` and `watchfired` bundled in AppImage/deb via electron-builder `extraResources` |
| **First-launch install** | App checks if `~/.local/bin/watchfire[d]` exists and matches version. If missing/outdated, shows install dialog. Falls back to `pkexec` for admin privileges. |
| **Sandbox** | Landlock (kernel 5.13+) or bubblewrap fallback |
| **System tray** | Headless (no CGO in cross-compiled builds) |
| **Notifications** | Linux desktop notifications via `beeep` |
| **Auto-update** | `electron-updater` checks GitHub Releases for `latest-linux.yml` |

### Windows (NSIS Installer)

| Aspect | Behavior |
|--------|----------|
| **Format** | NSIS installer (`Watchfire-Setup-x.y.z.exe`) |
| **Architecture** | x64 only for GUI; CLI binaries available for amd64 + arm64 |
| **Binary bundling** | `watchfire.exe` and `watchfired.exe` bundled via electron-builder `extraResources` |
| **First-launch install** | App checks if `%LOCALAPPDATA%\Watchfire\watchfire.exe` exists and matches version. Falls back to PowerShell elevation. |
| **Sandbox** | Not available. Agents run without it; with the sandbox turned on they do not start |
| **System tray** | Headless (no CGO in cross-compiled builds) |
| **Notifications** | Windows toast notifications via `beeep` |
| **Agent terminal** | ConPTY. It is closed when the agent's process ends, which also ends what the agent left running in it |
| **Agents installed with npm** | Their `.cmd` script is replaced by the program it starts (`agent/shim.go`): cmd.exe would cut a prompt at its first line break. Claude Code gets its system prompt as a file, since a command line is limited to 32,767 characters |
| **Daemon process** | Has a hidden console, so that git opens no windows; started without one, it starts itself again. Found by process handle instead of signal 0, stopped with the `Shutdown` RPC, single instance by `LockFileEx` |
| **Agent configuration** | Linked into a session's home by hard link or junction where symlinks are not allowed |
| **Not supported** | A project's `setup_command`; Claude Code's own state reports (its screen is read instead); stopping agents left behind by a crash |
| **Auto-update** | `electron-updater` checks GitHub Releases for `latest.yml` |

### Install Scripts

| Platform | Command |
|----------|---------|
| **macOS / Linux** | `curl -fsSL https://raw.githubusercontent.com/watchfire-io/watchfire/main/scripts/install.sh \| bash` |
| **Windows** | `irm https://raw.githubusercontent.com/watchfire-io/watchfire/main/scripts/install.ps1 \| iex` |

Both scripts auto-detect OS/arch, download the latest binaries from GitHub Releases, and install to a standard location (`/usr/local/bin` or `~/.local/bin` on Unix, `%LOCALAPPDATA%\Watchfire` on Windows).

### Distribution

| Channel | What |
|---------|------|
| **GitHub Releases** | DMG (macOS), AppImage + deb (Linux), NSIS installer (Windows), standalone binaries (macOS/Linux/Windows amd64+arm64), auto-update YAMLs (`latest-mac.yml`, `latest-linux.yml`, `latest.yml`) |
| **Homebrew** | CLI + daemon (macOS/Linux) |
| **Install script** | `install.sh` (macOS/Linux), `install.ps1` (Windows) |

### Auto-Update

| Component | Mechanism | Details |
|-----------|-----------|---------|
| **GUI (macOS)** | `electron-updater` | Checks GitHub Releases for `latest-mac.yml`. Downloads `.zip` update. On restart, new app's first-launch logic updates CLI/daemon binaries. |
| **GUI (Linux)** | `electron-updater` | Checks GitHub Releases for `latest-linux.yml`. Downloads `.AppImage` update. On restart, updates CLI/daemon binaries in `~/.local/bin`. |
| **GUI (Windows)** | `electron-updater` | Checks GitHub Releases for `latest.yml`. Downloads NSIS installer update. On restart, updates CLI/daemon binaries in `%LOCALAPPDATA%\Watchfire`. |
| **CLI** | `watchfire update` | Queries GitHub Releases API. Downloads arch-specific binaries (`watchfire-{os}-{arch}[.exe]`). Stops daemon (SIGTERM on Unix, Kill on Windows). Atomically replaces self + daemon binary with rollback. Restarts daemon. Works on macOS, Linux, and Windows. |
| **Daemon** | Startup check | Checks GitHub on startup (based on settings frequency: `every_launch`, `daily`, `weekly`). Stores result in memory. Exposes via `DaemonStatus.update_available/update_version/update_url` fields for clients to display. |

---

## Constraints

When implementing, follow these rules:

1. **No premature abstraction**. Write simple, obvious code first.
2. **No alternative approaches**. Use the tech stack specified above. Do not suggest alternatives.
3. **Test manually**. Describe how to test before writing code.
4. **Ask if unclear**. If the architecture doesn't specify something, ask—don't guess.
