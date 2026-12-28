package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	pb "github.com/watchfire-io/watchfire/proto"
)

// confirmMode values.
const (
	confirmNone                   = 0
	confirmDelete                 = 1
	confirmQuit                   = 2
	confirmStop                   = 3
	confirmDeleteLog              = 4
	confirmPermanentDelete        = 5
	confirmSettingsArchive        = 6
	confirmSettingsRegenID        = 7
	confirmSettingsResetNumbering = 8
	confirmSettingsPruneBranches  = 9
	confirmSettingsUnregister     = 10
	confirmRetrofitArchive        = 11
	confirmStopSession            = 12 // v11 — stop one additional session
)

func renderStatusBar(m *Model, width int) string {
	// Text-select mode supersedes every other status-bar surface — when
	// the program has dropped mouse capture, the loud banner is the
	// user's only reminder of how to get back into interactive mode.
	if m.textSelectMode {
		return renderTextSelectBar(width)
	}

	// Handle confirm mode
	if m.confirmMode == confirmDelete {
		return renderConfirmBar(
			fmt.Sprintf("Delete task #%04d? (y/n)", m.confirmTaskNum),
			width,
		)
	}
	if m.confirmMode == confirmQuit {
		return renderConfirmBar(
			"Agent running. Quit? (y/n)",
			width,
		)
	}
	if m.confirmMode == confirmStop {
		return renderConfirmBar(
			"Stop agent? (y/n)",
			width,
		)
	}
	if m.confirmMode == confirmStopSession {
		label := "Stop this session? Its worktree and branch are kept. (y/n)"
		if m.confirmTaskNum > 0 {
			label = fmt.Sprintf("Stop session #%04d? Its worktree and branch are kept. (y/n)", m.confirmTaskNum)
		}
		return renderConfirmBar(label, width)
	}
	if m.confirmMode == confirmDeleteLog {
		return renderConfirmBar(
			"Delete this session log? (y/n)",
			width,
		)
	}
	if m.confirmMode == confirmPermanentDelete {
		return renderConfirmBar(
			fmt.Sprintf("Permanently delete task #%04d? (y/N)", m.confirmTaskNum),
			width,
		)
	}
	if m.confirmMode == confirmRetrofitArchive {
		return renderConfirmBar(
			fmt.Sprintf("Retrofit complete — archive %d folded task(s) to Trash? Reversible; still counted in insights. (y/N)", m.retrofitArchiveCount),
			width,
		)
	}
	switch m.confirmMode {
	case confirmSettingsArchive:
		label := "Archive project? Daemon will stop auto-starting tasks. (y/N)"
		if m.project != nil && m.project.Status == "archived" {
			label = "Unarchive project? (y/N)"
		}
		return renderConfirmBar(label, width)
	case confirmSettingsRegenID:
		return renderConfirmBar("Regenerate project ID? Existing references stay valid. (y/N)", width)
	case confirmSettingsResetNumbering:
		return renderConfirmBar("Reset next_task_number to highest+1? (y/N)", width)
	case confirmSettingsPruneBranches:
		return renderConfirmBar("Prune merged-orphan watchfire/* branches? (y/N)", width)
	case confirmSettingsUnregister:
		return renderConfirmBar("Unregister project from global index? Local files stay. (y/N)", width)
	}

	// Trash mode banner — supersedes the normal hint line so the user
	// always sees they're operating on the deleted set, not the active
	// list. Count is the deleted population (the rendered list may be
	// shorter under a stale snapshot).
	if m.focusedPanel == 0 && m.leftTab == tabTasks && m.taskList != nil && m.taskList.TrashMode() {
		n := m.taskList.DeletedCount()
		return renderTrashBar(
			fmt.Sprintf("Trash mode — %d deleted task(s) · u restore · x delete · D back", n),
			width,
		)
	}

	// Error display
	if m.err != nil {
		return renderErrorBar(m.err.Error(), width)
	}

	// Saved indicator (or status message — exports use this for the
	// "Exported watchfire-project-foo-2026-05-02.md" confirmation).
	if m.showSaved {
		if m.statusMessage != "" {
			return renderStatusMessageBar(m.statusMessage, width)
		}
		return renderSavedBar(width)
	}

	// Update notice + connection status. Built first: the key hints get
	// whatever room it leaves, so the bar never wraps onto a second line.
	right := ""
	// Malformed task files sitting on disk — surface a persistent warning so a
	// broken task file is visible instead of silently vanishing from the list.
	if n := len(m.malformedTasks); n > 0 {
		right += lipgloss.NewStyle().Foreground(colorRed).Bold(true).Render(
			fmt.Sprintf("⚠ %d task file(s) failed to load", n),
		) + "  "
	}
	if m.updateVersion != "" {
		right += lipgloss.NewStyle().Foreground(colorYellow).Render(
			fmt.Sprintf("⬆ v%s available", m.updateVersion),
		) + "  "
	}
	// v11 — the daemon answered with an older api level: sessions, finish
	// actions, workflow settings and issue import stay hidden until it is
	// restarted on the current build.
	if m.daemonOutdated() {
		right += lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render(daemonOutdatedNote) + "  "
	}
	// v11 — which session the terminal is following, when not the primary.
	if m.attachedSessionID != "" {
		right += lipgloss.NewStyle().Foreground(colorCyan).Bold(true).Render(m.attachedSessionNote()) + "  "
	}
	if n := m.inbox.needsYou(); n > 0 {
		right += lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render(fmt.Sprintf("v Inbox %d", n)) + "  "
	}
	if m.connected {
		right += lipgloss.NewStyle().Foreground(colorGreen).Render("● Connected") + " "
	} else {
		right += lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render("⚠ Disconnected") + " "
	}

	// Context-sensitive key hints, shortened to fit beside the right side.
	hints := getKeyHints(m, width-lipgloss.Width(right)-3)
	left := " " + hints

	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}

	return statusBarStyle.Width(width).Render(left + strings.Repeat(" ", gap) + right)
}

