// Package tui — v12 Review: one page about a piece of finished work (how its
// checks did, the running app, the diff) with a cursor on the lines, so that
// a comment can go on any of them. Opened from the Inbox, or with `d` on a
// done task. Against a daemon older than v12 it shows only the diff.
package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/grpc"

	"github.com/watchfire-io/watchfire/internal/review"
	pb "github.com/watchfire-io/watchfire/proto"
)

const reviewPollInterval = 2 * time.Second

// lineRef names a line of the diff.
type lineRef struct {
	Path string
	Line int32
	Old  bool // a line the work removed
}

type reviewComment struct {
	lineRef
	Code, Text string
}

// reviewRow is one line on screen.
type reviewRow struct {
	Text string // styled
	Ref  lineRef
	Code string
	File bool // a file's heading: where ] and [ stop
}

type reviewState struct {
	Seq       int // of the opening; answers to an earlier one are dropped
	ProjectID string
	Task      *pb.Task
	FromInbox bool

	Review  *pb.Review
	Err     error
	Diff    *pb.FileDiffSet
	DiffErr error

	Comments map[lineRef]reviewComment
	Message  string

	editor  *textarea.Model
	editing lineRef // the zero value edits the message
	code    string
	confirm review.Action
	busy    string
	note    string
	noteErr bool

	cursor, top int
	width       int
	height      int // of the scrolled part
	rows        []reviewRow
}

// ReviewLoadedMsg carries a GetReview result.
type ReviewLoadedMsg struct {
	Seq    int
	Review *pb.Review
	Err    error
}

// ReviewDiffMsg carries a GetTaskDiff result.
type ReviewDiffMsg struct {
	Seq  int
	Diff *pb.FileDiffSet
	Err  error
}

// ReviewActionMsg reports the outcome of something done from a review.
type ReviewActionMsg struct {
	Seq   int
	Text  string
	Err   error
	Close bool // the work is dealt with
	Sent  bool // the comments were handed over
	Of    *pb.TaskId
}

type reviewPollMsg struct{ Seq int }

func reviewPollTick(seq int) tea.Cmd {
	return tea.Tick(reviewPollInterval, func(time.Time) tea.Msg { return reviewPollMsg{seq} })
}

func (s *reviewState) id() *pb.TaskId {
	return &pb.TaskId{ProjectId: s.ProjectID, TaskNumber: s.Task.GetTaskNumber()}
}

func loadReviewCmd(conn *grpc.ClientConn, id *pb.TaskId, seq int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := pb.NewReviewServiceClient(conn).GetReview(ctx, id)
		return ReviewLoadedMsg{seq, r, err}
	}
}

func loadReviewDiffCmd(conn *grpc.ClientConn, id *pb.TaskId, seq int) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		d, err := pb.NewInsightsServiceClient(conn).GetTaskDiff(ctx, &pb.GetTaskDiffRequest{
			Meta: &pb.RequestMeta{Origin: "tui"}, ProjectId: id.ProjectId, TaskNumber: id.TaskNumber,
		})
		return ReviewDiffMsg{seq, d, err}
	}
}

// openReview shows a task's work. The comments on a task stay when it is
// closed and opened again.
func (m *Model) openReview(projectID string, t *pb.Task, fromInbox bool) tea.Cmd {
	if t == nil {
		return nil
	}
	old := m.review
	m.review = reviewState{Seq: old.Seq + 1, ProjectID: projectID, Task: t, FromInbox: fromInbox, Comments: map[lineRef]reviewComment{}}
	if old.ProjectID == projectID && old.Task.GetTaskNumber() == t.TaskNumber {
		m.review.Comments, m.review.Message = old.Comments, old.Message
	}
	m.activeOverlay = overlayReview
	m.layoutReview()
	if m.conn == nil {
		return nil
	}
	id, seq := m.review.id(), m.review.Seq
	cmds := []tea.Cmd{loadReviewDiffCmd(m.conn, id, seq)}
	if m.v12() {
		cmds = append(cmds, loadReviewCmd(m.conn, id, seq), reviewPollTick(seq))
	}
	return tea.Batch(cmds...)
}

func (m *Model) closeReview() tea.Cmd {
	m.activeOverlay = overlayNone
	if m.review.FromInbox {
		return m.openInbox()
	}
	return nil
}

