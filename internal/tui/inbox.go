// Package tui — v12 Inbox (`v`): what waits for the user in every project,
// then results nobody has looked at yet. Enter opens an item: a review, or
// the terminal of an agent that asks something.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/grpc"

	"github.com/watchfire-io/watchfire/internal/review"
	pb "github.com/watchfire-io/watchfire/proto"
)

// apiLevelV12 is the DaemonStatus.api_level that serves the Inbox and
// reviews.
const apiLevelV12 = 12

const inboxPollInterval = 5 * time.Second

func (m *Model) v12() bool { return m.daemonAPILevel >= apiLevelV12 }

// inboxState is the list behind the Inbox and the status bar's count.
type inboxState struct {
	Items    []*pb.InboxItem
	Projects []*pb.InboxProject
	Loaded   bool
	Err      error
	Note     string // outcome of the last action
	cursor   int
	polling  bool
}

// InboxLoadedMsg carries a ListInbox result.
type InboxLoadedMsg struct {
	Items    []*pb.InboxItem
	Projects []*pb.InboxProject
	Err      error
}

// InboxTickedMsg reports that items were marked reviewed.
type InboxTickedMsg struct {
	Count int
	Err   error
}

type inboxPollMsg struct{}

func inboxPollTick() tea.Cmd {
	return tea.Tick(inboxPollInterval, func(time.Time) tea.Msg { return inboxPollMsg{} })
}

func loadInboxCmd(conn *grpc.ClientConn) tea.Cmd {
	if conn == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := pb.NewReviewServiceClient(conn).ListInbox(ctx, &pb.ListInboxRequest{})
		return InboxLoadedMsg{Items: resp.GetItems(), Projects: resp.GetProjects(), Err: err}
	}
}

func markReviewedCmd(conn *grpc.ClientConn, items []*pb.InboxItem) tea.Cmd {
	byProject := map[string][]int32{}
	n := 0
	for _, it := range items {
		if review.CanTick(it) {
			byProject[it.ProjectId] = append(byProject[it.ProjectId], it.Task.TaskNumber)
			n++
		}
	}
	if n == 0 || conn == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for id, numbers := range byProject {
			_, err := pb.NewReviewServiceClient(conn).SetReviewed(ctx, &pb.SetReviewedRequest{ProjectId: id, TaskNumbers: numbers, Reviewed: true})
			if err != nil {
				return InboxTickedMsg{Err: err}
			}
		}
		return InboxTickedMsg{Count: n}
	}
}

func inboxItemKey(it *pb.InboxItem) string {
	if it == nil {
		return ""
	}
	if it.Kind == "agent" {
		return fmt.Sprintf("%s/agent/%s/%d", it.ProjectId, it.SessionId, it.GetTask().GetTaskNumber())
	}
	return fmt.Sprintf("%s/%d", it.ProjectId, it.GetTask().GetTaskNumber())
}

func (s *inboxState) selected() *pb.InboxItem {
	if s.cursor < 0 || s.cursor >= len(s.Items) {
		return nil
	}
	return s.Items[s.cursor]
}

// set replaces the list and keeps the selection on its item, or on the one
// that took its place.
func (s *inboxState) set(items []*pb.InboxItem) {
	key := inboxItemKey(s.selected())
	s.Items, s.Loaded, s.Err = items, true, nil
	for i, it := range items {
		if inboxItemKey(it) == key {
			s.cursor = i
			return
		}
	}
	s.cursor = max(0, min(s.cursor, len(items)-1))
}

func (s *inboxState) needsYou() int {
	n := 0
	for _, it := range s.Items {
		if it.NeedsYou {
			n++
		}
	}
	return n
}

// startInboxPoll begins the refresh that feeds the status bar's count.
func (m *Model) startInboxPoll() tea.Cmd {
	if !m.v12() || m.inbox.polling {
		return nil
	}
	m.inbox.polling = true
	return tea.Batch(loadInboxCmd(m.conn), inboxPollTick())
}

func (m *Model) openInbox() tea.Cmd {
	if !m.v12() {
		return statusCmd("The Inbox needs the current daemon: restart it")
	}
	m.activeOverlay = overlayInbox
	m.inbox.Note = ""
	return loadInboxCmd(m.conn)
}

func (m *Model) handleInboxKey(msg tea.KeyMsg) tea.Cmd {
	s := &m.inbox
	s.Note = ""
	switch msg.String() {
	case "esc", "q", "v":
		m.activeOverlay = overlayNone
	case "j", "down":
		s.cursor = max(0, min(s.cursor+1, len(s.Items)-1))
	case "k", "up":
		s.cursor = max(0, s.cursor-1)
	case "e":
		it := s.selected()
		if it == nil {
			return nil
		}
		if !review.CanTick(it) {
			s.Note = "This one needs a decision: press Enter to open it"
			return nil
		}
		return markReviewedCmd(m.conn, []*pb.InboxItem{it})
	case "E":
		var done []*pb.InboxItem
		for _, it := range s.Items {
			if it.Kind == "review" {
				done = append(done, it)
			}
		}
		return markReviewedCmd(m.conn, done)
	case "enter":
		return m.openInboxItem(s.selected())
	}
	return nil
}

