package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	pb "github.com/watchfire-io/watchfire/proto"
)

func press(m *Model, keys ...string) {
	for _, k := range keys {
		msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "ctrl+s":
			msg = tea.KeyMsg{Type: tea.KeyCtrlS}
		}
		m.handleKey(msg)
	}
}

func reviewModel(t *testing.T, w, h int) *Model {
	t.Helper()
	m := NewModel("p", &programRef{})
	m.width, m.height, m.connected = w, h, true
	m.applyDaemonStatus(&pb.DaemonStatus{ApiLevel: apiLevelV12})
	task := &pb.Task{TaskNumber: 7, Title: "Round the total", Status: "done"}
	m.openReview("p", task, false)
	m.handleReviewMsg(ReviewLoadedMsg{Seq: m.review.Seq, Review: &pb.Review{Task: task, MergeCommit: "abc", TargetBranch: "main"}})
	m.handleReviewMsg(ReviewDiffMsg{Seq: m.review.Seq, Diff: &pb.FileDiffSet{TotalAdditions: 1, TotalDeletions: 1, Files: []*pb.FileDiff{
		{Path: "a.go", Hunks: []*pb.Hunk{{OldStart: 10, NewStart: 20, Lines: []*pb.DiffLine{
			{Text: "same"},
			{Kind: pb.DiffLine_DEL, Text: "\told\x1b[2Jline"},
			{Kind: pb.DiffLine_ADD, Text: "\tnew " + strings.Repeat("wide ", 60)},
		}}}},
		{Path: "b.go", Status: pb.FileDiff_ADDED},
	}}})
	return &m
}

func TestReviewCommentsGoOnTheRightLine(t *testing.T) {
	m := reviewModel(t, 100, 30)
	press(m, "]", "j", "j", "j") // file, hunk, "same", the removed line
	press(m, "c", "Keep this", "ctrl+s")
	press(m, "j", "j", "c", "Shorter", "ctrl+s") // past the comment, to the added line
	got := m.review.sortedComments()
	want := []reviewComment{
		{lineRef{"a.go", 11, true}, "\told\x1b[2Jline", "Keep this"},
		{lineRef{"a.go", 21, false}, "\tnew " + strings.Repeat("wide ", 60), "Shorter"},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("comments = %+v\nwant %+v", got, want)
	}

	// They outlive a refresh, a failed send and closing the review.
	m.handleReviewMsg(ReviewActionMsg{Seq: m.review.Seq, Err: errors.New("no")})
	press(m, "esc")
	if m.activeOverlay != overlayNone {
		t.Fatal("Esc should close the review")
	}
	m.openReview("p", m.review.Task, false)
	if len(m.review.Comments) != 2 {
		t.Fatal("comments were lost")
	}
	m.handleReviewMsg(ReviewActionMsg{Seq: m.review.Seq, Sent: true, Of: m.review.id(), Close: true})
	if len(m.review.Comments) != 0 || m.activeOverlay != overlayNone {
		t.Fatal("sending should clear the comments and close the review")
	}
}

func TestReviewKeepsItsPlaceAndIgnoresLateAnswers(t *testing.T) {
	m := reviewModel(t, 100, 14)
	press(m, "]", "j", "j", "j")
	at := m.review.rows[m.review.cursor].Ref
	r := &pb.Review{Task: m.review.Task, MergeCommit: "abc", Verify: &pb.VerifyResult{Status: "failed", Checks: []*pb.CheckResult{
		{Name: "test", Status: "failed", Output: strings.Repeat("line\n", 40)},
	}}}
	m.handleReviewMsg(ReviewLoadedMsg{Seq: m.review.Seq, Review: r})
	if got := m.review.rows[m.review.cursor].Ref; got != at {
		t.Fatalf("cursor moved from %v to %v", at, got)
	}
	m.handleReviewMsg(ReviewLoadedMsg{Seq: m.review.Seq - 1, Review: &pb.Review{Task: &pb.Task{TaskNumber: 1}}})
	if m.review.Task.TaskNumber != 7 {
		t.Fatal("an answer to an earlier review replaced this one")
	}
}

