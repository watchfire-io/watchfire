// v11 — sessions from Telegram: /sessions lists the active project's
// sessions the way the GUI's Sessions tab does (interactive vs automated,
// main checkout vs worktree), and /session starts or stops one.
//
// This file only starts, stops and lists sessions through the
// SessionController seam. It never writes to a PTY: the watch relay, /say,
// /screen and the approval prompts still follow the project's MAIN agent
// (the primary slot) only, so a session started here is driven from the
// GUI, TUI or CLI.

package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Workspaces a session can work in.
const (
	sessionWorkspaceMain     = "main"
	sessionWorkspaceWorktree = "worktree"
)

// SessionInfo is one row of a project's session list.
type SessionInfo struct {
	// SessionID is "" for the project's main agent and for work that has
	// no agent running.
	SessionID   string
	Slot        int
	Title       string
	Mode        string
	TaskNumber  int
	Workspace   string // "main" | "worktree"
	Branch      string
	Interactive bool   // a person chats with it; false = automated
	State       string // "running" | "needs_input" | "ready_to_finish"
	Agent       string
	Running     bool
}

// SessionController is the seam /sessions and /session act through.
type SessionController interface {
	// ListSessions returns every session of the project: running agents
	// and finished work waiting for a finish action.
	ListSessions(projectID string) ([]SessionInfo, error)
	// StartSession starts an interactive session alongside whatever the
	// project is running. workspace is "main" or "worktree".
	StartSession(ctx context.Context, projectID, workspace, prompt string) (SessionInfo, error)
	// StopSession stops the session running in the given slot. The
	// project's main agent (no session id) is refused — that is /stop.
	StopSession(projectID string, slot int) (SessionInfo, error)
}

// SetSessionController wires the session seam in. Call before Run. A
// bridge without one answers /sessions and /session with a clear reply.
func (b *Bridge) SetSessionController(c SessionController) {
	b.sessionCtl = c
}

func (b *Bridge) requireSessionController(ctx context.Context, chatID int64) bool {
	if b.sessionCtl == nil {
		b.reply(ctx, chatID, "Sessions are not wired up on this daemon.")
		return false
	}
	return true
}

// cmdSessions lists the active project's sessions in two groups.
func (b *Bridge) cmdSessions(ctx context.Context, chatID int64) {
	if !b.requireSessionController(ctx, chatID) {
		return
	}
	projectID, ok := b.chatProject(ctx, chatID)
	if !ok {
		return
	}
	sessions, err := b.sessionCtl.ListSessions(projectID)
	if err != nil {
		b.reply(ctx, chatID, "Failed to list sessions: "+EscapeHTML(err.Error()))
		return
	}
	b.reply(ctx, chatID, sessionsHTML(sessions))
}

// sessionsHTML renders the session list: interactive first, then
// automated, each row with its state, workspace and agent.
func sessionsHTML(sessions []SessionInfo) string {
	var interactive, automated []SessionInfo
	for i := range sessions {
		if sessions[i].Interactive {
			interactive = append(interactive, sessions[i])
		} else {
			automated = append(automated, sessions[i])
		}
	}
	lines := []string{"<b>Sessions</b>"}
	group := func(title, empty string, rows []SessionInfo) {
		lines = append(lines, "", fmt.Sprintf("<b>%s</b> (%d)", title, len(rows)))
		if len(rows) == 0 {
			lines = append(lines, "<i>"+empty+"</i>")
			return
		}
		for i := range rows {
			lines = append(lines, sessionRowHTML(rows[i]))
		}
	}
	group("Interactive", "None — /session &lt;prompt&gt; starts one.", interactive)
	group("Automated", "None — /run, /run all and /wildfire start these.", automated)
	lines = append(lines, "",
		"<i>/session [main|worktree] &lt;prompt&gt; — start one · /session stop &lt;slot&gt; — stop one. Watch, /say and /screen follow the main agent.</i>")
	return strings.Join(lines, "\n")
}