// handleReviewMsg takes in the answers from the daemon.
func (m *Model) handleReviewMsg(msg tea.Msg) tea.Cmd {
	s := &m.review
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case ReviewLoadedMsg:
		if msg.Seq != s.Seq {
			return nil
		}
		worked := s.Review.GetActive()
		s.Err = msg.Err
		if msg.Err == nil {
			s.Review, s.Task = msg.Review, msg.Review.Task
			if worked && !msg.Review.Active {
				cmd = loadReviewDiffCmd(m.conn, s.id(), s.Seq) // the work has changed
			}
		}
	case ReviewDiffMsg:
		if msg.Seq != s.Seq {
			return nil
		}
		s.Diff, s.DiffErr = msg.Diff, msg.Err
	case reviewPollMsg:
		if msg.Seq != s.Seq || (m.activeOverlay != overlayReview && m.activeOverlay != overlayFinishMenu) {
			return nil
		}
		if m.conn == nil {
			return reviewPollTick(s.Seq)
		}
		return tea.Batch(loadReviewCmd(m.conn, s.id(), s.Seq), reviewPollTick(s.Seq))
	case ReviewActionMsg:
		refresh := []tea.Cmd{loadInboxCmd(m.conn)}
		if m.conn != nil {
			refresh = append(refresh, loadTasksCmd(m.conn, m.projectID), m.refreshSessionsCmd())
		}
		// Also when the review was closed or opened again meanwhile.
		if msg.Sent && msg.Of.GetProjectId() == s.ProjectID && msg.Of.GetTaskNumber() == s.Task.GetTaskNumber() {
			s.Comments, s.Message = map[lineRef]reviewComment{}, ""
		}
		if msg.Seq != s.Seq || m.activeOverlay != overlayReview {
			// The user has moved on: say it on the status bar.
			if msg.Err != nil {
				return tea.Batch(append(refresh, statusCmd(grpcErrText(msg.Err)))...)
			}
			return tea.Batch(append(refresh, statusCmd(msg.Text))...)
		}
		s.busy, s.note, s.noteErr = "", msg.Text, false
		if msg.Err != nil {
			s.note, s.noteErr = review.Sentence(grpcErrText(msg.Err)), true
		} else if msg.Close {
			text := msg.Text
			closed := m.closeReview()
			if m.activeOverlay == overlayInbox {
				m.inbox.Note = text
			} else {
				refresh = append(refresh, statusCmd(text))
			}
			return tea.Batch(append(refresh, closed)...)
		}
		if m.conn != nil {
			refresh = append(refresh, loadReviewCmd(m.conn, s.id(), s.Seq))
		}
		cmd = tea.Batch(refresh...)
	}
	m.layoutReview()
	return cmd
}

// do runs a call and reports its outcome in the review.
func (m *Model) reviewDo(busy string, closes bool, call func(ctx context.Context, conn *grpc.ClientConn) (string, error)) tea.Cmd {
	if m.conn == nil {
		return nil
	}
	m.review.busy, m.review.note = busy, ""
	conn, seq := m.conn, m.review.Seq
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		text, err := call(ctx, conn)
		return ReviewActionMsg{Seq: seq, Text: text, Err: err, Close: closes && err == nil}
	}
}

func (m *Model) reviewFinish(action string, closes bool) tea.Cmd {
	id, name := m.review.id(), m.review.name()
	return m.reviewDo("Working…", closes, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
		t, err := pb.NewSessionServiceClient(conn).FinishSession(ctx, &pb.FinishSessionRequest{
			ProjectId: id.ProjectId, TaskNumber: id.TaskNumber, Action: action,
		})
		switch {
		case t.GetVerifyState() == "checking":
			return name + " is being checked first", err
		case action == finishActionDiscard:
			return name + " discarded", err
		}
		return name + " merged", err
	})
}

func (s *reviewState) name() string { return fmt.Sprintf("#%04d", s.Task.GetTaskNumber()) }

func (s *reviewState) state() review.State {
	if s.Review == nil {
		return review.State{}
	}
	return review.StateOf(s.Review)
}

var reviewConfirms = map[review.Action]string{
	review.Undo:        "Undo this merge? A new commit takes the changes back out. (y/n)",
	review.Merge:       "Merge this work into the checked-out branch? (y/n)",
	review.MergeAnyway: "Merge although it did not pass? (y/n)",
	review.Discard:     "Discard this work? Its worktree and branch are deleted. (y/n)",
}

