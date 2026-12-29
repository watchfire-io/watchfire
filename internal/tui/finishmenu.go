// Package tui — v11 finish menu.
//
// Work that is done (or a hand-started session the user is done with)
// waits for a finish action. The menu lists the six actions; Enter runs
// SessionService.FinishSession, Discard asks y/n first. A refusal from the
// daemon is shown inline and the menu stays open — the work is still
// waiting.
package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// finishActionDiscard is the one action that destroys work; it is only
// ever chosen explicitly and always behind a confirmation.
const finishActionDiscard = "discard"

type finishOption struct {
	Action string
	Label  string
	Desc   string
}

// finishOptions are the actions FinishSession accepts, in menu order.
var finishOptions = []finishOption{
	{"pr", "Open PR", "Commit, push and open a pull request"},
	{"push", "Push branch", "Commit and push the branch, no PR"},
	{"merge", "Merge locally", "Merge into the checked-out branch"},
	{"keep_branch", "Keep branch", "Commit, remove the worktree, keep the branch"},
	{"keep_worktree", "Keep worktree", "Commit, leave branch and worktree in place"},
	{finishActionDiscard, "Discard", "Delete worktree and branch — work is lost"},
}

// finishCycleValues are the finish actions a project or task can be
// configured with (Discard is never a setting).
var finishCycleValues = []string{"ask", "pr", "push", "merge", "keep_branch", "keep_worktree"}

// finishActionLabel is the human label of a configurable finish action.
func finishActionLabel(action string) string {
	switch action {
	case "":
		return "Legacy"
	case "ask":
		return "Ask"
	}
	for _, o := range finishOptions {
		if o.Action == action {
			return o.Label
		}
	}
	return action
}

// FinishMenu is the finish-action overlay state.
type FinishMenu struct {
	TaskNumber int32
	Title      string
	Running    bool // the session's agent is still running (it is stopped first)
	// Hint is an optional line under the title (e.g. what Push means for
	// a follow-up session).
	Hint string
	// ProjectID is set for work of another project (from the Inbox).
	ProjectID string
	// FromReview goes back to the review once the menu closes.
	FromReview bool

	cursor         int
	confirmDiscard bool
	busy           bool
	busyAction     string
	err            string
}

// NewFinishMenu builds the menu for a task. preselect puts the cursor on
// the task's configured action when it is one of the menu's; lastErr is
// the reason an earlier attempt was not carried out, if any.
func NewFinishMenu(taskNumber int32, title, preselect, lastErr string, running bool) *FinishMenu {
	f := &FinishMenu{TaskNumber: taskNumber, Title: title, Running: running, err: firstLine(lastErr)}
	for i, o := range finishOptions {
		if o.Action == preselect && o.Action != finishActionDiscard {
			f.cursor = i
		}
	}
	return f
}

// Selected returns the action under the cursor.
func (f *FinishMenu) Selected() string { return finishOptions[f.cursor].Action }

// Busy reports whether a FinishSession RPC is in flight.
func (f *FinishMenu) Busy() bool { return f.busy }

// Confirming reports whether the discard confirmation is showing.
func (f *FinishMenu) Confirming() bool { return f.confirmDiscard }

// Err returns the inline error text.
func (f *FinishMenu) Err() string { return f.err }

// HandleKey advances the menu's state machine for one key (in
// tea.KeyMsg.String() form). It returns the action to run through
// FinishSession ("" for none) and whether the overlay should close.
//
//	list     ↑/↓/j/k move · Enter run (Discard → confirm) · Esc/q close
//	confirm  y run discard · n/Esc back to the list
//	busy     everything ignored except Esc, which hides the overlay (the
//	         RPC keeps running; its outcome lands on the status bar)
func (f *FinishMenu) HandleKey(k string) (action string, closeMenu bool) {
	if f.busy {
		return "", k == "esc"
	}
	if f.confirmDiscard {
		switch k {
		case "y", "Y":
			f.confirmDiscard = false
			f.start(finishActionDiscard)
			return finishActionDiscard, false
		case "n", "N", "esc":
			f.confirmDiscard = false
		}
		return "", false
	}
	switch k {
	case "up", "k":
		if f.cursor > 0 {
			f.cursor--
		}
	case "down", "j":
		if f.cursor < len(finishOptions)-1 {
			f.cursor++
		}
	case "enter":
		sel := f.Selected()
		if sel == finishActionDiscard {
			f.confirmDiscard = true
			return "", false
		}
		f.start(sel)
		return sel, false
	case "esc", "q":
		return "", true
	}
	return "", false
}

func (f *FinishMenu) start(action string) {
	f.busy = true
	f.busyAction = action
	f.err = ""
}

// Fail records a refused finish: the menu stays open with the daemon's
// message and accepts another choice.
func (f *FinishMenu) Fail(text string) {
	f.busy = false
	f.busyAction = ""
	f.confirmDiscard = false
	f.err = text
}