type hint struct {
	key  string
	desc string
}

// getKeyHints renders the hints for the current focus into `available`
// columns.
func getKeyHints(m *Model, available int) string {
	switch m.activeOverlay {
	case overlayNone:
	case overlayInbox, overlayReview:
		return keyHint("Esc", "back")
	case overlayNewSession:
		return keyHint("Enter", "start") + "  " + keyHint("Esc", "cancel")
	case overlayFinishMenu:
		return keyHint("Enter", "run") + "  " + keyHint("Esc", "cancel")
	case overlayIssueImport:
		return keyHint("Space", "select") + "  " + keyHint("Enter", "import") + "  " + keyHint("Esc", "close")
	default:
		return keyHint("Ctrl+s", "save") + "  " + keyHint("Esc", "cancel")
	}

	// Task search mode
	if m.focusedPanel == 0 && m.leftTab == tabTasks && m.taskList.searchMode {
		searchDisplay := "/" + m.taskList.searchQuery
		return keyHint("", searchDisplay) + "  " + keyHint("Esc", "clear") + "  " + keyHint("Enter", "confirm")
	}

	base := []hint{
		{"Ctrl+q", "quit"},
		{"Ctrl+h", "help"},
		{"Tab", "switch"},
	}

	var context []hint

	if m.focusedPanel == 0 {
		switch m.leftTab {
		case tabSessions:
			context = m.sessionTabHints()
		case tabTasks:
			agentRunning := m.agentStatus != nil && m.agentStatus.IsRunning
			context = []hint{
				{"/", "search"},
				{"a", "add"},
				{"e", "edit"},
				{"s", "start"},
				{"w", "wildfire"},
				{"!", "start all"},
			}
			if agentRunning {
				context = append(context, hint{"S", "stop"})
			}
			context = append(context,
				hint{"r", "ready"},
				hint{"d", "done"},
				hint{"x", "delete"},
			)
			// v11 — a session row has its own verbs; otherwise the new
			// keys trail the v10 ones (and are the first to be dropped
			// on a narrow terminal). Hidden against an older daemon.
			if m.v11() {
				if m.attachedSessionID != "" {
					context = append(context, hint{"Esc", "primary"})
				}
				context = append(context, hint{"n", "session"})
				// "finish" only when the selected task has work waiting.
				if t := m.taskList.SelectedTask(); t != nil && t.GetFinishState() == "pending" {
					context = append(context, hint{"f", "finish"})
				}
				context = append(context, hint{"g", "issues"})
				// Pull request keys, only where they apply.
				if taskCanFollowUp(m.taskList.SelectedTask()) {
					context = append(context, hint{"F", "follow up"})
				}
				if anyOpenPR(m.tasks) {
					context = append(context, hint{"P", "refresh PRs"})
				}
			}
		case tabDefinition:
			context = []hint{{"e", "edit in $EDITOR"}, {"r", "retrofit"}}
		case tabSettings:
			// The MCP section has no editable values — Enter installs a
			// harness or reveals the snippet to paste.
			if m.settingsForm != nil && m.settingsForm.ActiveSection() == sectionMcp {
				context = []hint{
					{"j/k", "navigate"},
					{"Enter", "install / snippet"},
					{"/", "search"},
				}
			} else {
				context = []hint{
					{"j/k", "navigate"},
					{"Enter", "edit"},
					{"Space", "toggle"},
				}
			}
		}
	} else {
		switch m.rightTab {
		case rightTerminal:
			context = []hint{{"", "(input goes to agent)"}}
		case rightTranscript:
			context = []hint{{"↑↓", "scroll"}, {"Esc", "back to terminal"}}
		}
	}

	allHints := make([]hint, 0, len(base)+len(context))
	allHints = append(allHints, base...)
	allHints = append(allHints, context...)
	return renderHintsProgressive(allHints, available)
}