func (m *Model) handleReviewKey(msg tea.KeyMsg) tea.Cmd {
	s := &m.review
	if s.editor != nil {
		cmd := m.handleReviewEditorKey(msg)
		m.layoutReview()
		return cmd
	}
	k := msg.String()
	if s.confirm != "" {
		action := s.confirm
		s.confirm = ""
		if k == "y" || k == "Y" {
			return m.runReviewAction(action)
		}
		return nil
	}
	s.note = ""
	switch k {
	case "esc", "q":
		return m.closeReview()
	case "j", "down":
		s.move(1)
	case "k", "up":
		s.move(-1)
	case "pgdown", " ", "ctrl+d":
		s.move(max(1, s.height-2))
	case "pgup", "ctrl+u":
		s.move(-max(1, s.height-2))
	case "g", "home":
		s.move(-len(s.rows))
	case "G", "end":
		s.move(len(s.rows))
	case "]", "n":
		s.jumpFile(1)
	case "[", "p":
		s.jumpFile(-1)
	default:
		if s.busy == "" {
			cmd := m.reviewCommand(k)
			m.layoutReview()
			return cmd
		}
	}
	return nil
}

// reviewCommand handles the keys that do something with the work.
func (m *Model) reviewCommand(k string) tea.Cmd {
	s := &m.review
	st := s.state()
	first := func(actions ...review.Action) review.Action {
		for _, a := range actions {
			if st.Has(a) {
				return a
			}
		}
		return ""
	}
	switch k {
	case "e":
		if a := first(review.Reviewed, review.Dismiss, review.Unreview); a != "" {
			return m.runReviewAction(a)
		}
	case "r":
		if st.Has(review.Retry) {
			return m.runReviewAction(review.Retry)
		}
	case "m":
		s.confirm = first(review.Merge, review.MergeAnyway)
	case "u":
		s.confirm = first(review.Undo)
		if s.confirm == "" && s.Review.GetMergeCommit() != "" {
			s.note, s.noteErr = review.Sentence(s.Review.GetUndoBlocked()), true
		}
		if s.confirm != "" && s.Review.GetUndoBlocked() != "" {
			s.confirm, s.note, s.noteErr = "", review.Sentence(s.Review.GetUndoBlocked()), true
		}
	case "x":
		s.confirm = first(review.Discard)
	case "f":
		if st.Has(review.Finish) {
			m.openFinishMenu(s.Task.TaskNumber, s.Task.Title, s.Task.ResolvedFinish, "", false)
			m.finishMenu.ProjectID, m.finishMenu.FromReview = s.ProjectID, true
		}
	case "o":
		return m.toggleReviewApp()
	case "s":
		if st.Has(review.Changes) {
			s.edit(lineRef{}, "", s.Message, "What should change?")
		}
	case "c":
		if s.cursor < len(s.rows) && s.rows[s.cursor].Ref.Path != "" && st.Has(review.Changes) {
			row := s.rows[s.cursor]
			s.edit(row.Ref, row.Code, s.Comments[row.Ref].Text, "Comment on this line")
		} else if st.Has(review.Changes) {
			s.note, s.noteErr = "Move to a line of the diff to comment on it", false
		}
	}
	return nil
}

func (m *Model) runReviewAction(a review.Action) tea.Cmd {
	s := &m.review
	id, name := s.id(), s.name()
	switch a {
	case review.Reviewed, review.Dismiss, review.Unreview:
		seen := a != review.Unreview
		return m.reviewDo("Saving…", seen, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
			_, err := pb.NewReviewServiceClient(conn).SetReviewed(ctx, &pb.SetReviewedRequest{
				ProjectId: id.ProjectId, TaskNumbers: []int32{id.TaskNumber}, Reviewed: seen,
			})
			if !seen {
				return name + " is back in the Inbox", err
			}
			return name + " reviewed", err
		})
	case review.Retry:
		return m.reviewDo("Queueing…", true, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
			ready := "ready"
			_, err := pb.NewTaskServiceClient(conn).UpdateTask(ctx, &pb.UpdateTaskRequest{
				Meta: &pb.RequestMeta{Origin: "tui"}, ProjectId: id.ProjectId, TaskNumber: id.TaskNumber, Status: &ready,
			})
			return name + " is back in the queue", err
		})
	case review.Undo:
		return m.reviewDo("Undoing the merge…", false, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
			_, err := pb.NewReviewServiceClient(conn).UndoMerge(ctx, id)
			return "The merge of " + name + " was undone", err
		})
	case review.Merge, review.MergeAnyway:
		return m.reviewFinish("merge", false)
	case review.Discard:
		return m.reviewFinish(finishActionDiscard, true)
	}
	return nil
}

