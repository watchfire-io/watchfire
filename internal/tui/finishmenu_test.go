package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "github.com/watchfire-io/watchfire/proto"
)

func TestFinishMenuListsTheSixActions(t *testing.T) {
	want := []string{"pr", "push", "merge", "keep_branch", "keep_worktree", "discard"}
	if len(finishOptions) != len(want) {
		t.Fatalf("expected %d finish actions, got %d", len(want), len(finishOptions))
	}
	view := stripANSI(NewFinishMenu(7, "Refactor parser", "", "", false).View(80))
	for i, o := range finishOptions {
		if o.Action != want[i] {
			t.Errorf("option %d = %q, want %q", i, o.Action, want[i])
		}
		if o.Desc == "" || !strings.Contains(view, o.Label) {
			t.Errorf("option %q needs a description and must be listed", o.Action)
		}
	}
	if !strings.Contains(view, "Finish #0007 — Refactor parser") {
		t.Errorf("title missing from:\n%s", view)
	}
}

func TestFinishMenuPreselectsConfiguredAction(t *testing.T) {
	if got := NewFinishMenu(1, "", "merge", "", false).Selected(); got != "merge" {
		t.Errorf("preselect merge → %q", got)
	}
	// "ask", legacy and (never preselected) discard start at the top.
	for _, pre := range []string{"ask", "", "discard"} {
		if got := NewFinishMenu(1, "", pre, "", false).Selected(); got != "pr" {
			t.Errorf("preselect %q → %q, want pr", pre, got)
		}
	}
}

func TestFinishMenuNavigationAndRun(t *testing.T) {
	f := NewFinishMenu(7, "x", "", "", false)

	// Cursor is clamped at both ends.
	f.HandleKey("up")
	if f.Selected() != "pr" {
		t.Fatalf("cursor should stay on the first action")
	}
	for i := 0; i < 20; i++ {
		f.HandleKey("j")
	}
	if f.Selected() != "discard" {
		t.Fatalf("cursor should stop on the last action, got %q", f.Selected())
	}
	f.HandleKey("k")
	f.HandleKey("k")
	f.HandleKey("k")
	if f.Selected() != "merge" {
		t.Fatalf("expected merge, got %q", f.Selected())
	}

	action, closed := f.HandleKey("enter")
	if action != "merge" || closed {
		t.Fatalf("Enter should run merge and keep the menu open; got (%q, %v)", action, closed)
	}
	if !f.Busy() {
		t.Fatalf("menu should be busy while FinishSession runs")
	}
	// While busy, nothing can start a second action.
	for _, k := range []string{"enter", "j", "y", "q"} {
		if a, c := f.HandleKey(k); a != "" || c {
			t.Fatalf("key %q must be ignored while busy; got (%q, %v)", k, a, c)
		}
	}
	if f.Selected() != "merge" {
		t.Fatalf("cursor moved while busy")
	}
}

func TestFinishMenuDiscardNeedsConfirmation(t *testing.T) {
	f := NewFinishMenu(7, "x", "", "", false)
	for f.Selected() != "discard" {
		f.HandleKey("down")
	}

	action, closed := f.HandleKey("enter")
	if action != "" || closed || !f.Confirming() || f.Busy() {
		t.Fatalf("Enter on Discard must only ask; got action=%q closed=%v confirming=%v busy=%v", action, closed, f.Confirming(), f.Busy())
	}
	if !strings.Contains(stripANSI(f.View(80)), "Discard #0007?") {
		t.Fatalf("confirmation prompt should be shown")
	}

	// Anything but y does not discard; n / Esc go back to the list.
	if a, _ := f.HandleKey("enter"); a != "" || !f.Confirming() {
		t.Fatalf("Enter must not confirm a discard")
	}
	if a, c := f.HandleKey("n"); a != "" || c || f.Confirming() {
		t.Fatalf("n should cancel the confirmation and keep the menu open")
	}
	f.HandleKey("enter")
	if a, c := f.HandleKey("esc"); a != "" || c || f.Confirming() {
		t.Fatalf("Esc should cancel the confirmation, not close the menu")
	}

	f.HandleKey("enter")
	if a, c := f.HandleKey("y"); a != "discard" || c || !f.Busy() || f.Confirming() {
		t.Fatalf("y should run discard; got action=%q closed=%v", a, c)
	}
}

func TestFinishMenuErrorKeepsItOpen(t *testing.T) {
	f := NewFinishMenu(7, "x", "", "", false)
	f.HandleKey("enter") // pr
	f.Fail("gh: not authenticated")
	if f.Busy() || f.Err() != "gh: not authenticated" {
		t.Fatalf("a refusal should re-enable the menu and show the message")
	}
	if !strings.Contains(stripANSI(f.View(80)), "gh: not authenticated") {
		t.Fatalf("the daemon's message should be rendered inline")
	}
	// Another choice can be made; starting it clears the stale error.
	f.HandleKey("down")
	if a, _ := f.HandleKey("enter"); a != "push" || f.Err() != "" {
		t.Fatalf("retry with another action failed: action=%q err=%q", a, f.Err())
	}

	// Esc closes an idle menu.
	g := NewFinishMenu(7, "x", "", "earlier failure\ndetails", false)
	if g.Err() != "earlier failure" {
		t.Fatalf("an earlier finish_error should be shown (first line), got %q", g.Err())
	}
	if a, c := g.HandleKey("esc"); a != "" || !c {
		t.Fatalf("Esc should close the menu")
	}
}

