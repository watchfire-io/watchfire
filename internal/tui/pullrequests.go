// Package tui — v11 pull request status and follow-up sessions.
//
// Tasks whose finish action opened a pull request carry its state, checks
// and review outcome (the daemon re-reads them every few minutes). This
// file renders the compact PR badge of a task row, starts a follow-up
// session on an open PR (`F`) and refreshes PR status on demand (`P`).
// Everything is gated on Model.v11() and is invisible for a project with
// no pull requests.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"google.golang.org/grpc"

	pb "github.com/watchfire-io/watchfire/proto"
)

// Glyphs of the PR badge.
const (
	prGlyphChecksPassing    = "✓"
	prGlyphChecksFailing    = "✗"
	prGlyphChecksPending    = "●"
	prGlyphApproved         = "+"
	prGlyphChangesRequested = "±"
)

// prBadgeParts is the PR badge broken into its plain-text pieces, so the
// content can be tested apart from the colors.
type prBadgeParts struct {
	Label  string // "PR#77", or "PR" when the number is unknown
	State  string // "draft" | "merged" | "closed"; "" for an open PR
	Checks string // ✓ | ✗ | ●; "" when there are none or the PR is not open
	Review string // + approved | ± changes requested; "" otherwise
	// Attention marks an open PR with failing checks or changes requested.
	Attention bool
}

// prBadge computes the PR badge of a task. ok is false when the task has
// no pull request. A PR the daemon has not classified yet (pr_url set,
// pr_state empty — also every PR on a pre-tracking daemon) is the bare
// "PR" label. Checks and review only matter while the PR can still
// change, so a merged or closed one shows its state alone.
func prBadge(t *pb.Task) (parts prBadgeParts, ok bool) {
	if t == nil || (t.PrUrl == "" && t.PrState == "") {
		return prBadgeParts{}, false
	}
	parts.Label = "PR"
	if t.PrNumber > 0 {
		parts.Label = fmt.Sprintf("PR#%d", t.PrNumber)
	}
	switch t.PrState {
	case "", "open":
	case "draft", "merged", "closed":
		parts.State = t.PrState
	default:
		parts.State = t.PrState // a state this build does not know: show it
	}
	if t.PrState == "merged" || t.PrState == "closed" {
		return parts, true
	}
	switch t.PrChecks {
	case "passing":
		parts.Checks = prGlyphChecksPassing
	case "failing":
		parts.Checks = prGlyphChecksFailing
	case "pending":
		parts.Checks = prGlyphChecksPending
	}
	switch t.PrReview {
	case "approved":
		parts.Review = prGlyphApproved
	case "changes_requested":
		parts.Review = prGlyphChangesRequested
	}
	parts.Attention = t.PrNeedsAttention
	return parts, true
}

// Text is the badge without colors, e.g. "PR#77 ✗ ±" or "PR#12 merged".
func (p prBadgeParts) Text() string {
	out := []string{p.Label}
	for _, s := range []string{p.State, p.Checks, p.Review} {
		if s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, " ")
}

// Render is the colored badge. The label carries the overall verdict —
// red and bold when the PR needs attention, green while open, cyan once
// merged, dim for draft / closed — and each glyph its own color.
func (p prBadgeParts) Render() string {
	labelStyle := lipgloss.NewStyle().Foreground(colorGreen)
	switch {
	case p.Attention:
		labelStyle = lipgloss.NewStyle().Foreground(colorRed).Bold(true)
	case p.State == "merged":
		labelStyle = lipgloss.NewStyle().Foreground(colorCyan)
	case p.State != "":
		labelStyle = lipgloss.NewStyle().Foreground(colorDim)
	}
	out := []string{labelStyle.Render(p.Label)}
	if p.State != "" {
		out = append(out, labelStyle.Render(p.State))
	}
	switch p.Checks {
	case prGlyphChecksPassing:
		out = append(out, lipgloss.NewStyle().Foreground(colorGreen).Render(p.Checks))
	case prGlyphChecksFailing:
		out = append(out, lipgloss.NewStyle().Foreground(colorRed).Bold(true).Render(p.Checks))
	case prGlyphChecksPending:
		out = append(out, lipgloss.NewStyle().Foreground(colorYellow).Render(p.Checks))
	}
	switch p.Review {
	case prGlyphApproved:
		out = append(out, lipgloss.NewStyle().Foreground(colorGreen).Render(p.Review))
	case prGlyphChangesRequested:
		out = append(out, lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render(p.Review))
	}
	return strings.Join(out, " ")
}

// taskCanFollowUp reports whether a follow-up session can be opened on a
// task: its pull request is still open (or a draft).
func taskCanFollowUp(t *pb.Task) bool {
	return t != nil && t.GetDeletedAt() == nil && (t.PrState == "open" || t.PrState == "draft")
}