func (m *Model) toggleReviewApp() tea.Cmd {
	s := &m.review
	r := s.Review
	switch {
	case r == nil:
		return nil
	case r.GetApp().GetState() == "running":
		id := s.id()
		return m.reviewDo("Stopping the app…", false, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
			_, err := pb.NewReviewServiceClient(conn).StopApp(ctx, id)
			return "The app is stopped", err
		})
	case r.RunCommand == "":
		s.note = `Say how to start the app first: watchfire checks set --run "npm run dev"`
		s.noteErr = false
		return nil
	case r.RunBlocked != "":
		s.note, s.noteErr = review.Sentence(r.RunBlocked), true
		return nil
	}
	id := s.id()
	return m.reviewDo("Starting the app…", false, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
		_, err := pb.NewReviewServiceClient(conn).StartApp(ctx, id)
		return "The app is starting; its address appears above the changes", err
	})
}

// ── Comments and the message ─────────────────────────────────────

func (s *reviewState) edit(ref lineRef, code, text, placeholder string) {
	ta := textarea.New()
	ta.Placeholder = placeholder
	ta.ShowLineNumbers = false
	ta.SetWidth(max(20, s.width-4))
	ta.SetHeight(4)
	ta.SetValue(text)
	ta.Focus()
	s.editor, s.editing, s.code = &ta, ref, code
}

func (m *Model) handleReviewEditorKey(msg tea.KeyMsg) tea.Cmd {
	s := &m.review
	onLine := s.editing.Path != ""
	switch msg.String() {
	case "esc":
		// An unsent message is kept; a comment goes back to what it was.
		if !onLine {
			s.Message = s.editor.Value()
		}
		s.editor = nil
		return nil
	case "ctrl+s":
		text := strings.TrimSpace(s.editor.Value())
		s.editor = nil
		if !onLine {
			s.Message = text
			return m.sendReviewChanges()
		}
		if text == "" {
			delete(s.Comments, s.editing)
			return nil
		}
		s.Comments[s.editing] = reviewComment{s.editing, s.code, text}
		s.note, s.noteErr = "Added. Press s to send it", false
		return nil
	}
	ta, cmd := s.editor.Update(msg)
	s.editor = &ta
	return cmd
}

func (s *reviewState) sortedComments() []reviewComment {
	out := make([]reviewComment, 0, len(s.Comments))
	for _, c := range s.Comments {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Old && !b.Old
	})
	return out
}

func (m *Model) sendReviewChanges() tea.Cmd {
	s := &m.review
	if s.Message == "" && len(s.Comments) == 0 {
		s.note, s.noteErr = "Say what should change, or comment on a line first", true
		return nil
	}
	req := &pb.RequestChangesRequest{
		Meta: &pb.RequestMeta{Origin: "tui"}, ProjectId: s.ProjectID, TaskNumber: s.Task.TaskNumber, Message: s.Message,
	}
	for _, c := range s.sortedComments() {
		req.Comments = append(req.Comments, &pb.LineComment{Path: c.Path, Line: c.Line, OldSide: c.Old, Code: c.Code, Text: c.Text})
	}
	of := s.id()
	run := m.reviewDo("Sending…", true, func(ctx context.Context, conn *grpc.ClientConn) (string, error) {
		resp, err := pb.NewReviewServiceClient(conn).RequestChanges(ctx, req)
		return review.SentText(resp), err
	})
	if run == nil {
		return nil
	}
	return func() tea.Msg {
		msg, _ := run().(ReviewActionMsg)
		msg.Sent, msg.Of = msg.Err == nil, of
		return msg
	}
}

// ── Layout ───────────────────────────────────────────────────────

