package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	pb "github.com/watchfire-io/watchfire/proto"
)

func renderHeader(project *pb.Project, leftTab int, agentStatus *pb.AgentStatus, gitInfo *pb.GitInfo, width int, textSelectMode bool, trashMode bool) string {
	// Project dot and name
	projectName := "Watchfire"
	projectColor := "#888888"
	if project != nil {
		projectName = project.Name
		if project.Color != "" {
			projectColor = project.Color
		}
	}

	dot := lipgloss.NewStyle().Foreground(lipgloss.Color(projectColor)).Render("●")
	name := lipgloss.NewStyle().Bold(true).Render(projectName)

	// Text-select chip — appended right after the project name so it
	// rides alongside the title regardless of git/tab state.
	chip := ""
	if textSelectMode {
		chip = " " + lipgloss.NewStyle().
			Foreground(lipgloss.AdaptiveColor{Light: "0", Dark: "0"}).
			Background(colorCyan).
			Bold(true).
			Render(" text-select ")
	}

	// Tabs, in display order. Trash mode appends a "· Trash" suffix to the
	// Tasks tab so the active filter is visible in the tab bar even before
	// the status-bar banner is read.
	labels := make([]string, len(leftTabOrder))
	active := 0
	for i, tab := range leftTabOrder {
		labels[i] = leftTabLabel(tab)
		if tab == tabTasks && trashMode {
			labels[i] += " · Trash"
		}
		if tab == leftTab {
			active = i
		}
	}
	tabs := renderTabs(labels, active)
	badge := renderAgentBadge(agentStatus)

	// Layout: dot name [chip]  tabs  branch        badge
	//
	// The header is exactly one line. A line that wraps makes the whole
	// view one row too tall and scrolls the tab bar off the screen, so the
	// branch name — the only part of unbounded length — takes what is left
	// and is cut to fit.
	left := fmt.Sprintf(" %s %s%s  %s", dot, name, chip, tabs)
	right := badge + " "
	room := width - lipgloss.Width(left) - lipgloss.Width(right) - 1
	if gitInfo != nil && gitInfo.CurrentBranch != "" && room > 8 {
		mark := ""
		if gitInfo.IsDirty {
			mark = " ✱"
		}
		branch := ansi.Truncate(gitInfo.CurrentBranch, room-4-len([]rune(mark)), "…")
		git := lipgloss.NewStyle().Foreground(colorDim).Render(branch)
		if mark != "" {
			git += lipgloss.NewStyle().Foreground(colorYellow).Render(mark)
		}
		left += "  " + git
	}

	gap := width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		gap = 1
	}
	line := left + strings.Repeat(" ", gap) + right
	if width > 0 {
		line = ansi.Truncate(line, width, "")
	}
	return headerStyle.Width(width).MaxHeight(1).Render(line)
}

func renderTabs(tabs []string, active int) string {
	var parts []string
	for i, tab := range tabs {
		if i == active {
			parts = append(parts, activeTabStyle.Render(tab))
		} else {
			parts = append(parts, inactiveTabStyle.Render(tab))
		}
	}
	return strings.Join(parts, tabSepStyle.Render(" | "))
}

func renderAgentBadge(status *pb.AgentStatus) string {
	if status == nil || !status.IsRunning {
		return badgeIdleStyle.Render("● Idle")
	}

	if status.Issue != nil && status.Issue.IssueType != "" {
		return badgeIssueStyle.Render("⚠ Issue")
	}

	switch status.Mode {
	case "task":
		return badgeActiveStyle.Render(fmt.Sprintf("● Task #%04d", status.TaskNumber))
	case "chat":
		return badgeActiveStyle.Render("● Chat")
	case "wildfire":
		return badgeWildfireStyle.Render("● Wildfire")
	case "start-all":
		return badgeActiveStyle.Render(fmt.Sprintf("● All #%04d", status.TaskNumber))
	case "generate-definition":
		return badgeActiveStyle.Render("● Gen Def")
	case "generate-tasks":
		return badgeActiveStyle.Render("● Gen Tasks")
	case "retrofit-definition":
		return badgeActiveStyle.Render("● Retrofit Def")
	default:
		return badgeActiveStyle.Render("● Active")
	}
}
