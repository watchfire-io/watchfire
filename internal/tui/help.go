package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

type helpSection struct {
	title string
	keys  []helpKey
}

type helpKey struct {
	key  string
	desc string
}

var helpSections = []helpSection{
	{
		title: "Global",
		keys: []helpKey{
			{"Ctrl+q", "Quit"},
			{"Ctrl+h", "Toggle help"},
			{"Ctrl+g", "Global settings"},
			{"Ctrl+e", "Export report"},
			{"Ctrl+f", "Fleet insights"},
			{"Ctrl+i", "Integrations"},
			{"Ctrl+b", "Branches"},
			{"Ctrl+t", "Toggle text-select mode (drops mouse capture for drag-select)"},
			{"Tab", "Switch panel focus"},
			{"1/2/3/4", "Sessions / Tasks / Definition / Settings"},
		},
	},
	{
		title: "Task List",
		keys: []helpKey{
			{"j/k ↑/↓", "Navigate tasks"},
			{"Shift+↑", "Move selected task up"},
			{"Shift+↓", "Move selected task down"},
			{"a", "Add new task"},
			{"A", "Quick add — one task per bullet"},
			{"e / Enter", "Edit task"},
			{"s", "Start agent on task"},
			{"S", "Stop running agent"},
			{"w", "Start wildfire mode"},
			{"!", "Start all ready tasks"},
			{"r", "Set task to Ready"},
			{"t", "Set task to Draft"},
			{"d", "Mark Done · or review the work if Done"},
			{"v", "Inbox: what waits for you, in every project"},
			{"i", "Project insights"},
			{"/", "Search tasks"},
			{"x", "Delete task (soft)"},
			{"D", "toggle trash view"},
			{"u", "Restore (trash mode)"},
		},
	},
	{
		// v11 — needs a daemon with api_level >= 11; hidden otherwise.
		title: helpSessionsTitle,
		keys: []helpKey{
			{"n", "New session (own worktree, optional prompt)"},
			{"Enter", "Attach terminal to session · finish menu if waiting"},
			{"Esc", "Back to the primary agent"},
			{"] / [", "Next / previous running session"},
			{"Ctrl+n/p", "Next / previous session (works in the terminal too)"},
			{"S", "Stop the selected session"},
			{"s", "Resume a stopped session · run task alongside (workflow projects)"},
			{"f", "Finish menu (PR, push, merge, keep, discard)"},
			{"Enter", "On a History row: read the past session (Esc returns)"},
			{"r", "On a History row: resume that conversation in a live session"},
			{"g", "Import GitHub issues as tasks"},
			{"F", "Follow up on the selected task's open pull request"},
			{"P", "Refresh pull request status now"},
			{"PR#n", "PR badge: ✓ ✗ ● checks · + approved · ± changes requested"},
		},
	},
	{
		title: "Inbox and Review",
		keys: []helpKey{
			{"Enter", "Open the item"},
			{"e / E", "Mark reviewed / mark all reviewed"},
			{"] / [", "Next / previous file"},
			{"c", "Comment on the line under the cursor"},
			{"s", "Request changes (sends the comments along)"},
			{"r", "Send the task back to an agent"},
			{"u", "Undo the merge"},
			{"m / x / f", "Merge / discard / other ways to finish"},
			{"o", "Run or stop the app on this work"},
		},
	},
	{
		title: "Terminal",
		keys: []helpKey{
			{"(type)", "Input goes to agent"},
			{"PgUp/PgDn", "Scroll terminal (page)"},
			{"Shift+↑/↓", "Scroll terminal (line)"},
			{"Shift+PgUp/PgDn", "Scroll terminal (page)"},
			{"R", "Resume agent (on issue)"},
		},
	},
	{
		title: "Logs",
		keys: []helpKey{
			{"j/k ↑/↓", "Navigate logs"},
			{"Enter", "View log content"},
			{"d", "Delete log"},
			{"Esc", "Back to list"},
			{"PgUp/PgDn", "Scroll content"},
		},
	},
	{
		title: "Definition",
		keys: []helpKey{
			{"e", "edit definition in $EDITOR"},
			{"Enter", "edit definition in $EDITOR"},
			{"r", "Retrofit definition from completed tasks"},
			{"j/k", "Scroll"},
		},
	},
	{
		title: "Settings",
		keys: []helpKey{
			{"j/k", "Navigate fields"},
			{"Tab", "Switch pane (sidebar ↔ fields)"},
			{"/", "Search settings"},
			{"Enter", "Edit text field / drill into section / run action"},
			{"Space", "Toggle boolean / cycle"},
			{"y", "Copy value (Metadata section)"},
			{"e", "Open in $EDITOR (Secrets section)"},
			{"Enter", "Install MCP client / show snippet (MCP section)"},
			{"y/N", "Confirm danger-zone actions"},
		},
	},
	{
		title: "Overlays",
		keys: []helpKey{
			{"Ctrl+s", "Save"},
			{"Esc", "Cancel / Close"},
			{"Tab", "Next field"},
		},
	},
}

// helpSessionsTitle is the help section that documents the v11 keys; it is
// left out when the daemon is too old to serve them.
const helpSessionsTitle = "Sessions tab"

// renderHelp renders the help overlay content. showV11 includes the
// Sessions section (daemon api_level >= 11).
func renderHelp(width int, showV11 bool) string {
	maxWidth := 60
	if width-4 < maxWidth {
		maxWidth = width - 4
	}
	if maxWidth < 30 {
		maxWidth = 30
	}

	// Compute max key width across all sections
	maxKeyWidth := 0
	for _, sec := range helpSections {
		for _, k := range sec.keys {
			if len(k.key) > maxKeyWidth {
				maxKeyWidth = len(k.key)
			}
		}
	}
	keyColWidth := maxKeyWidth + 2

	title := overlayTitleStyle.Render("Keyboard Shortcuts")
	sections := make([]string, 0, len(helpSections)*4+3)
	sections = append(sections, title)

	for _, sec := range helpSections {
		if sec.title == helpSessionsTitle && !showV11 {
			continue
		}
		header := lipgloss.NewStyle().Bold(true).Foreground(colorCyan).Render(sec.title)
		sections = append(sections, "", header)

		for _, k := range sec.keys {
			keyCol := lipgloss.NewStyle().
				Width(keyColWidth).
				Foreground(colorWhite).
				Bold(true).
				Render(k.key)
			descCol := lipgloss.NewStyle().
				Foreground(colorDim).
				Render(k.desc)
			sections = append(sections, "  "+keyCol+descCol)
		}
	}

	siblingNote := lipgloss.NewStyle().Foreground(colorDim).Italic(true).Render(
		"Tip: hold Option (macOS) / Shift (Linux) while dragging — most\n" +
			"terminals bypass mouse capture for that chord, so you can\n" +
			"drag-select without leaving interactive mode.",
	)
	sections = append(sections, "", siblingNote)

	sections = append(sections, "", lipgloss.NewStyle().Foreground(colorDim).Render("Press Esc to close"))

	content := strings.Join(sections, "\n")
	return overlayStyle.Width(maxWidth).Render(content)
}