func (s *reviewState) move(delta int) {
	s.cursor = max(0, min(s.cursor+delta, len(s.rows)-1))
	s.scroll()
}

func (s *reviewState) jumpFile(dir int) {
	for i := s.cursor + dir; i >= 0 && i < len(s.rows); i += dir {
		if s.rows[i].File {
			s.cursor, s.top = i, i
			s.scroll()
			return
		}
	}
}

func (s *reviewState) scroll() {
	if s.cursor < s.top {
		s.top = s.cursor
	}
	if s.cursor >= s.top+s.height {
		s.top = s.cursor - s.height + 1
	}
	s.top = max(0, min(s.top, len(s.rows)-s.height))
}

// layoutReview rebuilds the rows for the current size and content. The
// cursor stays on its line of the diff when what is above it grows.
func (m *Model) layoutReview() {
	s := &m.review
	if s.Task == nil {
		return
	}
	var at lineRef
	if s.cursor < len(s.rows) {
		at = s.rows[s.cursor].Ref
	}
	s.width = max(40, m.width-8)
	s.height = max(4, m.height-9)
	if s.editor != nil {
		s.height = max(4, s.height-6)
		s.editor.SetWidth(max(20, s.width-4))
	}
	s.rows = s.buildRows(m.v12())
	if at.Path != "" && (s.cursor >= len(s.rows) || s.rows[s.cursor].Ref != at) {
		for i, r := range s.rows {
			if r.Ref == at {
				s.top += i - s.cursor
				s.cursor = i
				break
			}
		}
	}
	s.move(0)
}

func (s *reviewState) buildRows(full bool) []reviewRow {
	dim := lipgloss.NewStyle().Foreground(colorDim)
	bold := lipgloss.NewStyle().Bold(true)
	red := lipgloss.NewStyle().Foreground(colorRed)
	var rows []reviewRow
	text := func(st lipgloss.Style, prefix, body string) {
		for _, line := range wrapText(body, s.width-2-lipgloss.Width(prefix)) {
			rows = append(rows, reviewRow{Text: prefix + st.Render(line)})
		}
	}
	blank := func() { rows = append(rows, reviewRow{}) }

	if s.Err != nil {
		text(red, "", "Could not load the review: "+grpcErrText(s.Err))
		blank()
	}
	if p := s.state().Problem; p != "" {
		text(red, "", p)
		blank()
	} else if !full {
		if p := s.Task.GetMergeFailureReason() + s.Task.GetFailureReason(); p != "" {
			text(red, "", p)
			blank()
		}
	}
	if u := s.Task.GetPrUrl(); u != "" {
		text(dim, "", u)
		blank()
	}
	if v := s.Review.GetVerify(); v != nil && (len(v.Checks) > 0 || v.Review != nil || len(v.Conflicts) > 0) {
		rows = append(rows, reviewRow{Text: bold.Render("Checks")})
		for _, f := range v.Conflicts {
			text(red, "  ✗ ", "Conflict in "+f)
		}
		for _, c := range v.Checks {
			mark := lipgloss.NewStyle().Foreground(colorGreen).Render("✓")
			switch c.Status {
			case "running":
				mark = lipgloss.NewStyle().Foreground(colorCyan).Render("●")
			case "failed", "timed_out":
				mark = red.Render("✗")
			}
			took := time.Duration(c.DurationMs) * time.Millisecond
			if took >= time.Second {
				took = took.Round(100 * time.Millisecond)
			}
			label := cleanText(fmt.Sprintf("%s  %s  %s %s", c.Name, c.Command, strings.ReplaceAll(c.Status, "_", " "), took))
			rows = append(rows, reviewRow{Text: "  " + mark + " " + ansi.Truncate(label, s.width-6, "…")})
			if c.Status == "failed" || c.Status == "timed_out" {
				lines := strings.Split(strings.TrimRight(c.Output, "\n"), "\n")
				if len(lines) > 20 {
					lines = lines[len(lines)-20:]
				}
				text(dim, "    ", strings.Join(lines, "\n"))
			}
		}
		if r := v.Review; r != nil {
			switch {
			case r.Error != "":
				text(dim, "  ", fmt.Sprintf("%s did not review it: %s", r.Agent, r.Error))
			case r.Status == "running":
				text(dim, "  ", r.Agent+" is reviewing it")
			default:
				text(lipgloss.NewStyle(), "  ", fmt.Sprintf("%s says: %s", r.Agent, r.Text))
			}
		}
		blank()
	}
	if app := s.Review.GetApp(); app.GetState() != "" {
		line := "App " + app.State
		if app.State == "running" {
			line = "App is starting…"
			if app.Url != "" {
				line = "App runs at " + app.Url
			}
		}
		rows = append(rows, reviewRow{Text: bold.Render(ansi.Truncate(cleanText(line), s.width-2, "…"))})
		if app.State == "failed" {
			lines := strings.Split(strings.TrimRight(app.Output, "\n"), "\n")
			text(dim, "  ", strings.Join(lines[max(0, len(lines)-10):], "\n"))
		}
		blank()
	}
	if s.Message != "" && s.editor == nil {
		text(lipgloss.NewStyle().Foreground(colorYellow), "", "Not sent yet: "+s.Message)
		blank()
	}

	switch {
	case s.DiffErr != nil:
		text(red, "", "Could not load the changes: "+grpcErrText(s.DiffErr))
	case s.Diff == nil:
		rows = append(rows, reviewRow{Text: dim.Render("Loading the changes…")})
	case len(s.Diff.Files) == 0:
		rows = append(rows, reviewRow{Text: dim.Render("No files were changed.")})
	default:
		rows = append(rows, reviewRow{Text: bold.Render("Changes") + dim.Render(fmt.Sprintf("  %d file%s, +%d -%d",
			len(s.Diff.Files), plural(len(s.Diff.Files)), s.Diff.TotalAdditions, s.Diff.TotalDeletions))})
		if s.Diff.Truncated {
			rows = append(rows, reviewRow{Text: dim.Render("Too long to show in full.")})
		}
		for _, f := range s.Diff.Files {
			blank()
			rows = append(rows, s.fileRows(f)...)
		}
	}
	return rows
}

