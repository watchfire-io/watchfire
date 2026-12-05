package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/watchfire-io/watchfire/proto"
)

func TestPRBadgeText(t *testing.T) {
	cases := []struct {
		name string
		task *pb.Task
		want string // "" = no badge
		attn bool
	}{
		{"no PR", &pb.Task{TaskNumber: 1}, "", false},
		{"nil", nil, "", false},
		{"unclassified PR keeps the plain label", &pb.Task{PrUrl: "https://x/pull/9"}, "PR", false},
		{"unclassified with number", &pb.Task{PrUrl: "https://x/pull/9", PrNumber: 9}, "PR#9", false},
		{"open, nothing known", &pb.Task{PrState: "open", PrNumber: 77}, "PR#77", false},
		{"open passing approved", &pb.Task{PrState: "open", PrNumber: 77, PrChecks: "passing", PrReview: "approved"}, "PR#77 ✓ +", false},
		{"open pending", &pb.Task{PrState: "open", PrNumber: 77, PrChecks: "pending"}, "PR#77 ●", false},
		{"failing + changes requested", &pb.Task{PrState: "open", PrNumber: 77, PrChecks: "failing", PrReview: "changes_requested", PrNeedsAttention: true}, "PR#77 ✗ ±", true},
		{"changes requested only", &pb.Task{PrState: "open", PrNumber: 5, PrReview: "changes_requested", PrNeedsAttention: true}, "PR#5 ±", true},
		{"draft failing", &pb.Task{PrState: "draft", PrNumber: 8, PrChecks: "failing"}, "PR#8 draft ✗", false},
		// A PR that can no longer change shows its state alone.
		{"merged", &pb.Task{PrState: "merged", PrNumber: 12, PrChecks: "failing", PrReview: "approved"}, "PR#12 merged", false},
		{"closed", &pb.Task{PrState: "closed", PrNumber: 13, PrChecks: "passing"}, "PR#13 closed", false},
		{"number unknown", &pb.Task{PrState: "open", PrChecks: "passing"}, "PR ✓", false},
	}
	for _, c := range cases {
		badge, ok := prBadge(c.task)
		if c.want == "" {
			if ok {
				t.Errorf("%s: expected no badge, got %q", c.name, badge.Text())
			}
			continue
		}
		if !ok || badge.Text() != c.want {
			t.Errorf("%s: badge = %q (ok=%v), want %q", c.name, badge.Text(), ok, c.want)
		}
		if badge.Attention != c.attn {
			t.Errorf("%s: attention = %v, want %v", c.name, badge.Attention, c.attn)
		}
		// Colours add nothing to, and take nothing from, the text.
		if got := stripANSI(badge.Render()); got != c.want {
			t.Errorf("%s: rendered text = %q, want %q", c.name, got, c.want)
		}
		if len([]rune(c.want)) > 14 {
			t.Errorf("%s: badge %q is too long to sit in front of a title", c.name, c.want)
		}
	}
}

