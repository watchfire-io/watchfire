# Changelog

## [12.1.0] Crucible

Merging no longer touches edits you have not committed, work an agent gave up on is no longer merged, and Watchfire can run agents on Windows.

### Changed

- **Work of an agent that reports a failure is kept, not merged.** In projects without checks, a failed task was merged, pushed or proposed as a pull request like any other. It now waits for you in the Inbox with the agent's reason, as in projects with checks: retry it, ask for changes, merge it anyway or discard it. The run goes on with the next task, and a task that changed nothing leaves nothing behind.

### Fixed

- **Edits you make while a task runs survive its merge.** In projects without checks, merging reset your checkout and wiped uncommitted changes to tracked files. They are now left alone. When the work changes a file you are editing, nothing is merged and the task says so.
- **A merge you have in progress in the checkout is not aborted** when a task finishes.
- **Agents, the command line and the daemon work on Windows.** No agent could start there, every command thought the daemon was not running, and `watchfire daemon stop` could not stop it. Agents now run in a Windows console of their own, also those installed with npm, the terminal follows the size of its window, and only one daemon runs at a time. The app finds the daemon it comes with. On Windows, a project's setup command is still skipped and there is no sandbox.
- **The Inbox says "Task failed"** instead of "Checks failed" when an agent gave up.

## [12.0.0] Crucible

Work that lands is work that passed. Watchfire can now check a finished task before merging it, send it back to the agent when something fails, and keep the run going when one task gets stuck. Runs also survive restarts, crashes and usage limits.

**Upgrading:** restart the daemon (`watchfire daemon stop && watchfire daemon start`) and update the CLI and the app together. The daemon now requires an access token, so an older CLI, app or `watchfire mcp serve` cannot talk to it. Projects without checks merge finished work exactly as before.

**If you turned the sandbox on** and your system has none (Windows, or Linux with neither Landlock nor bubblewrap), agents no longer start until you turn it off or, on Linux, install bubblewrap. They ran without it before, and only the log said so.

### Added

- **Checks.** Give a project commands that finished work must pass, such as `npm test` or `make lint`. Watchfire brings the task's branch up to date with its target, runs the checks in the task's worktree, and merges exactly the commit that passed. If the target moved meanwhile, it checks again. Set them with `watchfire checks`, in the project's Settings in the app, or take the suggestions read from the repository's build files.
- **Home, Inbox, Sessions and Insights.** Four pages about all projects. Home shows your activity, the main numbers and every project; Sessions shows every running agent with its live screen; Insights has all the numbers, per project and per agent. They replace the dashboard.
- **Inbox.** What waits for you in every project: agents that ask something, work that did not pass or could not be merged, and results you have not looked at. In the app it is a page of its own, with what you could do next; in the terminal interface press `v`; on the command line, `watchfire inbox`.
- **Review.** One page about a task's work: how its checks did and a highlighted diff. Mark it reviewed, undo its merge with a new commit, retry, merge anyway or discard. Comment on lines and send the comments to an agent: unmerged work continues on its branch, an open pull request gets a follow-up session, merged work gets a new task. Also in the terminal interface (`d` on a done task) and as `watchfire review`.
- **Run the app on a task's work.** Give the project a run command and start it from a review, on a port of its own. Your app has to listen on the port in `PORT`.
- **Go to… (Cmd+K).** Finds projects, tasks and actions from any window of the app.
- **A guided start.** The app explains itself when there is no project yet, and a new project lists its first steps.
- **Repairs.** When a check fails, or the work conflicts with its target, the agent gets the output and up to three attempts to fix it. After that the task waits for you with the reason, and the run goes on with the next one.
- **Reviewer (optional, off by default).** A second agent can read the diff against the acceptance criteria before the merge. If it cannot answer, the work still merges and the result says it was not reviewed.
- **Task dependencies.** `depends_on` holds a task back until the tasks it needs have landed. The task list says what a task is waiting for, and Generate and Plan can set it.
- **Check results.** Each task keeps the outcome of its last checks: `watchfire checks result <n>`, the task in the app, and MCP `get_task`.
- **Runs resume after a restart or crash.** The next daemon merges work that was finished but not merged, stops agents left behind, and continues Run All, wildfire and single tasks where they were. "Quit Watchfire" in the tray is still a full stop.
- **Runs continue after a usage limit.** An automated run restarts its task by itself once the limit resets.
- **You see whose turn it is.** Sessions say "Working" or "Your turn" in the app, the terminal interface and the CLI. Claude Code and Codex now report this themselves instead of Watchfire guessing from their screen, which also ends false alarms about usage limits and logins.
- **Agents that stop halfway are reminded.** When an agent in an automated run ends its turn without finishing the task, Watchfire asks it to go on, twice at most. After that the task waits for you, its work is kept but not merged, and the run continues with the next one.
- **Codex conversations can be resumed**, have a readable history, and count in the token figures.
- **`scripts/try.sh`.** Tries a checkout in a throwaway home folder with a demo project and a pretend agent, without touching the Watchfire you use.
- **Drop images on a terminal.** Drag a picture or any file onto an agent's terminal in the app, or paste a copied image into it, and the agent gets it as in its own terminal. It works for sandboxed agents too, which cannot read your Desktop. In the terminal interface, pastes now reach the agent as pastes, so dropped images work there as well.

### Changed

- **The sandbox is off by default.** You choose for each project when you add it, or for all of them in Settings. **If you already use Watchfire, nothing changes by itself** where your system has a sandbox: it stays on until you turn it off in Settings → Agents or with `watchfire sandbox --global off`.
- **Adding a project takes two steps**: the project, and whether to use a sandbox. The description can be written later, by you or by an agent. `watchfire init` asks fewer questions too.
- **Settings are regrouped.** Six pages instead of nine in the app's Settings, and a project's settings are split into General, Checks and Finished work.
- **A project in the app has four tabs: Work, Review, Plan and Settings.** They replace eight. Definition is in Plan, Insights in Review, and Secrets, Worktrees and Trash in Settings. Insights over all projects have a page of their own.
- **The app can be used from the keyboard and with a screen reader** in more places: dialogs keep and return the focus, tabs and buttons have names, and the focused element is visible.
- **The app updates at once** when something changes, also from the command line or an agent, instead of asking the daemon every few seconds.
- **You decide whether to trust a folder.** When Claude Code or Codex asks this about a new folder, the session waits for your answer.
- **GitLab and Bitbucket webhooks can be set up in the app.** Until now only the terminal interface could.
- **The daemon is private to your machine.** It accepted unauthenticated calls on every network interface and from any web page. It now listens on `127.0.0.1` only, requires a token that is new at every start, and refuses other web origins.
- **A failed merge or check no longer ends a run in a project with checks.** The task waits for you and tasks that depend on it are held back.
- **Work from a hand-started session is checked and merged when its agent exits by itself**, in a project with checks and no finish action of its own. A session you stop still waits for you.

### Removed

- **The "Auto-start tasks" switch.** It was saved, but never did anything. Start tasks with Run All or wildfire.

### Fixed