// View renders the overlay.
func (f *FinishMenu) View(width int) string {
	if width > 72 {
		width = 72
	}
	if width < 40 {
		width = 40
	}
	dim := lipgloss.NewStyle().Foreground(colorDim)

	title := fmt.Sprintf("Finish #%04d", f.TaskNumber)
	if f.Title != "" {
		title += " — " + f.Title
	}
	parts := []string{overlayTitleStyle.Width(width - 6).Render(title)}
	if f.Hint != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(colorCyan).Render(f.Hint), "")
	}
	if f.Running {
		parts = append(parts, dim.Render("The agent is still running; it is stopped first."), "")
	}

	labelWidth := 0
	for _, o := range finishOptions {
		if len(o.Label) > labelWidth {
			labelWidth = len(o.Label)
		}
	}
	for i, o := range finishOptions {
		marker := "  "
		if i == f.cursor {
			marker = "▸ "
		}
		labelStyle := lipgloss.NewStyle().Bold(true).Width(labelWidth + 2)
		if o.Action == finishActionDiscard {
			labelStyle = labelStyle.Foreground(colorRed)
		}
		// One line per action: the description gives way on a narrow
		// terminal rather than wrapping the menu out of shape.
		descWidth := width - 4 - 2 - (labelWidth + 2)
		if descWidth < 1 {
			descWidth = 1
		}
		line := marker + labelStyle.Render(o.Label) + dim.Render(ansi.Truncate(o.Desc, descWidth, "…"))
		if i == f.cursor {
			line = selectedItemStyle.Render(line)
		}
		parts = append(parts, line)
	}
	parts = append(parts, "")

	if f.err != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(colorRed).Width(width-6).Render("✗ "+f.err), "")
	}
	switch {
	case f.busy:
		parts = append(parts, lipgloss.NewStyle().Foreground(colorCyan).Render(
			fmt.Sprintf("Running %s…", finishActionLabel(f.busyAction))))
	case f.confirmDiscard:
		parts = append(parts, lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Width(width-6).Render(
			fmt.Sprintf("Discard #%04d? The worktree and branch are deleted. (y/n)", f.TaskNumber)))
	default:
		parts = append(parts, dim.Render("↑/↓ choose  |  Enter run  |  Esc cancel"))
	}
	return overlayStyle.Width(width).Render(strings.Join(parts, "\n"))
}

func (m *Model) openFinishMenu(taskNumber int32, title, preselect, lastErr string, running bool) {
	if taskNumber <= 0 {
		return
	}
	// A follow-up session works on an existing pull request's branch:
	// pushing is what updates the PR, so that is the suggested action.
	followUp := followUpOf(m.tasks, taskNumber) > 0
	if followUp {
		preselect = "push"
	}
	m.finishMenu = NewFinishMenu(taskNumber, title, preselect, lastErr, running)
	if followUp {
		m.finishMenu.Hint = finishMenuFollowUpHint
	}
	m.activeOverlay = overlayFinishMenu
}

// handleFinishMenuKey routes input while the finish menu is open.
func (m *Model) handleFinishMenuKey(msg tea.KeyMsg) tea.Cmd {
	f := m.finishMenu
	if f == nil {
		m.activeOverlay = overlayNone
		return nil
	}
	if m.conn == nil && msg.String() != "esc" {
		return nil
	}
	action, closeMenu := f.HandleKey(msg.String())
	if closeMenu {
		m.leaveFinishMenu()
		// A busy menu is only hidden: the result handler still needs to
		// know which task the in-flight RPC belongs to.
		if !f.Busy() {
			m.finishMenu = nil
		}
		return nil
	}
	if action == "" {
		return nil
	}
	projectID := m.projectID
	if f.ProjectID != "" {
		projectID = f.ProjectID
	}
	return finishSessionCmd(m.conn, projectID, f.TaskNumber, action)
}

// leaveFinishMenu closes the menu, back to the review it was opened from.
func (m *Model) leaveFinishMenu() {
	m.activeOverlay = overlayNone
	if m.finishMenu != nil && m.finishMenu.FromReview {
		m.activeOverlay = overlayReview
	}
}

// handleSessionFinished reacts to FinishSession. On error the daemon's
// message is shown in the menu, which stays open; on success the menu
// closes and tasks + sessions are refreshed.
func (m *Model) handleSessionFinished(msg SessionFinishedMsg) tea.Cmd {
	menuOpen := m.activeOverlay == overlayFinishMenu && m.finishMenu != nil &&
		m.finishMenu.TaskNumber == msg.TaskNumber
	refresh := []tea.Cmd{m.refreshSessionsCmd()}
	if m.conn != nil {
		refresh = append(refresh, loadTasksCmd(m.conn, m.projectID))
	}

	if msg.Err != nil {
		text := grpcErrText(msg.Err)
		if menuOpen {
			m.finishMenu.Fail(text)
		} else {
			// The user hid the menu while the action ran.
			if m.finishMenu != nil && m.finishMenu.TaskNumber == msg.TaskNumber {
				m.finishMenu = nil
			}
			m.err = fmt.Errorf("finish #%04d: %s", msg.TaskNumber, text)
			refresh = append(refresh, clearErrorAfter(clearErrorTimeout))
		}
		// finish_error is now recorded on the task — show it on the row.
		return tea.Batch(refresh...)
	}

	if m.finishMenu != nil && m.finishMenu.TaskNumber == msg.TaskNumber {
		if menuOpen {
			m.leaveFinishMenu()
		}
		m.finishMenu = nil
	}
	if m.activeOverlay == overlayReview && m.conn != nil {
		refresh = append(refresh, loadReviewCmd(m.conn, m.review.id(), m.review.Seq))
	}
	refresh = append(refresh, loadInboxCmd(m.conn))
	text := fmt.Sprintf("#%04d finished: %s", msg.TaskNumber, finishActionLabel(msg.Action))
	if url := msg.Task.GetPrUrl(); url != "" {
		text += " — " + url
	}
	m.statusMessage = text
	m.showSaved = true
	refresh = append(refresh, clearSavedAfter(clearSavedTimeout))
	return tea.Batch(refresh...)
}