func (m *Model) openInboxItem(it *pb.InboxItem) tea.Cmd {
	if it == nil {
		return nil
	}
	if it.Kind != "agent" {
		return m.openReview(it.ProjectId, it.Task, true)
	}
	if it.ProjectId != m.projectID {
		m.inbox.Note = fmt.Sprintf("Answer it in %s: run watchfire in that project", it.ProjectName)
		return nil
	}
	m.activeOverlay = overlayNone
	m.closeTranscript()
	m.focusedPanel = 1
	return tea.Batch(m.selectLeftTab(tabSessions), m.switchTerminal(it.SessionId))
}

func renderInbox(s inboxState, width, height int, now time.Time) string {
	width = max(50, min(width, 110))
	inner := width - 4
	dim := lipgloss.NewStyle().Foreground(colorDim)
	bold := lipgloss.NewStyle().Bold(true)

	var rows []string
	selected := 0
	group := ""
	for i, it := range s.Items {
		title := "To review"
		if it.NeedsYou {
			title = "Needs you"
		}
		if title != group {
			if group != "" {
				rows = append(rows, "")
			}
			group = title
			rows = append(rows, bold.Render(title))
		}
		if i == s.cursor {
			selected = len(rows)
		}
		rows = append(rows, inboxRow(it, i == s.cursor, inner, now)...)
	}
	switch {
	case s.Err != nil:
		rows = []string{lipgloss.NewStyle().Foreground(colorRed).Render(ansi.Truncate("Could not load the Inbox: "+grpcErrText(s.Err), inner, "…"))}
	case !s.Loaded:
		rows = []string{dim.Render("Loading…")}
	case len(rows) == 0:
		rows = append([]string{"Nothing is waiting for you.", dim.Render("Finished work and questions from agents show up here, from every project."), ""}, inboxProjectRows(s.Projects, inner)...)
	}
	rows = window(rows, selected, selected+1, max(4, height-8))

	foot := "Enter open · e mark reviewed · E all reviewed · Esc close"
	footStyle := dim
	if s.Note != "" {
		foot, footStyle = s.Note, lipgloss.NewStyle().Foreground(colorYellow)
	}
	head := lipgloss.NewStyle().Foreground(colorOrange).Bold(true).Render("Inbox")
	content := append([]string{head, ""}, rows...)
	content = append(content, "", footStyle.Render(ansi.Truncate(foot, inner, "…")))
	return reviewBoxStyle.Width(width - 2).Render(strings.Join(content, "\n"))
}

// inboxProjectRows fill an empty Inbox with where each project stands.
func inboxProjectRows(projects []*pb.InboxProject, width int) []string {
	dim := lipgloss.NewStyle().Foreground(colorDim)
	rows := []string{lipgloss.NewStyle().Bold(true).Render("Projects")}
	for _, p := range projects {
		name := ansi.Truncate(cleanText(p.Name), 22, "…")
		line := name + strings.Repeat(" ", 24-lipgloss.Width(name)) + review.ProjectLine(p)
		if !p.HasChecks {
			line += dim.Render(" · nothing tests its work")
		}
		rows = append(rows, ansi.Truncate(line, width, "…"))
		for _, r := range p.Running {
			rows = append(rows, dim.Render(ansi.Truncate(strings.Repeat(" ", 24)+cleanText(r.Title), width, "…")))
		}
	}
	return append(rows, "", dim.Render(ansi.Truncate("Back in the task list, ! runs all ready tasks of this project. Checks are in its Settings.", width, "…")))
}

var reviewBoxStyle = lipgloss.NewStyle().
	Border(lipgloss.RoundedBorder()).
	BorderForeground(colorOrange).
	Padding(0, 1)

func inboxRow(it *pb.InboxItem, selected bool, width int, now time.Time) []string {
	mark, color := "✗", colorRed
	switch it.Kind {
	case "review":
		mark, color = "✓", colorGreen
	case "agent":
		mark, color = "?", colorYellow
	case "finish", "pull_request":
		mark, color = "◆", colorYellow
	}
	age := ""
	if it.At != nil {
		age = formatRelativeAge(it.At.Seconds, now)
	}
	title := ansi.Truncate(cleanText(it.Title), max(10, width-6-lipgloss.Width(age)), "…")
	gap := strings.Repeat(" ", max(1, width-4-lipgloss.Width(title)-lipgloss.Width(age)))
	where := it.ProjectName
	if n := it.GetTask().GetTaskNumber(); n > 0 {
		where += fmt.Sprintf(" #%04d", n)
	}
	dim := lipgloss.NewStyle().Foreground(colorDim)
	bar, titleStyle := "  ", lipgloss.NewStyle()
	if selected {
		bar, titleStyle = lipgloss.NewStyle().Foreground(colorOrange).Render("▌ "), lipgloss.NewStyle().Bold(true)
	}
	return []string{
		bar + lipgloss.NewStyle().Foreground(color).Render(mark) + " " + titleStyle.Render(title) + gap + dim.Render(age),
		bar + "  " + dim.Render(ansi.Truncate(where+"  "+review.ItemText(it), width-4, "…")),
	}
}

// window cuts rows to height lines, keeping rows first..last in view.
func window(rows []string, first, last, height int) []string {
	if len(rows) <= height {
		return rows
	}
	start := max(0, min(first-height/2, len(rows)-height))
	if last >= start+height {
		start = last - height + 1
	}
	return rows[start : start+height]
}

// cleanText makes text from outside safe to place in a layout: no escape
// sequences or control characters, tabs as spaces.
func cleanText(s string) string {
	s = strings.ReplaceAll(ansi.Strip(s), "\t", "    ")
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
}