var fileStatusWords = map[pb.FileDiff_Status]string{
	pb.FileDiff_ADDED: "new", pb.FileDiff_DELETED: "deleted", pb.FileDiff_RENAMED: "renamed",
}

func (s *reviewState) fileRows(f *pb.FileDiff) []reviewRow {
	dim := lipgloss.NewStyle().Foreground(colorDim)
	label := cleanText(f.Path)
	if f.OldPath != "" && f.OldPath != f.Path {
		label = cleanText(f.OldPath) + " → " + label
	}
	word := fileStatusWords[f.Status]
	rows := []reviewRow{{
		File: true,
		Text: lipgloss.NewStyle().Foreground(colorCyan).Bold(true).Render(ansi.TruncateLeft(label, max(0, lipgloss.Width(label)-(s.width-12)), "…")) + dim.Render(" "+word),
	}}
	if len(f.Hunks) == 0 {
		return append(rows, reviewRow{Text: dim.Render("No text was changed.")})
	}
	for _, h := range f.Hunks {
		if len(h.Lines) == 0 {
			body := h.Header
			if body == "" {
				body = "Binary file"
			}
			rows = append(rows, reviewRow{Text: dim.Render(cleanText(body))})
			continue
		}
		rows = append(rows, reviewRow{Text: dim.Render(ansi.Truncate(cleanText(fmt.Sprintf("── line %d %s", h.NewStart, h.Header)), s.width-2, "…"))})
		oldN, newN := h.OldStart, h.NewStart
		for _, l := range h.Lines {
			ref, sign, st := lineRef{Path: f.Path, Line: newN}, " ", lipgloss.NewStyle()
			switch l.Kind {
			case pb.DiffLine_ADD:
				sign, st = "+", st.Foreground(colorGreen)
				newN++
			case pb.DiffLine_DEL:
				ref.Line, ref.Old = oldN, true
				sign, st = "-", st.Foreground(colorRed)
				oldN++
			default:
				oldN++
				newN++
			}
			number := fmt.Sprintf("%5d ", ref.Line)
			for i, part := range wrapCode(cleanText(l.Text), s.width-10) {
				if i > 0 {
					number, sign = "      ", " "
				}
				rows = append(rows, reviewRow{Text: dim.Render(number) + st.Render(sign+" "+part), Ref: ref, Code: l.Text})
			}
			if c, ok := s.Comments[ref]; ok {
				for _, line := range wrapText(c.Text, s.width-12) {
					rows = append(rows, reviewRow{Text: lipgloss.NewStyle().Foreground(colorYellow).Render("      ┃ " + line), Ref: ref, Code: l.Text})
				}
			}
		}
	}
	return rows
}