func sessionRowHTML(s SessionInfo) string {
	icon := "🟢"
	switch s.State {
	case "needs_input":
		icon = "⏸"
	case "ready_to_finish":
		icon = "✅"
	}
	title := s.Title
	if title == "" {
		title = s.Mode
	}
	if s.TaskNumber > 0 {
		title = fmt.Sprintf("#%04d %s", s.TaskNumber, title)
	}
	where := "main checkout"
	if s.Workspace != sessionWorkspaceMain {
		where = "worktree"
		if s.Branch != "" {
			where = s.Branch
		}
	}
	parts := []string{EscapeHTML(where)}
	switch {
	case s.State == "needs_input":
		parts = append(parts, "needs you")
	case !s.Running:
		parts = append(parts, "ready to finish")
	}
	if s.Agent != "" {
		parts = append(parts, EscapeHTML(s.Agent))
	}
	switch {
	case s.Running && s.SessionID == "":
		parts = append(parts, "main agent")
	case s.Running && s.Slot > 0:
		parts = append(parts, "slot "+strconv.Itoa(s.Slot))
	}
	return icon + " <b>" + EscapeHTML(title) + "</b> — " + strings.Join(parts, " · ")
}

// parseSessionArgs splits the remainder of /session into a workspace and
// a prompt. A leading "main" or "worktree" picks the workspace; without
// one the session gets its own worktree.
func parseSessionArgs(rest string) (workspace, prompt string) {
	rest = strings.TrimSpace(rest)
	first, tail, _ := strings.Cut(rest, " ")
	switch strings.ToLower(first) {
	case sessionWorkspaceMain:
		return sessionWorkspaceMain, strings.TrimSpace(tail)
	case sessionWorkspaceWorktree:
		return sessionWorkspaceWorktree, strings.TrimSpace(tail)
	}
	return sessionWorkspaceWorktree, rest
}

const sessionUsage = "Usage: /session [main|worktree] &lt;prompt&gt; — start an interactive session (its own worktree unless you say main) · /session stop &lt;slot&gt; — stop one (slots are in /sessions)."

// cmdSession starts an interactive session with a prompt, or stops one.
// rest is the verbatim remainder of the message, so a multi-line prompt
// keeps its shape.
func (b *Bridge) cmdSession(ctx context.Context, chatID int64, rest string) {
	if !b.requireSessionController(ctx, chatID) {
		return
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		b.reply(ctx, chatID, sessionUsage)
		return
	}
	projectID, ok := b.chatProject(ctx, chatID)
	if !ok {
		return
	}

	// "stop" is the verb on its own or followed by one word (the slot); a
	// longer remainder is a prompt that happens to begin with the word
	// ("Stop the flaky retry loop…").
	first, tail, _ := strings.Cut(rest, " ")
	tail = strings.TrimSpace(tail)
	slot, convErr := strconv.Atoi(tail)
	if strings.EqualFold(first, "stop") && len(strings.Fields(tail)) <= 1 {
		if convErr != nil || slot <= 0 {
			b.reply(ctx, chatID, "Usage: /session stop &lt;slot&gt; — the slot number is in /sessions.")
			return
		}
		stopped, err := b.sessionCtl.StopSession(projectID, slot)
		if err != nil {
			b.reply(ctx, chatID, "Failed to stop the session: "+EscapeHTML(err.Error()))
			return
		}
		msg := "🛑 Stopped session: <b>" + EscapeHTML(stopped.Title) + "</b>."
		if stopped.Workspace != sessionWorkspaceMain {
			msg += " Its branch and worktree are kept — finish it from the GUI, TUI or <code>watchfire session finish</code>."
		}
		b.reply(ctx, chatID, msg)
		return
	}

	workspace, prompt := parseSessionArgs(rest)
	if prompt == "" {
		// Nobody can type into it from here, so an empty session would
		// just sit idle.
		b.reply(ctx, chatID, "Give the session something to do: /session "+workspace+" &lt;prompt&gt;.")
		return
	}
	started, err := b.sessionCtl.StartSession(ctx, projectID, workspace, prompt)
	if err != nil {
		b.reply(ctx, chatID, "Failed to start the session: "+EscapeHTML(err.Error()))
		return
	}
	where := "in the main checkout"
	if started.Workspace != sessionWorkspaceMain {
		where = "in its own worktree"
		if started.Branch != "" {
			where += " on <code>" + EscapeHTML(started.Branch) + "</code>"
		}
	}
	b.reply(ctx, chatID, fmt.Sprintf(
		"🧵 Session started %s (slot %d): <b>%s</b>\nIt runs next to the main agent. /sessions shows it; watch and /say stay on the main agent, so follow it from the GUI, TUI or <code>watchfire session attach %d</code>.",
		where, started.Slot, EscapeHTML(started.Title), started.Slot))
}