func TestPRBadgeOnTaskRow(t *testing.T) {
	tl := NewTaskList()
	tl.SetTasks([]*pb.Task{
		{TaskNumber: 7, Title: "Fix parser", Status: "done", PrUrl: "u", PrState: "open", PrNumber: 77, PrChecks: "failing", PrReview: "changes_requested", PrNeedsAttention: true},
		{TaskNumber: 8, Title: "Shipped", Status: "done", PrUrl: "u", PrState: "merged", PrNumber: 78},
		{TaskNumber: 9, Title: "No PR", Status: "ready"},
	})
	out := renderRow(t, tl, 100)
	for _, want := range []string{"#0007 PR#77 ✗ ± Fix parser", "#0008 PR#78 merged Shipped", "#0009 No PR"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	// On a narrow panel the title gives way, never the badge.
	if narrow := renderRow(t, tl, 34); !strings.Contains(narrow, "PR#77 ✗ ±") {
		t.Errorf("badge should survive a narrow panel:\n%s", narrow)
	}
}

func prTasks() []*pb.Task {
	return []*pb.Task{
		{TaskNumber: 2, Title: "Plain", Status: "ready"},
		{TaskNumber: 7, Title: "Open PR", Status: "done", PrUrl: "u", PrState: "open", PrNumber: 77, PrChecks: "failing", PrNeedsAttention: true},
		{TaskNumber: 8, Title: "Merged PR", Status: "done", PrUrl: "u", PrState: "merged", PrNumber: 78},
		{TaskNumber: 9, Title: "Draft PR", Status: "done", PrUrl: "u", PrState: "draft", PrNumber: 79},
	}
}

func prModel(t *testing.T, apiLevel int32, tasks []*pb.Task) *Model {
	t.Helper()
	m := v11TestModel(t, apiLevel)
	m.tasks = tasks
	m.taskList.SetTasks(tasks)
	m.sessList().SetTasks(tasks)
	return m
}

func TestFollowUpKeyOnlyOnOpenOrDraftPR(t *testing.T) {
	m := prModel(t, 11, prTasks())
	press := func(num int32) bool {
		t.Helper()
		m.activeOverlay, m.sessionForm = overlayNone, nil
		m.taskList.SelectTaskByNumber(num)
		m.handleTaskListKey(keyRunes("F"))
		return m.activeOverlay == overlayNewSession
	}
	if press(2) {
		t.Fatalf("F on a task without a PR must do nothing")
	}
	if press(8) {
		t.Fatalf("F on a merged PR must do nothing")
	}
	if !press(9) {
		t.Fatalf("F on a draft PR should open the follow-up overlay")
	}
	if !press(7) {
		t.Fatalf("F on an open PR should open the follow-up overlay")
	}
	if m.sessionForm.followUpTask != 7 {
		t.Fatalf("overlay targets task %d, want 7", m.sessionForm.followUpTask)
	}
	if view := stripANSI(m.sessionForm.View()); !strings.Contains(view, "Follow up on PR #77 — instruction (optional)") {
		t.Fatalf("overlay title missing:\n%s", view)
	}

	// Enter starts the follow-up; an error stays in the overlay verbatim.
	m.handleKey(keyRunes("fix lint"))
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil || !m.sessionForm.Busy() {
		t.Fatalf("Enter should call StartFollowUp")
	}
	m.handleMessage(SessionStartedMsg{Err: status.Error(codes.FailedPrecondition, "a follow-up for task #0007 is already in progress")})
	if m.activeOverlay != overlayNewSession || m.err != nil {
		t.Fatalf("the error belongs in the overlay, which stays open")
	}
	if view := stripANSI(m.sessionForm.View()); !strings.Contains(view, "a follow-up for task #0007 is already in progress") {
		t.Fatalf("daemon message should be shown verbatim:\n%s", view)
	}

	// Success attaches exactly like a new session.
	m.handleMessage(SessionStartedMsg{Session: &pb.Session{
		SessionId: "s-fu", TaskNumber: 20, Title: "Follow-up", Mode: "session", Kind: "session", State: "running", IsRunning: true,
	}})
	if m.activeOverlay != overlayNone || m.attachedSessionID != "s-fu" {
		t.Fatalf("follow-up should close the overlay and attach; overlay=%d attached=%q", m.activeOverlay, m.attachedSessionID)
	}

	// Old daemon: the key is inert even on an open PR.
	old := prModel(t, 0, prTasks())
	old.taskList.SelectTaskByNumber(7)
	if cmd := old.handleTaskListKey(keyRunes("F")); cmd != nil || old.activeOverlay != overlayNone {
		t.Fatalf("F must be inert against an old daemon")
	}
	if cmd := old.handleTaskListKey(keyRunes("P")); cmd != nil {
		t.Fatalf("P must be inert against an old daemon")
	}
}

func TestPullRequestHintsOnlyWhenTheyApply(t *testing.T) {
	bar := func(m *Model) string { return stripANSI(getKeyHints(m, m.width-30)) }

	m := prModel(t, 11, prTasks())
	m.width = 400 // wide enough that no hint is dropped for space
	m.taskList.SelectTaskByNumber(7)
	if got := bar(m); !strings.Contains(got, "F follow up") || !strings.Contains(got, "P refresh PRs") {
		t.Fatalf("open PR selected: both hints expected, got %q", got)
	}
	m.taskList.SelectTaskByNumber(2)
	if got := bar(m); strings.Contains(got, "follow up") || !strings.Contains(got, "P refresh PRs") {
		t.Fatalf("no PR on the row: only the refresh hint expected, got %q", got)
	}
	m.taskList.SelectTaskByNumber(8)
	if got := bar(m); strings.Contains(got, "follow up") {
		t.Fatalf("merged PR: no follow-up hint, got %q", got)
	}

	// A project with no open PRs sees neither hint, and P does nothing.
	none := prModel(t, 11, []*pb.Task{
		{TaskNumber: 2, Title: "Plain", Status: "ready"},
		{TaskNumber: 8, Title: "Merged PR", Status: "done", PrUrl: "u", PrState: "merged", PrNumber: 78},
	})
	none.width = 400
	if got := bar(none); strings.Contains(got, "follow up") || strings.Contains(got, "refresh PRs") {
		t.Fatalf("no open PRs: no PR hints, got %q", got)
	}
	if cmd := none.handleTaskListKey(keyRunes("P")); cmd != nil || none.prRefreshing {
		t.Fatalf("P must be inactive without an open PR")
	}

	// Old daemon: nothing, even with open PRs loaded.
	old := prModel(t, 0, prTasks())
	old.width = 400
	old.taskList.SelectTaskByNumber(7)
	if got := bar(old); strings.Contains(got, "follow up") || strings.Contains(got, "refresh PRs") {
		t.Fatalf("old daemon: no PR hints, got %q", got)
	}
}

func TestRefreshPullRequests(t *testing.T) {
	m := prModel(t, 11, prTasks())
	if cmd := m.handleTaskListKey(keyRunes("P")); cmd == nil || !m.prRefreshing {
		t.Fatalf("P should call RefreshPullRequests")
	}
	// A second press while one is in flight does not stack another call.
	if cmd := m.handleTaskListKey(keyRunes("P")); cmd != nil {
		t.Fatalf("P while refreshing must not issue a second RPC")
	}

	m.handleMessage(PullRequestsRefreshedMsg{Err: status.Error(codes.Unavailable, "gh CLI not found on PATH")})
	if m.prRefreshing || m.err == nil || m.err.Error() != "gh CLI not found on PATH" {
		t.Fatalf("failure should show the daemon's text; err=%v", m.err)
	}

	m.err = nil
	m.handleTaskListKey(keyRunes("P"))
	if cmd := m.handlePullRequestsRefreshed(PullRequestsRefreshedMsg{Tasks: prTasks()}); cmd == nil {
		t.Fatalf("success should reload the tasks")
	}
	if m.statusMessage != "PRs refreshed" || !m.showSaved || m.prRefreshing {
		t.Fatalf("success note missing: %q", m.statusMessage)
	}
}

func TestFollowUpSessionRowAndFinishMenu(t *testing.T) {
	tasks := append(prTasks(),
		&pb.Task{TaskNumber: 20, Title: "Follow-up: fix lint", Status: "ready", Kind: "session", FollowUpOf: 7},
		&pb.Task{TaskNumber: 21, Title: "Scratch", Status: "ready", Kind: "session"},
	)
	followUp := &pb.Session{SessionId: "s-fu", TaskNumber: 20, Title: "Follow-up: fix lint", Mode: "session", Kind: "session", State: "running", Slot: 2, Agent: "codex", IsRunning: true}
	scratch := &pb.Session{TaskNumber: 21, Title: "Scratch", Kind: "session", State: "ready_to_finish", FinishAction: "ask"}

	if got := followUpLabel(tasks, followUp); got != "↳ follow-up to #0007" {
		t.Fatalf("follow-up label = %q", got)
	}
	for _, s := range []*pb.Session{scratch, {TaskNumber: 99}, {SessionId: "", Mode: "chat", IsRunning: true}, nil} {
		if got := followUpLabel(tasks, s); got != "" {
			t.Fatalf("only follow-ups get the label, got %q for %+v", got, s)
		}
	}
	// The backing task not loaded yet: no label rather than a wrong one.
	if got := followUpLabel(nil, followUp); got != "" {
		t.Fatalf("no tasks loaded → no label, got %q", got)
	}

	m := prModel(t, 11, tasks)
	m.applySessions(SessionsLoadedMsg{Sessions: []*pb.Session{followUp, scratch}, Seq: 1})
	m.sessList().SetHeight(20)
	out := stripANSI(m.sessList().View(110))
	if !strings.Contains(out, "#0020 Follow-up: fix lint  ↳ follow-up to #0007 · codex · slot 2") {
		t.Fatalf("follow-up row should name the original task:\n%s", out)
	}
	if strings.Count(out, "↳ follow-up") != 1 {
		t.Fatalf("only the follow-up row carries the label:\n%s", out)
	}

	// Finish menu: Push is pre-selected and explained for a follow-up…
	selectSessionRow(t, m, "run:s-fu")
	m.handleTaskListKey(keyRunes("f"))
	if m.finishMenu == nil || m.finishMenu.Selected() != "push" {
		t.Fatalf("a follow-up's finish menu should pre-select Push branch")
	}
	if !strings.Contains(stripANSI(m.finishMenu.View(80)), finishMenuFollowUpHint) {
		t.Fatalf("the follow-up hint should be shown")
	}
	// …and an ordinary session is unaffected.
	m.activeOverlay, m.finishMenu = overlayNone, nil
	selectSessionRow(t, m, "task:21")
	m.handleTaskListKey(keyRunes("f"))
	if m.finishMenu == nil || m.finishMenu.Selected() != "pr" || strings.Contains(stripANSI(m.finishMenu.View(80)), finishMenuFollowUpHint) {
		t.Fatalf("an ordinary session's finish menu must not change")
	}
}