func wrapText(s string, width int) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		out = append(out, strings.Split(ansi.Wrap(cleanText(line), max(10, width), ""), "\n")...)
	}
	return out
}

func wrapCode(s string, width int) []string {
	return strings.Split(ansi.Hardwrap(s, max(10, width), true), "\n")
}

// ── View ─────────────────────────────────────────────────────────

func renderReview(s reviewState) string {
	dim := lipgloss.NewStyle().Foreground(colorDim)
	inner := s.width
	st := s.state()

	title := ansi.Truncate(fmt.Sprintf("%s  %s", s.name(), cleanText(s.Task.GetTitle())), inner, "…")
	color := map[review.Tone]lipgloss.AdaptiveColor{
		review.Good: colorGreen, review.Warn: colorYellow, review.Bad: colorRed, review.Busy: colorCyan, review.Plain: colorDim,
	}[st.Tone]
	content := []string{
		lipgloss.NewStyle().Foreground(colorOrange).Bold(true).Render(title),
		lipgloss.NewStyle().Foreground(color).Render(st.Headline),
		"",
	}
	end := min(len(s.rows), s.top+s.height)
	for i := s.top; i < end; i++ {
		bar := "  "
		if i == s.cursor {
			bar = lipgloss.NewStyle().Foreground(colorOrange).Render("▌ ")
		}
		content = append(content, bar+ansi.Truncate(s.rows[i].Text, inner-2, "…"))
	}
	for i := end - s.top; i < s.height; i++ {
		content = append(content, "")
	}
	content = append(content, "")

	switch {
	case s.editor != nil:
		label, hint := "Request changes", "Ctrl+s send · Esc close"
		if s.editing.Path != "" {
			label = fmt.Sprintf("Comment on %s, line %d", s.editing.Path, s.editing.Line)
			hint = "Ctrl+s add · Esc cancel"
		} else {
			if n := len(s.Comments); n > 0 {
				label += fmt.Sprintf(" with %d comment%s", n, plural(n))
			}
			hint += " · " + review.ChangesHint(s.Review)
		}
		content = append(content, lipgloss.NewStyle().Bold(true).Render(ansi.Truncate(label, inner, "…")), s.editor.View(),
			dim.Render(ansi.Truncate(hint, inner, "…")))
	case s.confirm != "":
		content = append(content, lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render(ansi.Truncate(reviewConfirms[s.confirm], inner, "…")))
	case s.busy != "":
		content = append(content, lipgloss.NewStyle().Foreground(colorCyan).Render(s.busy))
	case s.note != "":
		c := colorGreen
		if s.noteErr {
			c = colorRed
		}
		content = append(content, lipgloss.NewStyle().Foreground(c).Render(ansi.Truncate(review.OneLine(cleanText(s.note)), inner, "…")))
	default:
		content = append(content, dim.Render(ansi.Truncate(s.hints(), inner, "…")))
	}
	return reviewBoxStyle.Width(inner + 2).Render(strings.Join(content, "\n"))
}

// hints lists the keys that do something here, the suggested one first.
func (s *reviewState) hints() string {
	labels := map[review.Action]string{
		review.Reviewed: "e mark reviewed", review.Dismiss: "e dismiss", review.Unreview: "e mark not reviewed",
		review.Retry: "r try again", review.Changes: "s request changes", review.Undo: "u undo merge",
		review.Merge: "m merge", review.MergeAnyway: "m merge anyway", review.Finish: "f more ways", review.Discard: "x discard",
	}
	st := s.state()
	out := make([]string, 0, len(st.Actions)+4)
	for _, a := range st.Actions {
		out = append(out, labels[a])
		if a == review.Changes {
			out = append(out, "c comment")
		}
	}
	if s.Review.GetApp().GetState() == "running" {
		out = append(out, "o stop the app")
	} else if s.Review.GetRunCommand() != "" && s.Review.GetRunBlocked() == "" {
		out = append(out, "o run the app")
	}
	return strings.Join(append(out, "]/[ next file", "Esc back"), " · ")
}
