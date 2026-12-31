# Watchfire - Development Guide

## What is Watchfire?

Watchfire orchestrates coding agents sessions based on specs (project definitions and tasks). Read `architecture.md` for the full design.

## Source of Truth

`architecture.md` is the single source of truth for:
- Component responsibilities
- Data structures
- Directory layout
- Build phases
- Tech stack

If this file and `architecture.md` conflict, `architecture.md` wins.

For all decisions, use architecture document as reference. If you need to do something different, please update atchitecture after checking with user. 

## Task-completion lifecycle (v7.0 Relay)

When an agent finishes a task successfully, the daemon picks one of two merge
paths via the on-task-done hook (`internal/daemon/agent/taskdone.go:HandleTaskDone`):

- **Silent merge (default).** `git merge --no-ff watchfire/<n>` lands the work
  on the project's default branch and the worktree is removed. This matches
  the v6.x behaviour and is the path every project gets unless they opt in
  to auto-PR.
- **GitHub auto-PR.** If `~/.watchfire/integrations.yaml` enables
  `github.auto_pr` for the project (either globally or via `project_scopes`),
  the daemon pushes `watchfire/<n>` to GitHub and opens a PR via `gh api`
  with body rendered from the task metadata + v6.0 diff stats. The local
  merge is suppressed; the user reviews and merges in GitHub. The worktree
  is still cleaned up after PR creation.

A task its agent reports as failed (`success: false`) takes neither path
(v12.1): `parkGivenUp` keeps its branch and worktree for the user. No merge
path may reset or clean the user's checkout.

Auto-PR requires the `gh` CLI on PATH and `gh auth status` returning 0. If
either fails, the daemon logs a single WARN per project lifetime and falls
back to silent merge — no task ever strands inside an unmerged worktree.
Push failures and `gh api` errors fall back the same way but log per failure.

To enable, set `github.enabled: true` in `~/.watchfire/integrations.yaml` and
optionally restrict to specific projects via `github.project_scopes: [<id>...]`.

## Sessions and finish actions (v11)

v11 lets a project run several agents side by side and makes "what happens
at the end" a choice. See `architecture.md` → "Sessions, Workspaces & Finish
Actions (v11)". Invariants for anyone touching this code:

- **Legacy projects are untouched.** A project that sets no workflow field
  (`finish_action`, `branch_template`, `worktree_root`, `base_ref`) and has
  no session tasks must take the v10 code paths exactly: worktree
  `.watchfire/worktrees/<n>`, branch `watchfire/<n>`, the two merge paths
  above, and failed work kept. `internal/models/v11_compat_test.go` and
  `TestE2ELegacyProjectBehavesLikeV10` hold this.
- **The primary agent keeps the project ID as its key.** An agent RPC with no
  `session_id` must keep meaning "the project's one agent". Additional
  sessions are keyed by session ID and are never replaced.
- **A configured finish action never falls back to a local merge.** A failed
  PR or push keeps the branch and marks the task `finish_state: pending`.
- **Branch and worktree are looked up, never derived.** Use
  `config.TaskWorkspace` / `config.TaskBranch`; do not format
  `watchfire/%04d` in new code.
- New task and project YAML fields must be `omitempty` so v10 files
  round-trip byte-for-byte.

## Verified merge (v12)

See `architecture.md` → "Verified Merge (v12)".

- **No checks and no reviewer means v11 behaviour, exactly.** Everything new
  sits behind `gateFor` in `internal/daemon/agent/verify.go`.
- **Only the tested commit lands.** If the target moved, verify again. Never
  `reset --hard` the user's checkout in new code.
- **Checks run for minutes: never hold `lockProject` or `m.mu` around them**,
  and reload the task afterwards — the user may have changed it.
- A failed check never halts a run: fix, then park, then go on.

- **What a task's state is called and offers has two copies**: `internal/review`
  (TUI, CLI) and `gui/src/renderer/src/lib/review.ts`. Change both, with tests.
- **Everything that marks "needs you" comes from the Inbox**
  (`internal/daemon/server/inbox.go`), not from rules in a client.

## Daemon access and recovery (v12)

- **Dial the daemon through `internal/daemonclient`.** It listens on
  loopback only and refuses calls without the token in `daemon.yaml`.
- **`agents.yaml` is the run journal.** A new daemon finishes and resumes
  runs from it, and only from it — never infer interrupted work from
  leftover branches. See `architecture.md` → "Crash Recovery".
- **Tests must not use the real HOME**: a developer's daemon may be running.
  Use `make test`, or set `HOME` to a temp dir.

## Agent state and live changes (v12)

See `architecture.md` → "Agent State (v12)" and "Live Changes (v12)".

- **The task file is the agent's from its launch on.** Write what the daemon
  records about a start before launching, never after.
- **Streams in the app go through `getTransport()`**, which gives each its own
  host name. A stream on the shared one can freeze every window.
- **Views read with `useFresh`**, not with a timer of their own.
- **A sandbox that was asked for and cannot be set up stops the launch.**
- Rendered GUI tests: `npm run test:render` in `gui/`.

## Telegram Bridge (v10.0 Torch)

The daemon can be supervised from Telegram: a long-polling bridge
(`internal/daemon/telegram/` + `internal/daemon/telegrambot/`) with pairing as
the allowlist, live watch-mode relay, and an outbound relay adapter. See
`architecture.md` → "Telegram Bridge (`internal/daemon/telegram/`) — v10.0
Torch" for the design. Two invariants for anyone touching bridge code: it
**never calls `Resize`**, and `injectSay` (the `/say` verb, plain-text
chat forwarding, `/login`, and approval-prompt answers) is the **only** PTY
write — both enforced by
`internal/daemon/telegram/watch_guard_test.go`.

## Cycle ground rules

Tasks that run inside a release cycle are **local-only**: never push to a
remote, never create PRs or tags, and never touch release bookkeeping —
`version.json`, `CHANGELOG.md` release headers, or the project definition's
"Shipped" sections. Release bookkeeping and the push happen manually, only
after the cycle's validation gate passes and the user explicitly signs off.
When it does happen, the bump is `version.json` + `make sync-version` (which
propagates into `gui/package.json` — the v9.3/v9.4 releases skipped this and
the GUI self-reported 9.2.0) + the CHANGELOG header + project.yaml "Shipped".

## Repository Structure

Flat Go monorepo — one `go.mod` at the root:

```
watchfire/
├── architecture.md         # Single source of truth
├── CLAUDE.md               # This file - development guide
├── assets/                 # Images, logos, brand references (shared across components)
├── proto/                  # gRPC protobuf definitions
│   └── watchfire.proto
├── cmd/
│   ├── watchfired/         # Daemon entry point
│   └── watchfire/          # CLI/TUI entry point
├── internal/
│   ├── daemon/             # Daemon packages (agent, server, watcher, task, project, telegram, …)
│   ├── tui/                # Bubbletea TUI
│   ├── cli/                # CLI commands
│   ├── mcpserver/          # MCP server (watchfire mcp serve)
│   ├── config/             # YAML config, path helpers
│   └── models/             # Data structures
├── gui/                    # Electron GUI
└── go.mod
```

See `architecture.md` → "Repository Structure" for the full tree.