- **A sandbox that is turned on is never skipped.** Where the system has no sandbox, agents, checks and reviewers do not start, and Watchfire says why and what to do. Updating from an earlier version on such a system leaves the sandbox off, unless you had turned it on.
- **The Linux sandbox now works for agents with a settings file in the home folder, such as Claude Code.** Landlock refused such a file, and the agent was started without any sandbox. It also did not keep agents from reading `~/.ssh` and other credentials. If Landlock's rules cannot be set, the agent now does not start. Bubblewrap no longer leaves folders named `~/.npmrc` or `~/.netrc` behind.
- **The app no longer freezes with several terminals open.** Three project windows could be enough.
- **Saving the inbound settings in the app no longer erases the Git host and the Slack and Discord app details**, and the GitHub address it copies is the right one.
- **Webhooks recognize branches with names other than `watchfire/<number>`.**
- **Codex starts in the macOS sandbox**, and sessions no longer leave a Codex server running.
- **An agent that finishes within moments of starting is no longer overlooked.**
- **Agents started over MCP or Telegram follow the sandbox setting.** They were always sandboxed, whatever you had chosen.
- **The terminal interface no longer repeats an agent's last output** over and over while its finished work is being merged or checked.
- **Reopening a finished task clears its old outcome**, so the new work is merged too.
- **Quitting the daemon waits for a merge in progress**, and stops agents in parallel.
- **Resizing a terminal while it prints can no longer crash the daemon.**
- **The daemon no longer hangs at start, behind a system dialog, on a Mac account without a keychain.**

## [11.1.0] Hearth

Turn the sandbox off — for every project, or just for one. Until now the only way to run an agent unsandboxed was `--no-sandbox` on each run.

### Added

- **A global sandbox switch with per-project overrides.** Settings → Defaults → **Sandbox agents** (GUI), the Defaults page of the TUI's global settings, or `watchfire sandbox --global on|off` sets whether agents run sandboxed. Each project follows that setting unless its own **Sandbox** setting says otherwise: *Global setting* (the default), *On* (always sandboxed) or *Off* (never). Set it in the project's Settings tab, the TUI project settings, or with `watchfire sandbox on|off|global`. `--sandbox` / `--no-sandbox` still override a single run. Changes apply the next time an agent starts; a running agent keeps its sandbox.
- **`watchfire sandbox`.** With no argument it prints the project's setting and what it resolves to.

### Changed

- **Existing projects now follow the global setting.** Every project stores `sandbox: auto`, which used to shadow the global default; it now means "follow the global setting". Nothing changes unless you turn the global setting off.
- **Sandbox values are validated.** The daemon refuses a project or global sandbox value it does not know, instead of quietly falling back to the platform sandbox.

### Fixed

- **"Off" in the TUI's project settings now turns the sandbox off.** It stored `off`, which the daemon did not recognise, so the agent still ran sandboxed. `off` is now read as `none`; the setting cycles through Global default, On and Off.

## [11.0.0] Hearth

Major release: **sessions**. A project is no longer limited to one agent at a time — several can work side by side, each in its own worktree or in the project checkout, and you choose what happens to the work when it ends (open a pull request, push, merge, keep, discard). Watchfire then follows the pull requests it opened. Everything is additive: a project that sets none of the new workflow options behaves exactly as in v10.

The running daemon must be restarted to pick this up (`watchfire daemon stop && watchfire daemon start`); the GUI, TUI and CLI say so when they find an older daemon and hide the new surfaces until then.

### Added