func TestFinishKeyOpensMenuOnlyWhereItApplies(t *testing.T) {
	m := v11TestModel(t, 11)
	m.tasks = []*pb.Task{
		{TaskNumber: 2, Title: "Plain", Status: "ready"},
		{TaskNumber: 3, Title: "Waiting", Status: "done", FinishState: "pending", ResolvedFinish: "push"},
	}
	m.taskList.SetTasks(m.tasks)
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})

	open := func(key string, k tea.KeyMsg) *FinishMenu {
		t.Helper()
		m.activeOverlay, m.finishMenu = overlayNone, nil
		if strings.HasPrefix(key, "tasknum:") {
			m.leftTab = tabTasks
			m.taskList.SelectTaskByNumber(map[string]int32{"tasknum:2": 2, "tasknum:3": 3}[key])
		} else {
			selectSessionRow(t, m, key)
		}
		// Through the panel, so each key reaches the tab it was pressed on.
		m.handleLeftPanelKey(k)
		if m.activeOverlay != overlayFinishMenu {
			return nil
		}
		return m.finishMenu
	}
	f := keyRunes("f")
	enter := tea.KeyMsg{Type: tea.KeyEnter}

	// Waiting work: f and Enter both open it, preselecting its action.
	if fm := open("task:4", f); fm == nil || fm.TaskNumber != 4 || fm.Selected() != "pr" || fm.Err() == "" {
		t.Fatalf("f on a ready-to-finish row should open the menu with its action and last error; got %+v", fm)
	}
	if fm := open("task:5", enter); fm == nil || fm.TaskNumber != 5 {
		t.Fatalf("Enter on a ready-to-finish row should open the menu")
	}
	// A running hand-started session can be finished too.
	if fm := open("run:s-run", f); fm == nil || fm.TaskNumber != 7 || !fm.Running {
		t.Fatalf("f on a running hand-started session should open the menu")
	}
	// A running queue task cannot — it finishes through its own lifecycle.
	if fm := open("run:s-ask", f); fm != nil {
		t.Fatalf("f on a running queue task must not open the menu")
	}
	// Task rows: only when a finish is pending.
	if fm := open("tasknum:3", f); fm == nil || fm.TaskNumber != 3 || fm.Selected() != "push" {
		t.Fatalf("f on a task that needs a finish should open the menu")
	}
	if fm := open("tasknum:2", f); fm != nil {
		t.Fatalf("f on an ordinary task must do nothing")
	}
}

func TestFinishResultHandling(t *testing.T) {
	m := v11TestModel(t, 11)
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
	selectSessionRow(t, m, "task:4")
	m.handleTaskListKey(keyRunes("f"))

	// Enter runs FinishSession for the selected action.
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil || !m.finishMenu.Busy() {
		t.Fatalf("Enter should issue FinishSession")
	}

	// Error: the daemon's message (without the gRPC wrapper) is shown in
	// the overlay, which stays open.
	m.handleMessage(SessionFinishedMsg{TaskNumber: 4, Action: "pr",
		Err: status.Error(codes.Unknown, "push rejected: non-fast-forward")})
	if m.activeOverlay != overlayFinishMenu || m.finishMenu == nil {
		t.Fatalf("the menu must stay open after a failed finish")
	}
	if m.finishMenu.Busy() || m.finishMenu.Err() != "push rejected: non-fast-forward" {
		t.Fatalf("menu error = %q", m.finishMenu.Err())
	}
	if m.err != nil {
		t.Fatalf("the error belongs in the overlay, not the status bar")
	}

	// Discard from the model: y/n confirmation first.
	for m.finishMenu.Selected() != "discard" {
		m.handleKey(tea.KeyMsg{Type: tea.KeyDown})
	}
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil {
		t.Fatalf("Enter on Discard must not call the daemon yet")
	}
	if cmd := m.handleKey(keyRunes("n")); cmd != nil || m.activeOverlay != overlayFinishMenu {
		t.Fatalf("n should cancel the discard and keep the menu")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd := m.handleKey(keyRunes("y")); cmd == nil {
		t.Fatalf("y should issue the discard")
	}

	// Success: close, report, refresh.
	cmd := m.handleSessionFinished(SessionFinishedMsg{TaskNumber: 4, Action: "discard", Task: &pb.Task{TaskNumber: 4}})
	if m.activeOverlay != overlayNone || m.finishMenu != nil {
		t.Fatalf("the menu should close on success")
	}
	if cmd == nil {
		t.Fatalf("success should refresh tasks and sessions")
	}
	if !strings.Contains(m.statusMessage, "#0004 finished: Discard") {
		t.Fatalf("status message = %q", m.statusMessage)
	}

	// A PR url is surfaced.
	m.handleSessionFinished(SessionFinishedMsg{TaskNumber: 5, Action: "pr", Task: &pb.Task{PrUrl: "https://example.test/pr/3"}})
	if !strings.Contains(m.statusMessage, "https://example.test/pr/3") {
		t.Fatalf("PR url missing from %q", m.statusMessage)
	}
}