// anyOpenPR reports whether some task has an open / draft pull request —
// the only time "refresh PRs now" has anything to do.
func anyOpenPR(tasks []*pb.Task) bool {
	for _, t := range tasks {
		if taskCanFollowUp(t) {
			return true
		}
	}
	return false
}

// followUpOf returns the task number the given task's session follows up
// on (0 when it is not a follow-up, or the task is not loaded).
func followUpOf(tasks []*pb.Task, taskNumber int32) int32 {
	return taskByNumber(tasks, taskNumber).GetFollowUpOf()
}

func taskByNumber(tasks []*pb.Task, taskNumber int32) *pb.Task {
	for _, t := range tasks {
		if t != nil && t.TaskNumber == taskNumber && taskNumber > 0 {
			return t
		}
	}
	return nil
}

// followUpLabel is the Sessions-group note of a follow-up session's row:
// "↳ follow-up to #0007". Empty for any other session.
func followUpLabel(tasks []*pb.Task, s *pb.Session) string {
	if s == nil {
		return ""
	}
	if n := followUpOf(tasks, s.TaskNumber); n > 0 {
		return fmt.Sprintf("↳ follow-up to #%04d", n)
	}
	return ""
}

// finishMenuFollowUpHint is shown in the finish menu of a follow-up.
const finishMenuFollowUpHint = "Pushing updates the pull request"

// ── Commands ─────────────────────────────────────────────────────

// PullRequestsRefreshedMsg carries SessionService.RefreshPullRequests.
type PullRequestsRefreshedMsg struct {
	Tasks []*pb.Task
	Err   error
}

func refreshPullRequestsCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSessionServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		list, err := client.RefreshPullRequests(ctx, &pb.ProjectId{ProjectId: projectID})
		return PullRequestsRefreshedMsg{Tasks: list.GetTasks(), Err: err}
	}
}

// startFollowUpCmd starts a follow-up session on a task's open PR. The
// result is a SessionStartedMsg: a follow-up attaches exactly like a
// hand-started session.
func startFollowUpCmd(conn *grpc.ClientConn, req *pb.StartFollowUpRequest) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSessionServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		sess, err := client.StartFollowUp(ctx, req)
		return SessionStartedMsg{Session: sess, Err: err}
	}
}

// ── Model ────────────────────────────────────────────────────────

// handlePullRequestKey handles `F` (follow up on the selected task's PR)
// and `P` (refresh PRs now). Each is only claimed when it applies, so a
// project with no pull requests never sees either.
func (m *Model) handlePullRequestKey(msg tea.KeyMsg) (tea.Cmd, bool) {
	switch msg.String() {
	case "F":
		t := m.taskList.SelectedTask()
		if !taskCanFollowUp(t) {
			return nil, false
		}
		m.openFollowUpForm(t)
		return nil, true
	case "P":
		if !anyOpenPR(m.tasks) || m.conn == nil {
			return nil, false
		}
		if m.prRefreshing {
			return nil, true
		}
		m.prRefreshing = true
		return refreshPullRequestsCmd(m.conn, m.projectID), true
	}
	return nil, false
}

// openFollowUpForm opens the one-field follow-up overlay for a task. It is
// the new-session form in follow-up mode, so starting, errors and the
// attach afterwards share one code path.
func (m *Model) openFollowUpForm(t *pb.Task) {
	f := NewNewSessionForm(m.width - 10)
	f.followUpTask = t.TaskNumber
	f.title = "Follow up on PR — instruction (optional)"
	if t.PrNumber > 0 {
		f.title = fmt.Sprintf("Follow up on PR #%d — instruction (optional)", t.PrNumber)
	}
	f.help = "Starts a session on the PR's branch. Failing checks and review feedback are added to the prompt; finishing with Push updates the PR."
	f.input.Placeholder = "Anything to add? (leave empty to just fix checks / address the review)"
	m.sessionForm = f
	m.activeOverlay = overlayNewSession
}

// handlePullRequestsRefreshed reacts to RefreshPullRequests: a transient
// note on success, the daemon's message on failure.
func (m *Model) handlePullRequestsRefreshed(msg PullRequestsRefreshedMsg) tea.Cmd {
	m.prRefreshing = false
	if msg.Err != nil {
		m.err = fmt.Errorf("%s", grpcErrText(msg.Err))
		return clearErrorAfter(clearErrorTimeout)
	}
	m.statusMessage = "PRs refreshed"
	m.showSaved = true
	cmds := []tea.Cmd{clearSavedAfter(clearSavedTimeout)}
	if m.conn != nil {
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
	}
	return tea.Batch(cmds...)
}