- **Sessions.** A session is an agent at work in a project. There are two types: **interactive** sessions, which you chat with — the project's chat, and sessions you start by hand with a prompt — and **automated** ones, which run by themselves — wildfire, Run All, single task runs, Generate and Plan. A session you start by hand runs next to whatever the project is already doing and never replaces it. Up to 16 agents per project.
- **Choose where a session works: a new worktree or the main checkout.** A worktree session gets its own branch and folder and waits for a finish action when you stop it. A main-checkout session works directly in the project folder on the branch checked out there: no branch, nothing to finish — its edits are simply there. GUI: the "New session" dialog. CLI: `watchfire session new [--main] "<prompt>"`. MCP and Telegram: see below.
- **The GUI project view is one row of tabs: Sessions, Tasks, Definition, Insights, Worktrees** (plus Secrets, Trash and Settings as icons). A project opens on **Sessions**: a toolbar that starts sessions of either type ("New session" for interactive; Wildfire, Generate, Plan and Run All for automated), the session list grouped *Interactive* / *Automated* — each row showing state, workspace (main checkout or branch), agent and slot, with Stop, Resume and Finish… — and the selected session's terminal next to it. The project's chat is the first row. The tab carries a count of sessions running or waiting to be finished, amber when one needs you. This replaces the v8–v10 split layout (chat on the left, a tabbed reference panel on the right) and its "focus chat" toggle.
- **Worktrees tab (replaces Branches).** Lists every worktree Watchfire made for the project — folder, branch, task, merge status — marks the ones a running session is working in (merge and remove are disabled for those), and lets you merge, remove or prune. Branches whose worktree is already gone are listed underneath so they can still be merged or deleted.
- **Finish actions.** What happens to a session's or task's branch when the work is done: `ask` (wait for you), `pr`, `push`, `merge`, `keep_branch`, `keep_worktree`, `discard`. Set per project (`watchfire workflow`, or the Workflow section of project settings) or per task; a hand-started worktree session defaults to `ask`. If a pull request or push cannot be completed, the work stays exactly where it is and the task waits with the reason — it is never merged locally instead.
- **Parallel Run All.** `watchfire run all --parallel N`, or the lanes control next to Run All in the GUI, works through the ready queue in N sessions at once. Wildfire stays single-lane.
- **Managed workspaces.** Branch names from a template (`watchfire/{number}-{slug}` by default), an optional base ref (e.g. `upstream/main`), worktrees outside the repository (`worktree_root`), and a setup command that runs once per worktree before the agent. The branch and worktree are recorded on the task the first time it runs and never recomputed.
- **Pull request tracking and follow-ups.** For every pull request a finish action opened, the daemon polls its state, checks and review verdict through `gh` (read-only; no webhook or admin rights needed). Failing checks or requested changes raise a notification and put the task under Needs attention; a merged pull request removes the kept local branch. "Follow up" (GUI and TUI) or `watchfire pr fix <n>` opens a session on the pull request's own branch with the failing checks and review feedback as its prompt; finishing it with push updates the pull request. `watchfire pr list` shows them all.
- **GitHub issue import.** `watchfire task import`, the TUI's `g`, or "Import" in the GUI's Tasks tab turn issues into tasks (drafts by default); a pull request opened for such a task closes the issue.
- **Work in a repository you do not own.** `watchfire init --work-repo` (or "Work repository" in Add Project) leaves no trace in the repository: nothing is committed and `.watchfire/` is hidden through the local git exclude file.
- **MCP: `list_sessions`, `start_session`, `stop_session`.** `list_sessions` returns everything at work in a project with its type (`interactive` / `automated`), workspace (`main` / `worktree`), state, slot, task and branch, and is served under `--read-only`. `start_session` starts an agent on a prompt next to the running one — in its own worktree by default, or in the main checkout with `workspace: "main"` — and, unlike `run_task`, never refuses because an agent is running; the work is not merged when it ends. `stop_session` stops one by id and never touches the project's main agent. The catalog is now 25 tools.
- **Telegram: `/sessions` and `/session`.** `/sessions` lists the active project's sessions in the same two groups as the GUI. `/session [main|worktree] <prompt>` starts an interactive session next to the main agent (its own worktree unless you say `main`); `/session stop <slot>` stops one. The live relay, `/say`, `/screen` and the approval prompts still follow the project's main agent, so a session started from Telegram is followed from the GUI, TUI or `watchfire session attach`.
- **Resume a past session.** A session in History has a **Resume** button: it starts a live session that continues that conversation, in the folder it ran in — the main checkout, or the worktree of a session that is still waiting. Resuming a stopped worktree session also picks its last conversation back up. Works for Claude Code sessions that left a transcript; when Claude has already pruned its copy, Watchfire restores the one it kept. Refused with the reason when the folder is gone or there is no conversation to continue. Also `watchfire session new --resume <log-id>`.
- **Conversations.** Every session now belongs to a conversation with its own ID; a resumed session joins the conversation it continues. History lists one row per conversation instead of one per run — a resumed chat no longer shows up twice — with tokens and time summed and a "resumed N×" note, and a conversation that is live right now is listed only among the running sessions. Sessions recorded before this get an ID the first time they are listed (the agent's own session ID when a transcript was kept, so earlier resumes are matched up too). A resumed session is titled after what it continues ("Chat (resumed)").
- **Start a session from any branch.** New session → New worktree has a **Start from** list of local and remote branches; the session gets a new branch that starts there, and a pull request opened when it finishes targets that branch. An **Existing worktree** choice resumes a stopped session instead. Also `watchfire session new --from <ref>` and `base_ref` on the MCP `start_session` tool.
- **Insights open on all time.** The dashboard card and the Insights tab default to the **All** window (per-day view) instead of the last 30 days; a window you pick is still remembered.
- **Sessions per day is a calendar grid.** The Insights tab and the dashboard's per-day view show one square per day, a column per week, shaded by how many sessions ended that day, filling the width of the card. Weekly, monthly and "vs lines" views keep the bars.
- **Session history.** Sessions that have ended stay in the GUI's Sessions tab under **History** — newest first, with when they ended, how long they ran, the agent and the tokens they used. Picking one shows its transcript in place of the terminal, drawn as a conversation: your messages set apart like prompt lines, the agent's replies as formatted text with code blocks, and runs of tool calls folded into one line ("Bash ×3 · Read"). It opens at the end. The list is read from the session logs on disk, so it is still there after the daemon or the app restarts. Chats that were opened and closed without anything being said are folded behind a "Show N empty chats" link.
- **Tokens spent.** When a session ends, its token usage (input, output, cache reads and cache writes) is summed from its transcript and stored next to its log. Insights add these up per project, per day and per agent. Only Claude Code transcripts carry usage today, and a session nobody typed into has no transcript, so every surface says how many sessions the total is built from when it is not all of them. Sessions that ended before this release are counted the first time insights are opened.
- **CLI:** `watchfire session new|list|attach|stop|resume|finish`, `watchfire workflow`, `watchfire task import`, `watchfire pr list|fix`, `watchfire run <task> --alongside`.
- **TUI:** a Sessions group above the task list, the terminal follows the selected session, overlays for a new session, the finish menu and issue import, pull request badges and follow-ups.

### Changed

- **Insights lead with sessions run, lines changed and tokens spent** instead of tasks done. A session is one agent run — a chat, a hand-started session, a task run, a wildfire phase — counted from the session logs, so work that never became a task is counted too. The headline row is Sessions run (interactive / automated), Lines changed (added / removed), Tokens spent and Agent time; tasks done, success rate and merge rate moved to the second row. The per-day chart, the per-agent breakdown and the dashboard's top projects are ranked by sessions, and a project that only ran chats is now listed. This applies to the GUI's Insights tab and dashboard card, the TUI overlays and MCP `get_insights` (new `sessions` and `tokens` objects; agents and top projects gain `sessions` and `tokens`). The always-empty Cost figure is gone. CSV/Markdown exports and the weekly digest are unchanged and still report tasks.
- **Sessions moved out of the GUI's Tasks tab** into their own tab, and Branches (now Worktrees) is a project tab instead of a sub-tab of the chat panel.
- **The TUI leads with sessions too.** Tabs run across the top — **Sessions**, Tasks, Definition, Settings (`1`–`4`) — and the TUI opens on Sessions: Interactive (the project's chat and hand-started sessions), Automated (task runs, Run All, wildfire, work waiting to be finished) and History, one row per past conversation. `Enter` attaches to a running session or opens a past one in the right panel, `r` resumes a past conversation, `n` starts a session. The Tasks tab is now just the queue, and the right panel's Chat / Logs tabs are gone (past sessions are in History).
- **The GUI's Logs tab is gone.** It listed the same session logs as the Sessions tab's History, which also renders them as conversations and can resume them. `watchfire logs` is unchanged.
- **Stopping from Telegram, the tray or `stop_agent` stops the project's run** — the main agent and every parallel Run All lane. Sessions you started by hand are left alone.
- **The GUI re-reads what the daemon supports every 15 seconds**, not only when the connection drops and returns, so the "daemon is older than this app" notice clears once the daemon has been restarted.
- **CI runs again**, and lint fails only on findings a change adds.
- Agent prompts name the task's actual worktree, branch and task file, tell agents that others may be working in parallel, to leave pushing and pull requests to Watchfire, and to change only the status lines of a task file.

### Fixed

- **The CLI no longer dies with "Killed" after the GUI updates it on macOS.** The GUI copied the new `watchfire` / `watchfired` over the installed files in place; if one of them was running at the time (the daemon, or `watchfire mcp serve`), macOS killed every later run of it. The GUI now writes the new binary next to the old one and renames it into place. A CLI already in this state is repaired the next time the GUI offers to update it.
- **git works inside the Linux Landlock sandbox.** With `/` read-only git could not open `/dev/null` for writing, so every git command a sandboxed agent ran failed. The standard device nodes stay writable.
- **An agent that rewrites its task file no longer loses the daemon's bookkeeping** (branch, worktree, kind, source): those fields are restored before the finish action runs.
- **Chained and parallel tasks keep the sandbox the run was started with**; they previously fell back to `auto`.
- **A merge is refused while the checkout has uncommitted tracked changes**, instead of resetting them away.
- Deleting a project stops all of its agents.
- **The GUI's built-in terminal opens again in a development checkout.** node-pty 1.1.0 ships its macOS `spawn-helper` without the executable bit, so every shell failed with "posix_spawnp failed"; a post-install step restores it.
- **`npm run dev` starts this checkout's daemon** (`build/watchfired`) instead of a released `watchfired` found on PATH, which left the app under development talking to an older daemon.
- **Two sessions in the main checkout no longer swap transcripts.** They shared one session name and one folder, so a session that ended while another was still writing could be saved with the other's conversation. Each now carries its own name.
- **A Telegram `/session` prompt may begin with "stop".** `/session Stop the flaky retry loop` starts a session instead of answering with the stop usage text; `/session stop <slot>` is unchanged.
- **A session that fails to start no longer leaves its task behind.** The task created for it is moved to the trash instead of staying as a ready session with no agent.
- **The daemon no longer crashes when a project disappears under a running agent.** The task-done hook dereferenced a project that could no longer be loaded; it now reports the failure instead.
- **A data race in the TUI terminal is gone.** Switching sessions closed the terminal emulator while its reader was still running; the emulator is now reset in place.
- **The TUI's tab bar no longer disappears.** The view was one row taller than the terminal, so the header line with the tabs was scrolled off the top; a long branch name could also wrap it. The status bar could do the same: with an update notice next to the connection state, the key hints wrapped onto a second line. The view now fits exactly, the header and the status bar are always one line each, the branch name is cut to the space left, and the key hints shorten to whatever room the right side leaves.
- **The GUI follows a restarted daemon.** A daemon that comes back on a new port left open windows calling the old address, so every panel failed with "Failed to fetch" until the app was relaunched. Windows now reconnect when the main process reports the daemon is up.
- **Running the Go tests no longer raises a macOS "Keychain Not Found" dialog.** Tests use the file secret store instead of probing the OS keychain from a temporary home directory.

## [10.3.0] Torch

Two Linux desktop fixes: 10.2.0 crashed at launch on most distributions, and the app downloaded updates whatever the update settings said.

**If you are stuck on 10.2.0 on Linux:** it cannot launch, so it cannot update itself. Download the 10.3.0 AppImage or deb from the release page and install it by hand.

### Fixed

- **The Linux AppImage and deb launch again (#60).** 10.2.0 was built on a system with a newer glibc than most distributions have, so its terminal module could not load. The Linux app is now built on Debian 12, and the release fails if the result needs anything newer than glibc 2.36.
- **Updates respect your settings (#61).** "Check on startup", "Auto-download" and the check frequency were shown but never read. With "Auto-download" off, you only see that a version is available; nothing is fetched until you click Download. "Check Now" still checks on demand.

### Changed

- **A terminal module that cannot load no longer takes the whole app down.** Only the in-app terminal is unavailable, with the reason; the rest, including the updater, keeps working.

## [10.2.0] Torch

An agent waiting for your approval is no longer invisible: every surface shows the prompt, and Telegram lets you answer it (#58).

### Added

- **Approval prompts are detected.** When Claude Code stops on a permission request, a plan approval or a question with options, Watchfire shows it in the app, the TUI, the needs-attention list and MCP `get_agent_status`, with the full prompt and the options. It clears as soon as the prompt is answered anywhere. Watchfire never answers one itself.
- **Answer approval prompts from Telegram.** Each prompt is sent to every paired chat that is not muted, with a button per option. Tap one, or use `/approve`, `/deny` or `/answer <n> [text]`. A prompt that is no longer waiting is refused, and the message is updated to say who answered.

### Changed

- **Plain text is no longer typed at a session waiting on a prompt.** It would have accepted whichever option was highlighted. It is now used as the answer when the prompt takes free text, and refused otherwise.

### Fixed

- **Watch mode sends commands whole.** Multi-line and long commands were cut to their first line; they now arrive complete, split across messages when needed.
- **Splitting a very long line no longer produces a message Telegram rejects.**

## [10.1.0] Torch

Signing in again from Telegram works end to end, the Telegram bridge can be set up over MCP, and a skill teaches agents how to run Watchfire.

### Added

- **Telegram over MCP.** Four new tools: `telegram_status`, `telegram_configure`, `telegram_pair` and `telegram_unpair`. `--read-only` serves only the first. The bot token can be set but never read back; a token passed through a tool call stays in that conversation, so prefer the app or the TUI. The catalog grows from 18 to 22 tools.
- **A `watchfire` skill** (`.claude/skills/watchfire/SKILL.md`): how to run tasks, diagnose a stuck agent, set up Telegram and find every setting.

### Fixed

- **`/login` completes the sign-in.** It used to stop at Claude's "Press Enter to continue"; it now confirms, checks that the dialog closed, and reports who is signed in or that the code was rejected.
- **Sandboxed agents stay signed in.** The macOS sandbox blocked the way the keychain is saved, so a refreshed token was lost and the agent asked to log in again. Agents may now write to `~/Library/Keychains`; macOS still protects each stored secret.
- **`WATCHFIRE_SANDBOX_TRACE=1` no longer kills every sandboxed agent.**
- **`get_agent_screen` and scrollback no longer fail** after a character was split between two reads.
- **The agent's reply after `/login` arrives as a new message** instead of being added to an old one above. The same applies after any other command.
- **The sign-in link is no longer corrupted** by the text on the line below it.

## [10.0.4] Torch

### Fixed

- **Switching modes over a running chat always takes effect.** The app could restart chat in the moment between stopping the old agent and starting the new one, and `/wildfire` or any other mode failed with "timed out waiting for previous agent to stop".

## [10.0.3] Torch

### Added

- **`/login`: sign Claude in again from your phone.** When Claude's token is revoked, the agent stops with "Please run /login". The command sends you the sign-in link; send back the code and the session continues. A watched session that needs it tells you so.

## [10.0.2] Torch

### Fixed

- **Starting a mode from Telegram replaces the running agent instead of refusing**, like the app and the TUI do, and the reply says what was replaced. `/new` still never displaces a working agent. The MCP tools keep refusing.

## [10.0.1] Torch

### Fixed

- **Projects with a dot or underscore in their path get transcripts again.** Watch mode and session transcripts found nothing for them.

## [10.0.0] Torch

Supervise your projects from your phone. Pair a Telegram chat and just type to talk to an agent, follow its replies live, start and stop runs, and hear when something fails or finishes. The bridge only makes outgoing connections, and a one-time pairing code is the only way in.

### Added

- **Telegram bridge.** Set up in Settings → Integrations, in the TUI, or with `watchfire integrations add telegram`. The token is kept in the system keychain where there is one.
- **Pairing.** `watchfire telegram pair` or the settings show a code, link and QR that work once, for 10 minutes. Everyone else is ignored. A chat can be muted or revoked at any time.
- **Talk to your agents.** Plain text goes to the project's chat agent, which is started if nothing is running. A working agent is never interrupted by accident; the reply offers what you can do instead.
- **Watch mode, on by default.** The agent's replies and tool use stream to the chat, with the outcome at the end. During wildfire you get milestones instead: tasks created, started, merged or failed. `/watch off` turns it off.
- **Commands.** `/projects`, `/use`, `/status [all]`, `/tasks`, `/run <n>|all`, `/wildfire [off]`, `/generate`, `/plan`, `/new`, `/stop`, `/retry`, `/cancel`, `/screen`, `/say`, `/agent`, `/watch`, `/mute on|off`, `/help`.
- **Events.** Failed tasks, finished runs and the weekly digest are sent to paired chats.
- **Quick add.** Paste a list and each top-level bullet becomes a task; `AC:` lines become acceptance criteria. In the app, with `A` in the TUI, or with `watchfire task quick`.
- **Retrofit the definition.** An agent folds the tasks finished since last time into the project definition, then offers to archive them. In the app, with `r` on the TUI's Definition tab, or with `watchfire definition retrofit`.
- **Fleet insights by day, week or month**, with an option to compare tasks with lines of code.
- **The running task has its own line** in the project header, with Stop next to it.

### Changed

- **Project settings are always reachable**, from the gear in the header or Cmd/Ctrl+comma, and the project tabs are regrouped.
- **The dashboard opens as a list** unless you chose the grid.
- **A project with a live chat counts as working** in the tray, dashboard and mini monitor.

### Fixed

- **Slack and Discord commands work in production.** They had only ever been connected in tests.
- **Opening the app no longer ends a Run All or wildfire** by starting a chat between two tasks.
- **Claude's folder-trust dialog no longer stalls a new project.** Watchfire accepts it once per session, and shows an issue if it comes back.
- **Folders the sandbox blocks say so (#17).** Adding a project under Desktop, Documents or Downloads explains the problem instead of failing with "unexpected error".
- **The in-app terminal starts a login shell (#32)**, so your PATH is complete.
- **The needs-attention panel keeps listening** to agents that start after the window opens.
- **Watch mode no longer replays an old session**, and an answer arrives after its question instead of being added to the previous one.
- **The app shows its real version**, and the black bar above Settings is gone.

## [9.4.0] Firestorm

### Fixed

- **Icons render in the app's terminals (#50).** File, git and powerline icons showed as empty boxes unless you had one of six fonts; an icon font now ships with the app.
- **Notifications can be opened and marked as read (#49).** Clicking one opens its project or digest, "Mark all read" clears the rest, and the bell counts only unread ones.

## [9.3.0] Firestorm

### Fixed

- **Agent home folders are cleaned up (#47).** Every session with Codex, Copilot, Cursor, Gemini or opencode left a folder under `~/.watchfire` forever. It is now removed when the session ends, and deleting a project removes the ones it left. Logs and insights are kept.

## [9.2.0] Firestorm

### Added

- **The fleet charts show numbers**: peak and total tasks, lines changed and agent count, always visible.
- **Hover cards** with the split between succeeded and failed tasks, lines changed, and each agent's share, success rate and average duration.

### Fixed

- **List rows show task counts while an agent is working**, as the grid already did.
- **Lines shipped appear for every active project**, not only the top five. Leaderboards say how many more there are.
- **Fleet insights are recomputed after an upgrade** instead of serving old cached numbers.

## [9.1.0] Firestorm

### Fixed

- **Insights no longer show zeros.** Tasks finished by an agent never got a completion time, and every total depends on it. They do now, and earlier tasks are counted from the best time on record without rewriting their files.

## [9.0.0] Firestorm

Watchfire can now be driven by other agents. `watchfire mcp serve` gives any MCP client (Claude Code, Codex, Gemini CLI, opencode, Copilot CLI or your own) the tools to plan work, run it in sandboxed worktrees, and review the result: `create_task` → `run_task` → `wait_for_task` → `get_task` → `get_task_diff`.

### Added

- **MCP server with 18 tools**, for all registered projects: list and inspect projects; create, change and delete tasks; run one task, all tasks or wildfire; wait, stop, and read the diff, screen, logs and insights. Deleting is reversible, and starting never replaces an agent that is already running.
- **Local only.** The server talks over standard input and output and never opens a port.
- **`--read-only`** serves only the 8 tools that look and never change anything.
- **One-step setup.** `watchfire mcp install [client]`, or the MCP section in the settings of the app and the TUI. Existing configuration is merged, never overwritten; when it cannot be, you get the lines to paste.
- **Broken task files are reported** in `watchfire task list` and the TUI, with the reason.

### Changed

- **Task files are checked before they are written**, so Watchfire cannot save one it cannot read back, and agents are told to create tasks through the CLI.

### Fixed

- **Tasks no longer disappear because of a colon in their title.** Such a file was skipped with only a line in the log.

## [8.0.0] Inferno

Work on several projects at once: every project gets its own window, the dashboard shows what needs you across all of them, and insights measure what the agents shipped.

### Added

- **A window per project.** Open one from the dashboard, the sidebar, or with Cmd/Ctrl-click. Windows remember their place and reopen at the next launch. Cmd/Ctrl+N opens the dashboard, Cmd/Ctrl+Shift+] and [ switch windows, and only one copy of the app can run.
- **Needs attention.** The dashboard lists failed tasks, failed merges and agents that are signed out or rate limited, across all projects. Click one to go to it.
- **Mini monitor.** A small window that stays on top and shows what every project is doing (Cmd/Ctrl+Shift+M).
- **Wildfire in the app**, with a confirmation before it starts and its phase shown live, on the dashboard too.
- **A Markdown editor (#22)** with toolbar and preview for the definition and for task prompts and acceptance criteria.
- **Code output in insights.** Commits, files, lines added and removed and merges, per task, project and agent, in the app, the CSV and Markdown exports and the weekly digest. Tasks from before 8.0 have no code numbers, and the totals say how many they cover.

### Changed

- **The project view puts the chat first**, on the left, with tasks, definition, insights and settings on the right.
- **Clicking a tray item or notification opens the window of its project.**

### Fixed

- **A notification appears and sounds once**, however many windows are open.
- **Terminal output stays in its own window**, and closing a window ends only its terminals.

## [7.4.0] Forge

Wildfire could stop with a ready task waiting. This release fixes the three causes, and the runaway log that hid them.

### Added

- **`WATCHFIRE_DEBUG`** turns on detailed file-watcher logging.

### Changed

- **Each project has its own daemon log**, at `~/.watchfire/logs/<project_id>/daemon.log`. The global one is small and limited to about 64 MB.

### Fixed

- **The daemon log no longer feeds itself.** Every line written caused another, filling the disk and hiding everything else.
- **An oversized log from an older version is trimmed at the first start.**
- **An agent that fails to start no longer strands its task.** The task stays ready and you are notified.
- **An agent that only mentions rate limits or tokens is no longer taken for one that hit them.**

## [7.3.0] Forge

### Added

- **Focus chat** hides the center column so the chat gets the full width; also by double-clicking the divider. Remembered per project.
- **The version is shown under the logo** in the sidebar.

### Fixed

- **The daemon log is limited in size**, to about 1 GB in total. One user's had reached 300 GB.

## [7.2.1] Forge

### Fixed

- **Generated tasks with a colon in the title are no longer lost.** Agents are now told how to quote titles.
- **The daemon keeps a log** at `~/.watchfire/daemon.log`, also when the app started it.

## [7.2.0] Forge

### Fixed

- **Wildfire no longer stops after generating tasks with an empty timestamp.** Empty timestamps are accepted, and one unreadable task file no longer blocks the others.

## [7.1.0] Forge

### Fixed

- **Generate, Plan, Run All and Wildfire start reliably from the app.** They could fall back to chat, or fail with "timed out waiting for previous agent to stop".
- **The app's chat terminal is stable again.** No more broken lines while typing, repeated "[Agent stopped]" messages, stacked banners or missing first prompts.

## [7.0.0] Forge

Put tasks in the order you want them done.

### Added

- **Reorder tasks** by dragging in the app, or with `Shift+↑/↓` in the TUI.

### Fixed

- **Tasks run in order, oldest first.** Run All and wildfire went through the queue backwards. New tasks join at the end.
- **"Open in IDE" finds your editor** when the app was started from Finder or the Dock.
- **The chat terminal no longer jumps to the top while you scroll**, and keeps 10,000 lines instead of 1,000.

## [6.0.0] Phoenix

Fixes a bug that could empty `project.yaml`, adds Cursor, and gives the TUI most of what only the app had.

### Added

- **Cursor Agent CLI** as a sixth agent (#34).
- **Project settings in the TUI, with sections and search**: general, automation, notifications, integrations, metadata, secrets and danger zone.
- **Notification overrides per project**: which events notify you, and quiet hours.
- **Integrations per project**: GitHub pull requests, Slack channel and Discord server.
- **Danger zone**: archive a project, give it a new ID, reset its numbering, prune merged branches, or unregister it. Each asks first.
- **Trash in the TUI** (`D`): restore tasks or delete them for good. A task whose branch is not merged cannot be deleted for good.
- **Edit the definition in your editor** from the TUI (`e`).
- **Branches in the TUI** (`Ctrl+B`): list, merge, delete and prune.
- **Text selection in the TUI** (`Ctrl+T`) hands the mouse back to your terminal.
- **Real scrollback in the TUI's agent pane**, up to 5,000 lines.

### Changed

- **A project's notification settings win over the global ones.** Its quiet hours replace the global ones; muting a project still silences everything.

### Fixed

- **`project.yaml` can no longer be emptied.** Two writes at the wrong moment could replace it, and the global project list, with blank values. Files are now replaced in one step, and a blank one is refused.
- **Only one daemon can run.** Two started at the same time both stayed up, with two tray icons.
- **The TUI draws Claude Code correctly**, with the input at the bottom, and no longer hangs when the agent queries the terminal.
- **The first output of a session is no longer delivered twice.**
- **Scrolling fast no longer types stray characters into the agent's input.**
- **The mouse wheel scrolls the panel under the cursor**, and `Shift+↑/↓` scrolls by line.

### Migration

- Existing project files load unchanged.
- `~/.watchfire/daemon.lock` is permanent; do not delete it while a daemon runs.
- Cursor needs `cursor-agent` on your PATH, or its path in the settings.

## [5.0.0] Flare

Completes the inbound integrations started in Beacon, and makes Run All say why it stopped.

### Added

- **Merging a pull request on GitHub marks its task done** and notifies you.
- **Slack commands**: `/watchfire status`, `retry` and `cancel`, as in Discord.
- **Connect Slack and Discord by signing in** instead of pasting secrets. The old way still works.
- **GitHub Enterprise, GitLab and Bitbucket** merges are recognised too.
- **Rate limiting** for incoming requests: 30 a minute per address by default, 0 to turn it off.
- **Buttons on Slack failure messages**: retry, cancel with a reason, or view in Watchfire.
- **Discord commands register by themselves** when the bot joins a server.
- **Settings are split into categories with search**, in the app and the TUI.

### Fixed

- **Run All says why it stopped.** When a merge failed the queue just ended; the task now carries the reason and you are notified.
- **Switching projects no longer restarts or redraws the chat several times.**
- **Failure reasons are visible** in the task list, and a finished task opens on its changes.

### Migration

- Everything is additive. GitLab and Bitbucket stay inactive until their secret is set; for GitHub Enterprise set the project's `github_host`.

## [4.0.0] Beacon

See at a glance what every project is doing, hear about it when it matters, and look back at what was done.

### Added

- **Live dashboard.** Counts of working, waiting and idle projects; filters; a grid or list layout; and per project the current task, time running, last activity, last terminal line and open shells. Projects with failed tasks stand out.
- **Notifications** when a task fails or a run finishes, with sounds, volume, quiet hours and mute per project.
- **Weekly digest**, saved under `~/.watchfire/digests/`. Off by default.
- **Tray menu** with what needs attention, what is working and what is idle; clicking takes you there.
- **Diff viewer** for a task's changes, before and after the merge, in the app and the TUI (`d`).
- **Insights** per project and across all of them: tasks per day, agents, durations, tokens and cost, for 7, 30 or 90 days or all time. `watchfire metrics backfill` covers earlier tasks.
- **Export** a report as CSV or Markdown.
- **Webhooks, Slack and Discord** receive the same events. Webhooks are signed, failed deliveries are retried, and secrets are kept in the system keychain where there is one.
- **GitHub pull requests instead of local merges**, per project. Needs a signed-in `gh`; without it Watchfire merges locally.
- **Commands from Discord**: `status`, `retry` and `cancel`, over a small web server that listens only on your machine by default and verifies every request.
- **Settings for all integrations** in the app and the TUI, and `watchfire integrations list|test`.

### Changed

- **Projects are sorted by activity**: needs attention, working, has ready tasks, idle.

### Fixed

- **Switching projects no longer ends the shells in the bottom panel.**
- **The in-app terminal finds tools installed with pnpm, volta or fnm (#32)**, and you can choose its shell.

### Migration

- Everything is additive. Notifications are on by default; nothing is sent to other services, and nothing listens for requests, until you set it up.

### Known issues

- Merging a pull request on GitHub does not update its task yet, and commands do not work from Slack yet. Both arrived in 5.0.0.

## [3.0.0] Blaze

### Added

- **GitHub Copilot CLI** as a fifth agent, selectable per project or per task. It reuses your existing login and MCP configuration.

### Fixed

- **`watchfire update` works on Linux when `/tmp` is a separate filesystem (#25).**
- **The task list keeps its order in projects with many tasks (#28).**
- **The app no longer offers to update the CLI at every launch (#30).**
- **A newly installed agent shows up in the pickers right away (#29)**; agents that are missing are marked "not installed" instead of hidden.

### Migration

- Existing projects and tasks are unaffected. To use Copilot, set the project's `default_agent` or a task's `agent` to `copilot`.

## [2.0.1] Spark

### Fixed

- **Work an agent forgot to commit is no longer lost.** Watchfire saw no commits, skipped the merge and deleted the worktree. It now commits whatever is there before merging
- **Codex is reminded to commit** before it marks a task done

## [2.0.0] Spark

### Added

- **Pluggable agents** — any command-line coding agent can be added to Watchfire
- **OpenAI Codex**, selectable per project
- **opencode** (https://opencode.ai), selectable per project
- **Gemini CLI** (https://github.com/google-gemini/gemini-cli), selectable per project
- **Agent picker in `watchfire init`** — init wizard prompts for the coding agent to use, seeding `project.default_agent` in `project.yaml`
- **Agent selector in project settings (TUI)** — settings tab exposes a backend picker so the agent can be switched after init
- **Agent selector in project settings (GUI)** — the same choice in the app
- **Global settings UI for agent paths** — new settings overlay for registering custom binary paths per backend and choosing the global default agent, including an "Ask per project" option that forces `watchfire init` to prompt every time
- **Per-task agent** — a task can use a different agent than its project (`agent` in the task file, the TUI task form or the app's task window). Leave it empty for the project default
- **Agent badge on task lists** — shown when a task uses a different agent than its project
- **Isolated agent configuration** — Codex, opencode and Gemini get Watchfire's instructions per session, while your own login and settings are reused and left alone
- **Codex, opencode and Gemini transcripts in the log viewer**, in the same format as Claude Code's

### Changed

- **How the agent is chosen** — the task's agent, then the project's, then the global default, then Claude Code

### Fixed

- **Agents started from the app use your own subscription.** The app passed them an incomplete PATH, and Claude Code reported "You're out of extra usage" for tasks, Run All and wildfire
- **The app no longer opens a blank window on macOS**, and a start-up error is now shown in the window

### Migration

- Existing projects without `default_agent` continue to use Claude Code — no action required
- Existing tasks without an `agent` field continue to use the project default — no action required
- Custom `codex`, `opencode`, and `gemini` binary paths can be configured via the new global settings UI or by hand in `~/.watchfire/settings.yaml`

## [1.0.0] Ember

### Added

- **JSONL transcript logs** — session logs now capture Claude Code's structured JSONL transcripts (`~/.claude/projects/`) instead of raw PTY scrollback, producing clean readable User/Assistant conversation logs
- **Transcript auto-discovery** — daemon locates Claude Code's transcript files by matching session names and copies them to `~/.watchfire/logs/` alongside the existing `.log` file

### Changed

- **Log viewer** — TUI and GUI now display formatted conversation transcripts (User/Assistant messages, tool call summaries) instead of garbled terminal output; falls back to PTY scrollback when no transcript is available

### Fixed

- **Agent restart loop** — wildfire/start-all now stops after 3 consecutive restarts of the same task and transitions to chat mode, preventing infinite loops on rate limits, crashes, or auth expiry
- **Sandbox blocks ~/Desktop projects** (#17) — macOS Seatbelt sandbox no longer denies read access to protected directories (Desktop, Documents, Downloads, etc.) when the project is located inside one of them
- **TUI task list scroll with 100+ tasks** (#18) — fixed height accounting for section header blank lines and scroll indicators that caused the last few tasks to be invisible
- **Install script "tmp_dir: unbound variable"** (#20) — moved temp directory variable to global scope so the cleanup trap can access it after function returns
- **Desktop always thinks CLI tools are outdated** (#21) — version check now strips ANSI escape codes before parsing and logs the actual error when the CLI binary can't be executed
- **Can't edit already created tasks in GUI** (#23) — task editor no longer resets form contents when background polling refreshes the task list
- **Duplicate terminal headers in GUI** — Chat panel no longer accumulates repeated Claude Code banners when switching projects or during wildfire phase transitions; terminal is properly cleared before each new subscription, and raw output subscriptions use their own abort map instead of colliding with screen subscriptions

## [0.9.0] Ember

### Added

- **Linux GUI** — AppImage and `.deb` packages for x64 Linux, built in GitHub Actions on `ubuntu-latest`. Bundled CLI + daemon binaries installed to `~/.local/bin` on first launch with `pkexec` fallback for admin privileges.
- **Windows GUI** — NSIS installer (`Watchfire-Setup-x.y.z.exe`) for x64 Windows, built in GitHub Actions on `windows-latest`. Bundled CLI + daemon binaries installed to `%LOCALAPPDATA%\Watchfire` on first launch with PowerShell elevation fallback.
- **Cross-platform auto-update for GUI** — `electron-updater` now checks `latest-linux.yml` (Linux) and `latest.yml` (Windows) in addition to `latest-mac.yml` (macOS). All three update manifests are generated and uploaded as release artifacts.
- **Linux GUI CI verification** — `gui-build-linux` job in CI workflow verifies Electron builds on `ubuntu-latest` on every PR.

### Changed

- **CLI installer is cross-platform** — `cli-installer.ts` detects OS and uses platform-appropriate install directories (`/usr/local/bin` on macOS, `~/.local/bin` on Linux, `%LOCALAPPDATA%\Watchfire` on Windows) with platform-specific privilege elevation (`osascript`, `pkexec`, PowerShell)
- **Window chrome adapts to platform** — macOS uses `hiddenInset` title bar with traffic lights; Linux and Windows use native window frames
- **electron-builder.yml** — added `linux` (AppImage + deb) and `win` (NSIS) targets with platform-specific `extraResources` for correct binary bundling (`.exe` on Windows)
- **Release workflow** — added `build-gui-linux` and `build-gui-windows` jobs; release job collects AppImage, deb, NSIS exe, and all update YAMLs as assets

## [0.8.0] Ember

### Fixed

- `watchfire update` now works on Windows — `stopDaemonForUpdate` uses `Kill()` instead of `SIGTERM`
- `findDaemonBinary()` handles Windows `.exe` extension correctly (was producing `watchfire.exed`)
- Build directory fallback uses platform-appropriate binary name

## [0.7.0] Ember

### Added

- **Linux and Windows binaries in GitHub Releases** — release workflow now builds amd64 + arm64 for darwin, linux, and windows (6 platform targets total)
- **Cross-platform CI** — CI workflow verifies builds on macOS, Linux, and Windows
- **Install scripts** — `scripts/install.sh` (macOS/Linux) and `scripts/install.ps1` (Windows) for one-line installation from GitHub Releases
- **README.md** — updated with install instructions for all three platforms
- **No-CGO tray fallback** — daemon runs headless when built without CGO (enables Linux/Windows cross-compilation)

## [0.6.0] Ember

### Added

- `watchfire chat` CLI command — dedicated command to start an interactive chat session with full project context
- **Cross-platform sandbox abstraction** — shared `SandboxPolicy` with platform-specific backends: macOS Seatbelt, Linux Landlock (kernel 5.13+) / bubblewrap (fallback)
- **Landlock sandbox** (Linux) — zero-dependency kernel-based sandboxing using `go-landlock`, daemon re-invokes itself as helper to apply restrictions before exec
- **Bubblewrap sandbox** (Linux) — namespace-based isolation with read-only root, writable project dir, hidden credential dirs
- `--sandbox <backend>` and `--no-sandbox` CLI flags on `run`, `chat`, `plan`, `generate`, `wildfire` commands
- Sandbox backend configurable per-project (`project.yaml`) and globally (`settings.yaml`)
- System tray icon abstraction for Linux — `setTrayIcon()` helper dispatches between macOS template icons and Linux standard icons
- **Windows build support** — CLI and daemon compile and run on Windows (unsandboxed, no POSIX signal dependencies)
- **Windows notifications** — toast notifications via `beeep` library
- Platform-aware updater asset names — supports `watchfire-<os>-<arch>[.exe]` format

### Fixed

- Agent chaining not stopping on auth (401) or rate-limit (429) errors — start-all/wildfire mode now checks for active issues before spawning the next agent
- Linux notification double-close bug — `notify_linux.go` now properly handles file close errors

### Changed

- Default sandbox changed from `"sandbox-exec"` to `"auto"` — platform auto-detects best backend
- Sandbox setting priority: CLI flag > project setting > global default

## [0.5.0] Ember

### Added

- Integrated terminal in the GUI — footer bar that expands into a resizable bottom panel with tabbed shell sessions via node-pty, Cmd+` toggle, Nerd Font support
- Version display in system tray menu below "Watchfire Daemon" header for easy version identification

### Fixed

- Status indicator dots in sidebar/dashboard now only pulse for projects with an autonomous agent (task, wildfire, start-all) — chat mode no longer triggers pulsing
- Dashboard project card X button overlapping chevron arrow on hover
- GUI crash ("Object has been destroyed") when PTY emits data after BrowserWindow is closed — `onData`/`onExit` callbacks now check `isDestroyed()` before sending IPC messages

## [0.4.0] Ember

### Fixed

- Daemon crash (exit code 2) when macOS notification fires outside `.app` bundle — `hasAppBundle()` pre-check and `@try/@catch` prevent `NSInternalInconsistencyException`
- Agent subprocess inheriting `CLAUDECODE` env var — stripped from child process environment to prevent Claude Code nesting issues
- Project color not updating in sidebar/dashboard after changing in settings — optimistic local store update now re-renders immediately
- Tasks not updating in GUI when chat agent creates them on disk — removed flawed shallow comparison that suppressed store updates from protobuf-es objects
- CLI wildfire/start-all crashing with "stream error: no agent running" during task transitions — stream errors are now handled gracefully in chaining mode
- System tray concurrent update crashes — serialized Cocoa API calls through a single goroutine with debouncing
- Agent manager deadlock when `onChangeFn` calls `ListAgents()` during state persist — moved callback to a goroutine

## [0.3.0] Ember

### Added

- Daemon health check (`Ping` RPC) for lightweight connection verification

### Fixed

- Daemon startup race condition — `daemon.yaml` is now written only after the gRPC server is accepting connections, eliminating "connection refused" errors on startup
- GUI no longer shows "Failed to fetch" when starting tasks immediately after daemon launch
- TUI no longer shows "connection refused" on first connect attempt
- GUI settings page (and all views) no longer vanish during brief daemon disconnects — disconnect message now shows as an overlay
- CLI and GUI daemon startup now verify port readiness before proceeding

## [0.2.0] Ember

### Added

- Agent memory file (`.watchfire/memory.md`) — agents can persist project-specific knowledge (conventions, preferences, patterns) across sessions

### Changed

- Removed configurable "default branch" setting — tasks now merge into whatever branch is currently checked out in the project root

### Fixed

- macOS notifications now display the Watchfire icon instead of a generic system icon
- GUI terminal no longer duplicates output in an infinite loop when an agent stops

## [0.1.3] Ember

### Fixed

- Homebrew Cask download URL now includes `-universal` suffix to match the actual DMG release asset name, fixing `brew install --cask watchfire`
- GUI now polls tasks and agent status continuously so the interface updates when task files change
- GUI project settings color changes now apply immediately without needing a restart

## [0.1.2] Ember

### Fixed

- GUI auto-updater no longer fails with `ENOENT: app-update.yml` — the `--prepackaged` electron-builder flag skips generating this file; it is now created explicitly in the build workflow

## [0.1.1] Ember

### Fixed

- GUI now detects Homebrew-installed binaries in `/opt/homebrew/bin/` on Apple Silicon Macs
- CLI installer checks both `/opt/homebrew/bin` and `/usr/local/bin` before prompting to install
- Daemon discovery finds `watchfired` in Homebrew prefix when Electron's PATH is limited

## [0.1.0] Ember

Watchfire orchestrates coding agent sessions (starting with Claude Code) based on project specs and tasks. Define what you want built, break it into tasks (or have agents do it), and let agents work through them autonomously — with full visibility into what's happening. Or just turn on wildfire mode and let your agents do it all for you.

### Daemon (`watchfired`)

The always-on backend that manages everything:

- **Agent orchestration** — Spawns coding agents in sandboxed PTYs with terminal emulation, one task per project, multiple projects in parallel
- **Git worktree isolation** — Each task runs in its own worktree (`watchfire/<task_number>`), auto-merged back on completion with conflict detection
- **macOS sandbox** — Agents run inside `sandbox-exec` with restricted filesystem/network access
- **File watching** — Real-time detection of task completion and phase signals via fsnotify, with polling fallback for reliability
- **Session logs** — Agent sessions logged to `~/.watchfire/logs/` with JSONL transcripts from Claude Code (clean conversation format) and PTY scrollback fallback
- **System tray** — Menu bar icon showing daemon status, active agents with colored project dots, and quick stop/quit actions
- **Secrets folder** — `.watchfire/secrets/instructions.md` for providing agents with external service credentials and setup instructions, injected into the system prompt
- **Issue detection** — Monitors agent output for auth errors (401, expired tokens) and rate limits (429), with real-time notifications to clients
- **gRPC + gRPC-Web** — Single port serves both native gRPC (CLI/TUI) and gRPC-Web (Electron GUI)
- **Auto-discovery** — Writes connection info to `~/.watchfire/daemon.yaml` so clients find it automatically

### CLI (`watchfire`)

Project-scoped command-line interface:

- `watchfire init` — Initialize a project (git setup, `.watchfire/` structure, `.gitignore`, interactive config)
- `watchfire task add|list|edit|delete|restore` — Full task CRUD with soft delete/restore
- `watchfire definition` — Edit project definition in `$EDITOR`
- `watchfire settings` — Configure project settings interactively
- `watchfire agent start [task|all]` — Start agent in chat, single-task, or run-all-ready mode
- `watchfire agent wildfire` — Autonomous three-phase loop: execute ready tasks → refine drafts → generate new tasks → repeat
- `watchfire agent generate definition|tasks` — One-shot generation commands
- `watchfire daemon start|status|stop` — Daemon lifecycle management
- `watchfire update` — Self-update from GitHub Releases
- **Terminal attach** — Raw PTY streaming with resize handling and Ctrl+C forwarding
- **Self-healing project index** — Auto-registers projects, updates moved paths, reactivates archived projects

### TUI (`watchfire` with no args)

Interactive split-view terminal interface:

- **Split layout** — Task list (left) + agent terminal (right) with draggable divider
- **Left panel tabs** — Tasks (grouped by status), Definition (read-only + `$EDITOR`), Settings (inline form)
- **Right panel tabs** — Chat (live agent terminal), Logs (session history viewer)
- **Agent modes** — Chat, task, start-all, and wildfire with phase display (Execute/Refine/Generate)
- **Issue banners** — Auth required and rate limit detection with recovery guidance
- **Keyboard navigation** — Vim-style (`j/k`), arrows, tab switching (`1/2/3`), panel focus (`Tab`)
- **Mouse support** — Click to focus/select, scroll, drag divider to resize
- **Task management** — Add, edit, status transitions (draft/ready/done), soft delete — all from the keyboard
- **Auto-reconnect** — Reconnects to daemon on disconnect with status indicator
- **Help overlay** — `Ctrl+h` for full keybinding reference

### GUI (Electron)

Multi-project desktop application:

- **Dashboard** — Project cards with task counts, status dots, active task display
- **Project view** — Tasks, Definition, Secrets, Trash, Settings tabs with collapsible right panel (Chat, Branches, Logs)
- **Add Project wizard** — Three-step flow: project info → git config → definition
- **Branch management** — View, merge, delete, and bulk-manage worktree branches
- **Remove project** — Unregister projects from sidebar context menu, dashboard card, or settings tab (stops agents, no files deleted)
- **Agent terminal** — Live streaming via gRPC-Web with input support
- **Global settings** — Defaults, appearance (system/light/dark theme), agent path config, update preferences
- **Daemon lifecycle** — Auto-restarts daemon if it dies, handles binary updates gracefully

### Agent Modes

| Mode | Description |
|------|-------------|
| **Chat** | Free-form conversation with the agent at project root |
| **Task** | Work on a specific task in an isolated worktree |
| **Start All** | Run all ready tasks in sequence, one at a time |
| **Wildfire** | Fully autonomous loop: execute → refine → generate → repeat until done |
| **Generate Definition** | One-shot: agent analyzes codebase and writes project definition |
| **Generate Tasks** | One-shot: agent reads definition and creates task files |

### Task Lifecycle

```
draft → ready → done (success ✓ or failure ✗)
```

- Tasks are YAML files in `.watchfire/tasks/`
- Agents detect completion by writing `status: done` to the task file
- Daemon auto-merges the worktree branch, cleans up, and chains to the next task
- Merge conflicts abort the chain to prevent cascading failures

### Build & Distribution

- **macOS DMG** — Universal binary (arm64 + amd64) with GUI, CLI, and daemon bundled
- **Code signing & notarization** — Developer ID certificate with hardened runtime
- **Homebrew** — `brew tap watchfire/tap && brew install watchfire`
- **Auto-update** — GUI via `electron-updater`, CLI via `watchfire update`, daemon checks on startup
- **CI/CD** — GitHub Actions: lint, test, build matrix (arm64/amd64), sign, notarize, draft release