// renderHintsProgressive renders hints, progressively truncating for narrow terminals.
// renderHintsProgressive fits the hints into `available` columns: full key
// names, then abbreviated ones, then as many as fit.
func renderHintsProgressive(hints []hint, available int) string {

	// Level 0: Full hints
	full := renderHintSlice(hints)
	if lipgloss.Width(full) <= available {
		return full
	}

	// Level 1 (<120 cols): Abbreviate key names
	abbreviated := make([]hint, len(hints))
	for i, h := range hints {
		abbreviated[i] = hint{abbreviateKey(h.key), h.desc}
	}
	abbr := renderHintSlice(abbreviated)
	if lipgloss.Width(abbr) <= available {
		return abbr
	}

	// Level 2: Abbreviated with descriptions, truncated from the right
	var result string
	for _, h := range abbreviated {
		part := keyHint(h.key, h.desc)
		candidate := result
		if candidate != "" {
			candidate += "  "
		}
		candidate += part
		if lipgloss.Width(candidate) > available {
			break
		}
		result = candidate
	}
	return result
}

func renderHintSlice(hints []hint) string {
	parts := make([]string, 0, len(hints))
	for _, h := range hints {
		parts = append(parts, keyHint(h.key, h.desc))
	}
	return strings.Join(parts, "  ")
}

func abbreviateKey(k string) string {
	switch k {
	case "Ctrl+q":
		return "^q"
	case "Ctrl+h":
		return "^h"
	case "Ctrl+s":
		return "^s"
	case "Tab":
		return "⇥"
	case "Enter":
		return "↵"
	case "Space":
		return "␣"
	case "Esc":
		return "⎋"
	default:
		return k
	}
}

func keyHint(k, desc string) string {
	if k == "" {
		return hintStyle.Render(desc)
	}
	return keyStyle.Render(k) + " " + hintStyle.Render(desc)
}

func renderConfirmBar(msg string, width int) string {
	return statusBarStyle.
		Background(colorYellow).
		Foreground(lipgloss.AdaptiveColor{Light: "0", Dark: "0"}).
		Width(width).
		Render(" " + msg)
}

func renderErrorBar(msg string, width int) string {
	return statusBarStyle.
		Background(colorRed).
		Width(width).
		Render(" ✗ " + msg)
}

func renderSavedBar(width int) string {
	return statusBarStyle.
		Width(width).
		Render(" " + lipgloss.NewStyle().Foreground(colorGreen).Render("✓ Saved"))
}

// renderStatusMessageBar renders an arbitrary one-line success message
// (the v6.0 Ember export confirmation lands here). Same green check as
// the Saved bar so the visual language stays consistent.
func renderStatusMessageBar(msg string, width int) string {
	return statusBarStyle.
		Width(width).
		Render(" " + lipgloss.NewStyle().Foreground(colorGreen).Render("✓ "+msg))
}

// renderTrashBar paints the trash-mode banner across the status bar so the
// user always sees they're operating on the deleted set rather than the
// live task list.
func renderTrashBar(msg string, width int) string {
	return statusBarStyle.
		Background(colorRed).
		Foreground(lipgloss.AdaptiveColor{Light: "0", Dark: "0"}).
		Bold(true).
		Width(width).
		Render(" " + msg)
}

// renderTextSelectBar paints a high-contrast banner across the full
// status bar while the program is in text-select mode. The cyan
// background flips the bar's normal palette so the banner reads at a
// glance — the user needs to know how to get mouse capture back.
func renderTextSelectBar(width int) string {
	return lipgloss.NewStyle().
		Background(colorCyan).
		Foreground(lipgloss.AdaptiveColor{Light: "0", Dark: "0"}).
		Bold(true).
		Width(width).
		Render(" ▎TEXT SELECT — drag to select · Ctrl+T to resume mouse")
}

// daemonOutdatedNote is the one-line status-bar note shown when the daemon
// reports an api level older than this TUI.
const daemonOutdatedNote = "⚠ daemon older than TUI — restart it"

// attachedSessionNote names the session the terminal follows.
func (m *Model) attachedSessionNote() string {
	s := m.runningSession(m.attachedSessionID)
	if s == nil {
		return "⧉ session"
	}
	if s.TaskNumber > 0 {
		return fmt.Sprintf("⧉ session #%04d", s.TaskNumber)
	}
	if s.Slot > 0 {
		return fmt.Sprintf("⧉ session (slot %d)", s.Slot)
	}
	return "⧉ session"
}

// sessionRowHints are the status-bar hints while a Sessions-group row is
// selected.
func sessionRowHints(s *pb.Session, attached bool) []hint {
	var hints []hint
	switch {
	case s.IsRunning:
		hints = append(hints, hint{"Enter", "attach"}, hint{"S", "stop"})
	case sessionCanResume(s):
		hints = append(hints, hint{"Enter", "finish"}, hint{"s", "resume"})
	default:
		hints = append(hints, hint{"Enter", "finish"})
	}
	if s.IsRunning && sessionCanFinish(s) {
		hints = append(hints, hint{"f", "finish"})
	}
	if attached {
		hints = append(hints, hint{"Esc", "primary"})
	}
	return append(hints, hint{"[ ]", "switch"}, hint{"n", "session"})
}