func TestReviewAsksBeforeUndoing(t *testing.T) {
	m := reviewModel(t, 100, 30)
	press(m, "u")
	if m.review.confirm == "" {
		t.Fatal("undo should ask first")
	}
	press(m, "n")
	if m.review.confirm != "" || m.review.busy != "" {
		t.Fatal("n should cancel")
	}
	m.review.Review.UndoBlocked = "later work builds on it"
	press(m, "u")
	if m.review.confirm != "" || !strings.Contains(renderReview(m.review), "Later work builds on it") {
		t.Fatal("a blocked undo should say why")
	}
}

func TestReviewAndInboxFitTheScreen(t *testing.T) {
	items := make([]*pb.InboxItem, 0, 30)
	for i := range 30 {
		items = append(items, &pb.InboxItem{Kind: "review", ProjectName: "p", ProjectId: "p",
			Title: strings.Repeat("long ", 40), Task: &pb.Task{TaskNumber: int32(i + 1)}})
	}
	for _, size := range [][2]int{{80, 24}, {60, 20}, {200, 60}} {
		w, h := size[0], size[1]
		m := reviewModel(t, w, h)
		press(m, "]", "s") // the editor takes the most room
		m.layoutReview()
		s := inboxState{Items: items, Loaded: true, cursor: 29}
		for name, view := range map[string]string{"review": renderReview(m.review), "inbox": renderInbox(s, w-6, h, time.Now())} {
			if lipgloss.Width(view) > w || lipgloss.Height(view) > h-1 {
				t.Errorf("%s is %dx%d on a %dx%d screen", name, lipgloss.Width(view), lipgloss.Height(view), w, h)
			}
			if strings.Contains(view, "\x1b[2J") {
				t.Errorf("%s lets control sequences through", name)
			}
		}
		if !strings.Contains(stripSGR(renderInbox(s, w-6, h, time.Now())), "#0030") {
			t.Errorf("the selected item is out of view at %dx%d", w, h)
		}
	}
}

func TestInboxKeepsItsSelection(t *testing.T) {
	item := func(kind string, n int32) *pb.InboxItem {
		return &pb.InboxItem{Kind: kind, NeedsYou: kind != "review", ProjectId: "p", Task: &pb.Task{TaskNumber: n}}
	}
	s := inboxState{}
	s.set([]*pb.InboxItem{item("checks_failed", 1), item("review", 2), item("review", 3)})
	s.cursor = 1
	s.set([]*pb.InboxItem{item("checks_failed", 9), item("checks_failed", 1), item("review", 2), item("review", 3)})
	if s.selected().Task.TaskNumber != 2 {
		t.Fatal("selection should follow its item")
	}
	s.set([]*pb.InboxItem{item("checks_failed", 9), item("checks_failed", 1), item("review", 3)})
	if s.selected().Task.TaskNumber != 3 || s.needsYou() != 2 {
		t.Fatal("selection should go to the next item")
	}
	s.set(nil)
	if s.selected() != nil {
		t.Fatal("nothing left to select")
	}
}

// While the finished work is checked, its agent still counts as running.
func TestEndedOutputIsNotReplayed(t *testing.T) {
	m := NewModel("p", &programRef{})
	status := func(task int32) AgentStatusMsg {
		return AgentStatusMsg{Status: &pb.AgentStatus{IsRunning: true, Mode: "start-all", TaskNumber: task}}
	}
	m.handleMessage(status(1))
	if !m.subscribed {
		t.Fatal("a running agent should be followed")
	}
	m.handleMessage(ScreenEndedMsg{Gen: m.streamGen})
	m.handleMessage(status(1))
	if m.subscribed {
		t.Fatal("the ended output was opened again")
	}
	m.handleMessage(status(2))
	if !m.subscribed {
		t.Fatal("the next task's agent should be followed")
	}
}
