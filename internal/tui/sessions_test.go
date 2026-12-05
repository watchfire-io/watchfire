package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "github.com/watchfire-io/watchfire/proto"
)

// v11TestModel returns a Model as it stands once a daemon with the given
// api level has answered GetStatus. The conn is a lazy gRPC client that is
// never dialed — the tests only inspect state and whether a cmd came back.
func v11TestModel(t *testing.T, apiLevel int32) *Model {
	t.Helper()
	conn, err := grpc.NewClient("127.0.0.1:0",
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	m := NewModel("test-project", &programRef{})
	m.conn = conn
	m.connected = true
	m.width, m.height = 120, 40
	m.updateDimensions()
	m.project = minimalProject()
	m.applyDaemonStatus(&pb.DaemonStatus{ApiLevel: apiLevel})
	// The TUI opens on Sessions; most of these tests drive the Tasks tab
	// and say so here. selectSessionRow moves to the Sessions tab.
	m.leftTab = tabTasks
	return &m
}

func keyRunes(s string) tea.KeyMsg { return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)} }

// sampleSessions: the primary agent in chat (hidden), one additional
// running session, one needing input, one stopped hand-started session
// and one finished queue task waiting for a finish choice.
func sampleSessions() []*pb.Session {
	return []*pb.Session{
		{SessionId: "s-ask", TaskNumber: 8, Title: "Needs approval", Mode: "task", State: "needs_input", Slot: 3, Agent: "codex", IsRunning: true},
		{SessionId: "", Title: "Chat", Mode: "chat", State: "running", Slot: 1, Agent: "claude-code", IsRunning: true},
		{SessionId: "s-run", TaskNumber: 7, Title: "Refactor parser", Mode: "session", Kind: "session", State: "running", Slot: 2, Agent: "codex", IsRunning: true},
		{TaskNumber: 5, Title: "Stopped scratch session", Kind: "session", State: "ready_to_finish", FinishAction: "ask"},
		{TaskNumber: 4, Title: "Fix flaky test", State: "ready_to_finish", FinishAction: "pr", FinishError: "gh: not authenticated\nrun gh auth login"},
	}
}

func TestSessionRowsHidePrimaryChat(t *testing.T) {
	rows := sessionRows(sampleSessions())
	if len(rows) != 4 {
		t.Fatalf("expected 4 rows (primary chat hidden), got %d", len(rows))
	}
	for _, s := range rows {
		if isPrimaryChat(s) {
			t.Fatalf("primary chat must not get a row: %+v", s)
		}
	}
	// Daemon order is preserved.
	if rows[0].SessionId != "s-ask" || rows[1].SessionId != "s-run" || rows[2].TaskNumber != 5 || rows[3].TaskNumber != 4 {
		t.Fatalf("rows out of order: %v", rows)
	}

	// The primary agent is only hidden while it is plain chat: running a
	// task (or any other mode) it is listed like any session.
	primaryTask := &pb.Session{SessionId: "", TaskNumber: 3, Mode: "task", IsRunning: true}
	primaryWildfire := &pb.Session{SessionId: "", Mode: "wildfire", IsRunning: true}
	// An additional session is never hidden, whatever its mode.
	extraChat := &pb.Session{SessionId: "x", Mode: "chat", IsRunning: true}
	got := sessionRows([]*pb.Session{primaryTask, primaryWildfire, extraChat, nil})
	if len(got) != 3 {
		t.Fatalf("expected primary task, primary wildfire and extra session to be listed, got %d rows", len(got))
	}
	if len(sessionRows(nil)) != 0 {
		t.Fatalf("no sessions must give no rows")
	}
}

func TestTaskListSessionsGroupOnTop(t *testing.T) {
	tasks := []*pb.Task{
		{TaskNumber: 1, Title: "Draft one", Status: "draft"},
		{TaskNumber: 2, Title: "Ready one", Status: "ready"},
		{TaskNumber: 5, Title: "Stopped scratch session", Status: "ready", Kind: "session"},
		{TaskNumber: 9, Title: "Old session", Status: "done", Kind: "session"},
	}
	tl := NewTaskList()
	tl.SetTasks(tasks)
	tl.SetSessions(sampleSessions())

	// Sessions have their own tab: the Tasks list carries no session rows.
	for i, it := range tl.flatItems {
		if it.session != nil {
			t.Fatalf("item %d is a session row; sessions belong to the Sessions tab", i)
		}
	}
	// Hand-started session tasks never show in Draft/Ready/Done.
	var headers []string
	for _, it := range tl.flatItems {
		if it.isHeader {
			headers = append(headers, it.headerStr)
		}
		if it.task != nil && it.task.Kind == "session" {
			t.Fatalf("session-kind task #%d leaked into the task groups", it.task.TaskNumber)
		}
	}
	want := []string{"Draft (1)", "Ready (1)"}
	if strings.Join(headers, "|") != strings.Join(want, "|") {
		t.Fatalf("headers = %v, want %v", headers, want)
	}
}

// A project that uses none of v11 must render exactly as before: no
// Sessions group when there is nothing to list (the primary chat alone
// does not count).
func TestTaskListNoSessionsGroupWhenEmpty(t *testing.T) {
	tasks := []*pb.Task{
		{TaskNumber: 1, Title: "Draft one", Status: "draft"},
		{TaskNumber: 2, Title: "Ready one", Status: "ready"},
	}
	plain := NewTaskList()
	plain.SetTasks(tasks)
	plain.SetHeight(20)

	withChat := NewTaskList()
	withChat.SetTasks(tasks)
	withChat.SetHeight(20)
	withChat.SetSessions([]*pb.Session{{SessionId: "", Mode: "chat", IsRunning: true, Title: "Chat"}})

	if len(withChat.flatItems) != len(plain.flatItems) {
		t.Fatalf("primary chat alone must not add rows: %d vs %d", len(withChat.flatItems), len(plain.flatItems))
	}
	if withChat.View(60) != plain.View(60) {
		t.Fatalf("view changed although there are no session rows")
	}
	if withChat.cursor != plain.cursor {
		t.Fatalf("cursor moved: %d vs %d", withChat.cursor, plain.cursor)
	}
}

func TestSetSessionsKeepsSelectionOnTheSameRow(t *testing.T) {
	tl := NewTaskList()
	tl.SetHeight(20)
	tl.SetTasks([]*pb.Task{
		{TaskNumber: 1, Title: "Draft one", Status: "draft"},
		{TaskNumber: 2, Title: "Ready one", Status: "ready"},
	})
	tl.SelectTaskByNumber(2)

	// The group appearing shifts every index; the cursor follows the task.
	tl.SetSessions(sampleSessions())
	if got := tl.SelectedTask(); got == nil || got.TaskNumber != 2 {
		t.Fatalf("selection should stay on task #2, got %+v", got)
	}

	// A selected session row is followed across a reordering refresh.
	sl := NewSessionList()
	sl.SetHeight(20)
	sl.SetSessions(sampleSessions())
	sl.selectSessionByKey("run:s-run")
	reordered := sampleSessions()
	reordered[0], reordered[2] = reordered[2], reordered[0]
	sl.SetSessions(reordered)
	if got := sl.SelectedSession(); got == nil || got.SessionId != "s-run" {
		t.Fatalf("selection should stay on session s-run, got %+v", got)
	}

	// …and across History arriving below it.
	sl.SetHistory([]*conversation{{ID: "c1", Runs: []*pb.LogEntry{{LogId: "chat-0-a", Mode: "chat", HasTranscript: true}}}})
	if got := sl.SelectedSession(); got == nil || got.SessionId != "s-run" {
		t.Fatalf("selection should stay on session s-run when History loads, got %+v", got)
	}

	// The sessions going away leaves the cursor on a real row.
	sl.SetSessions(nil)
	if sl.selectedConversation() == nil {
		t.Fatalf("with no sessions left the cursor should rest on a History row")
	}
}

func TestSessionRowRendering(t *testing.T) {
	tl := NewSessionList()
	tl.SetSessions(sampleSessions())
	tl.SetHeight(20)
	out := stripANSI(tl.View(100))

	for _, want := range []string{
		// The project's chat is a session like any other and leads the
		// interactive group; the stopped hand-started session is there too.
		"Interactive (3)", "Chat", "claude-code · slot 1",
		"Automated (2)",
		"[?] #0008 Needs approval", "codex · slot 3",
		"#0007 Refactor parser", "codex · slot 2",
		"[◆] #0005 Stopped scratch session", "finish: choose",
		"[◆] #0004 Fix flaky test", "finish failed: gh: not authenticated",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered list should contain %q; got:\n%s", want, out)
		}
	}
	if strings.Contains(out, "run gh auth login") {
		t.Errorf("only the first line of finish_error belongs on the row; got:\n%s", out)
	}

	// The attached row is marked.
	tl.SetAttachedSession("s-run", true)
	if out = renderRow(t, tl, 100); !strings.Contains(out, "▶ #0007") {
		t.Errorf("attached session should carry the ▶ marker; got:\n%s", out)
	}
}

func TestSessionSuffix(t *testing.T) {
	cases := []struct {
		s    *pb.Session
		want string
	}{
		{&pb.Session{IsRunning: true, Agent: "codex", Slot: 2}, "codex · slot 2"},
		{&pb.Session{IsRunning: true, Agent: "claude-code"}, "claude-code"},
		{&pb.Session{FinishAction: "merge"}, "finish: merge"},
		{&pb.Session{FinishAction: ""}, "finish: choose"},
		{&pb.Session{FinishAction: "pr", FinishError: "\n push rejected \nmore"}, "finish failed: push rejected"},
	}
	for _, c := range cases {
		if got := sessionSuffix(c.s); got != c.want {
			t.Errorf("sessionSuffix(%+v) = %q, want %q", c.s, got, c.want)
		}
	}
}

func TestSearchIgnoresSessionRows(t *testing.T) {
	tl := NewTaskList()
	tl.SetTasks([]*pb.Task{{TaskNumber: 2, Title: "Refactor lexer", Status: "ready"}})
	tl.SetSessions(sampleSessions())
	tl.StartSearch()
	tl.UpdateSearch("refactor") // also matches a session title — must not panic or list it
	if len(tl.filteredItems) != 1 || tl.filteredItems[0].task == nil {
		t.Fatalf("search should match the task only, got %+v", tl.filteredItems)
	}
}

func TestTaskBadgesForFinishPRAndIssue(t *testing.T) {
	tl := NewTaskList()
	tl.SetTasks([]*pb.Task{
		{TaskNumber: 1, Title: "Imported", Status: "draft", Source: &pb.TaskSource{Kind: "github_issue", Number: 412}},
		{TaskNumber: 2, Title: "Waiting", Status: "done", FinishState: "pending"},
		{TaskNumber: 3, Title: "Shipped", Status: "done", FinishState: "finished", PrUrl: "https://example.test/pr/9"},
	})
	out := renderRow(t, tl, 100)
	for _, want := range []string{"#0001 gh#412 Imported", "#0002 needs finish Waiting", "#0003 PR Shipped"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	if got := taskMetaBadges(&pb.Task{TaskNumber: 4, Title: "Plain", Status: "ready"}); got != "" {
		t.Errorf("a v10 task must get no badge, got %q", got)
	}
}

func TestReorderStepsOverHiddenSessionTasks(t *testing.T) {
	active := []*pb.Task{
		{TaskNumber: 2, Status: "ready"},
		{TaskNumber: 5, Status: "ready", Kind: "session"},
		{TaskNumber: 3, Status: "ready"},
	}
	out, ok := reorderActiveTasks(active, 0, +1)
	if !ok {
		t.Fatalf("swap across a hidden session task should succeed")
	}
	if got := taskNumbersOf(out); !int32SliceEqual(got, []int32{3, 5, 2}) {
		t.Fatalf("swap result = %v, want [3 5 2]", got)
	}
}

func TestNextSessionIDRing(t *testing.T) {
	sessions := sampleSessions() // running extras in list order: s-ask, s-run
	steps := []struct {
		from string
		dir  int
		want string
	}{
		{"", +1, "s-ask"},
		{"s-ask", +1, "s-run"},
		{"s-run", +1, ""},
		{"", -1, "s-run"},
		{"gone", +1, "s-ask"}, // unknown id restarts from the primary agent
	}
	for _, st := range steps {
		if got := nextSessionID(sessions, st.from, st.dir); got != st.want {
			t.Errorf("nextSessionID(%q, %+d) = %q, want %q", st.from, st.dir, got, st.want)
		}
	}
	if got := nextSessionID(nil, "", +1); got != "" {
		t.Errorf("with no sessions the ring is just the primary agent, got %q", got)
	}
}

// ── Attach / detach ──────────────────────────────────────────────

func selectSessionRow(t *testing.T, m *Model, key string) {
	t.Helper()
	m.leftTab = tabSessions
	m.sessList().selectSessionByKey(key)
	if s := m.selectedSession(); s == nil || sessionKey(s) != key {
		t.Fatalf("could not select session row %q", key)
	}
}

func TestEnterAttachesAndEscDetaches(t *testing.T) {
	m := v11TestModel(t, 11)
	m.agentStatus = &pb.AgentStatus{Mode: "chat", IsRunning: true}
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
	selectSessionRow(t, m, "run:s-run")
	primary := m.agentStatus
	gen := m.streamGen

	if cmd := m.handleTaskListKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil {
		t.Fatalf("attaching to a running session should subscribe (non-nil cmd)")
	}
	if m.attachedSessionID != "s-run" {
		t.Fatalf("attachedSessionID = %q, want s-run", m.attachedSessionID)
	}
	if m.streamGen == gen {
		t.Fatalf("stream generation must change on attach so old output is dropped")
	}
	if !m.subscribed {
		t.Fatalf("terminal should be subscribed to the attached session")
	}
	if m.activeOverlay != overlayNone {
		t.Fatalf("Enter on a running session must not open an overlay")
	}
	if got := m.terminal.agentStatus; got == nil || got.SessionId != "s-run" || got.TaskNumber != 7 {
		t.Fatalf("terminal header should describe the attached session, got %+v", got)
	}
	if m.agentStatus != primary {
		t.Fatalf("attaching must not replace the primary agent's status")
	}
	if !strings.Contains(stripANSI(m.terminal.View()), "Attached · slot 2 · Session #0007: Refactor parser") {
		t.Fatalf("mode header should name the attached session; got %q", stripANSI(m.terminal.View()))
	}
	if !strings.Contains(stripANSI(renderStatusBar(m, 200)), "session #0007") {
		t.Fatalf("status bar should name the attached session")
	}

	// Output still in flight from the primary stream is dropped.
	m.handleMessage(RawOutputMsg{Data: []byte("stale"), Gen: gen})
	if m.terminal.hasContent {
		t.Fatalf("output from the previous stream generation must be dropped")
	}

	// Esc on the session list returns to the primary agent.
	m.handleTaskListKey(tea.KeyMsg{Type: tea.KeyEscape})
	if m.attachedSessionID != "" {
		t.Fatalf("Esc should detach, still attached to %q", m.attachedSessionID)
	}
	if m.terminal.agentStatus != primary {
		t.Fatalf("after detach the terminal should show the primary agent again")
	}
}

func TestEnterOnPrimaryRowReturnsToPrimary(t *testing.T) {
	m := v11TestModel(t, 11)
	sessions := append(sampleSessions(), &pb.Session{SessionId: "", TaskNumber: 2, Title: "Queue task", Mode: "task", State: "running", IsRunning: true})
	m.applySessions(SessionsLoadedMsg{Sessions: sessions, Seq: 1})
	m.switchTerminal("s-run")

	selectSessionRow(t, m, "run:")
	m.handleTaskListKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.attachedSessionID != "" {
		t.Fatalf("selecting the primary agent's row should detach, got %q", m.attachedSessionID)
	}
}

func TestTerminalInputFollowsAttachedSession(t *testing.T) {
	m := v11TestModel(t, 11)
	m.agentStatus = nil // primary agent not running
	m.focusedPanel = 1
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})

	if cmd := m.handleTerminalKey(keyRunes("x")); cmd != nil {
		t.Fatalf("with no primary agent and nothing attached, input has nowhere to go")
	}
	m.switchTerminal("s-run")
	if cmd := m.handleTerminalKey(keyRunes("x")); cmd == nil {
		t.Fatalf("input should be forwarded to the attached running session")
	}
}

func TestAttachedSessionEndingFallsBackToPrimary(t *testing.T) {
	m := v11TestModel(t, 11)
	primary := &pb.AgentStatus{Mode: "chat", IsRunning: true}
	m.agentStatus = primary
	m.autoStartDone = true
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
	m.switchTerminal("s-run")
	attachSeq := m.attachSeq

	// A response requested before the attach must not detach.
	m.applySessions(SessionsLoadedMsg{Sessions: nil, Seq: attachSeq})
	if m.attachedSessionID != "s-run" {
		t.Fatalf("a pre-attach response detached the session")
	}

	// The session is gone from a fresh list: fall back to the primary agent.
	var remaining []*pb.Session
	for _, s := range sampleSessions() {
		if s.SessionId != "s-run" {
			remaining = append(remaining, s)
		}
	}
	m.applySessions(SessionsLoadedMsg{Sessions: remaining, Seq: attachSeq + 5})
	if m.attachedSessionID != "" {
		t.Fatalf("terminal should fall back to the primary agent, still on %q", m.attachedSessionID)
	}
	if m.agentStatus != primary {
		t.Fatalf("the primary agent's status must be untouched by a session ending")
	}
	if !m.autoStartDone {
		t.Fatalf("a session ending must not re-arm chat auto-start")
	}
	if m.terminal.agentStatus != primary {
		t.Fatalf("terminal should show the primary agent after the fallback")
	}
}

// The auto-start-chat check must only ever see the primary agent. A status
// for an additional session (stopped, even) must not become m.agentStatus
// and must not start chat.
func TestAgentStatusForSessionNeverDrivesAutoStart(t *testing.T) {
	m := v11TestModel(t, 11)
	primary := &pb.AgentStatus{Mode: "task", TaskNumber: 2, IsRunning: true}
	m.agentStatus = primary
	m.autoStartDone = false

	m.handleAgentStatus(AgentStatusMsg{Status: &pb.AgentStatus{SessionId: "s-run", IsRunning: false}})
	if m.agentStatus != primary {
		t.Fatalf("a session's status replaced the primary agent's")
	}
	if m.autoStartDone {
		t.Fatalf("chat auto-start fired because an additional session is not running")
	}

	// The primary agent's own not-running status still auto-starts chat.
	m.handleAgentStatus(AgentStatusMsg{Status: &pb.AgentStatus{IsRunning: false}})
	if !m.autoStartDone {
		t.Fatalf("the primary agent stopping should still auto-start chat")
	}
}

// A task started with new_session comes back as an additional session:
// the terminal attaches to it and the primary agent is left alone.
func TestAgentStartedInNewSessionAttachesWithoutReplacingPrimary(t *testing.T) {
	m := v11TestModel(t, 11)
	primary := &pb.AgentStatus{Mode: "chat", IsRunning: true}
	m.agentStatus = primary

	m.handleMessage(AgentStartedMsg{Status: &pb.AgentStatus{
		SessionId: "s-new", Mode: "task", TaskNumber: 3, TaskTitle: "Side task", IsRunning: true, Slot: 2,
	}})
	if m.agentStatus != primary {
		t.Fatalf("primary agent status was replaced by the new session's")
	}
	if m.attachedSessionID != "s-new" {
		t.Fatalf("terminal should attach to the new session, got %q", m.attachedSessionID)
	}
	if m.runningSession("s-new") == nil {
		t.Fatalf("the new session should be listed before the next poll")
	}
}

func TestStartTaskAlongsideOnlyForWorkflowProjects(t *testing.T) {
	running := &pb.AgentStatus{Mode: "task", IsRunning: true}

	// Legacy project (no finish action): always replace, as today.
	m := v11TestModel(t, 11)
	m.agentStatus = running
	if m.startTaskAlongside() {
		t.Fatalf("legacy project must keep the replace behavior")
	}

	// Workflow project with the primary agent working: run alongside.
	m.project.Workflow = &pb.ProjectWorkflow{FinishAction: "ask"}
	if !m.startTaskAlongside() {
		t.Fatalf("workflow project with a working agent should use new_session")
	}

	// An idle chat is replaced, not kept alive next to every task.
	m.agentStatus = &pb.AgentStatus{Mode: "chat", IsRunning: true}
	if m.startTaskAlongside() {
		t.Fatalf("a chat-only primary agent must be replaced, not run alongside")
	}

	// Workflow project, nothing in the primary slot: a plain start, even
	// while additional sessions are running.
	m.agentStatus = nil
	if m.startTaskAlongside() {
		t.Fatalf("nothing is running — there is nothing to run alongside")
	}
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
	if m.startTaskAlongside() {
		t.Fatalf("the primary slot is free; the task should take it")
	}

	// Same workflow project on an old daemon: never.
	old := v11TestModel(t, 0)
	old.project.Workflow = &pb.ProjectWorkflow{FinishAction: "ask"}
	old.agentStatus = running
	if old.startTaskAlongside() {
		t.Fatalf("an old daemon cannot serve new_session")
	}

	if req := buildStartAgentRequest("p", "task", 4, 30, 100, true); !req.NewSession || req.TaskNumber != 4 || req.Mode != "task" || req.Rows != 30 || req.Cols != 100 {
		t.Fatalf("unexpected request %+v", req)
	}
	if req := buildStartAgentRequest("p", "task", 4, 30, 100, false); req.NewSession || req.SessionId != "" || req.Parallel != 0 {
		t.Fatalf("the legacy request must carry no v11 field: %+v", req)
	}
}

func TestStopKeyOnSessionRowConfirmsThatSession(t *testing.T) {
	m := v11TestModel(t, 11)
	m.agentStatus = &pb.AgentStatus{Mode: "chat", IsRunning: true}
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
	selectSessionRow(t, m, "run:s-run")

	m.handleTaskListKey(keyRunes("S"))
	if m.confirmMode != confirmStopSession || m.confirmSessionID != "s-run" {
		t.Fatalf("S on a session row should confirm stopping it; mode=%d id=%q", m.confirmMode, m.confirmSessionID)
	}
	if !strings.Contains(stripANSI(renderStatusBar(m, 160)), "Stop session #0007?") {
		t.Fatalf("confirm bar should name the session")
	}
	if cmd := m.handleConfirmKey(keyRunes("y")); cmd == nil {
		t.Fatalf("confirming should issue StopSession")
	}
	if m.confirmMode != confirmNone || m.confirmSessionID != "" {
		t.Fatalf("confirm state should be cleared")
	}

	// A waiting row has nothing to stop.
	selectSessionRow(t, m, "task:5")
	m.handleTaskListKey(keyRunes("S"))
	if m.confirmMode != confirmNone {
		t.Fatalf("S on a non-running row must be a no-op, got confirm mode %d", m.confirmMode)
	}
	// …but `s` resumes a stopped hand-started session.
	if cmd := m.handleTaskListKey(keyRunes("s")); cmd == nil {
		t.Fatalf("s on a stopped hand-started session should resume it")
	}
	// A finished queue task is not resumable.
	selectSessionRow(t, m, "task:4")
	if cmd := m.handleTaskListKey(keyRunes("s")); cmd != nil {
		t.Fatalf("s on a queue task waiting for finish must not start anything")
	}
}

func TestNewSessionOverlay(t *testing.T) {
	m := v11TestModel(t, 11)
	m.handleTaskListKey(keyRunes("n"))
	if m.activeOverlay != overlayNewSession || m.sessionForm == nil {
		t.Fatalf("n should open the new-session overlay")
	}
	if !strings.Contains(stripANSI(m.sessionForm.View()), "New session — prompt (optional)") {
		t.Fatalf("overlay title missing")
	}
	m.handleKey(keyRunes("fix it"))
	if m.sessionForm.Prompt() != "fix it" {
		t.Fatalf("typed prompt = %q", m.sessionForm.Prompt())
	}
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil || !m.sessionForm.Busy() {
		t.Fatalf("Enter should call StartSession and mark the form busy")
	}

	// A refusal is shown inline and the overlay stays open.
	m.handleMessage(SessionStartedMsg{Err: errString("project already has 16 sessions running (limit 16)")})
	if m.activeOverlay != overlayNewSession || m.sessionForm.Busy() {
		t.Fatalf("overlay should stay open and usable after an error")
	}
	if !strings.Contains(stripANSI(m.sessionForm.View()), "limit 16") {
		t.Fatalf("the daemon's message should be shown inline")
	}

	// Success closes it and attaches to the new session.
	m.handleMessage(SessionStartedMsg{Session: &pb.Session{
		SessionId: "s-new", TaskNumber: 12, Title: "fix it", Mode: "session", Kind: "session", State: "running", IsRunning: true, Slot: 2,
	}})
	if m.activeOverlay != overlayNone || m.sessionForm != nil {
		t.Fatalf("overlay should close on success")
	}
	if m.attachedSessionID != "s-new" {
		t.Fatalf("should attach to the new session, got %q", m.attachedSessionID)
	}
}

// ── api_level gate ───────────────────────────────────────────────

func TestOldDaemonHidesEveryV11Surface(t *testing.T) {
	m := v11TestModel(t, 0)
	if m.v11() || !m.daemonOutdated() {
		t.Fatalf("api_level 0 must read as an outdated daemon")
	}

	// No sessions group, even if a list somehow arrives.
	m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
	if len(m.sessions) != 0 || len(m.taskList.flatItems) != 0 {
		t.Fatalf("sessions must not be shown against an old daemon")
	}
	if m.refreshSessionsCmd() != nil {
		t.Fatalf("ListSessions must not be called on an old daemon")
	}

	// None of the new keys do anything.
	for _, k := range []string{"n", "g", "f", "]", "["} {
		if cmd := m.handleTaskListKey(keyRunes(k)); cmd != nil || m.activeOverlay != overlayNone {
			t.Fatalf("key %q must be inert on an old daemon", k)
		}
	}
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyCtrlN}); cmd != nil || m.attachedSessionID != "" {
		t.Fatalf("Ctrl+n must be inert on an old daemon")
	}

	// No Workflow settings, no Finish selector, no Sessions help.
	if m.settingsForm.WorkflowEnabled() || findRow(m.settingsForm, workflowKeyFinishAction) != nil {
		t.Fatalf("workflow settings must be hidden on an old daemon")
	}
	m.openAddTaskForm()
	if m.taskForm.FinishEnabled() {
		t.Fatalf("the Finish selector must be hidden on an old daemon")
	}
	m.activeOverlay = overlayNone
	if strings.Contains(renderHelp(100, m.v11()), helpSessionsTitle) {
		t.Fatalf("help must not advertise v11 keys on an old daemon")
	}

	// One-line note in the status bar; no v11 hints.
	bar := stripANSI(renderStatusBar(m, 220))
	if !strings.Contains(bar, daemonOutdatedNote) {
		t.Fatalf("status bar should carry the outdated-daemon note; got %q", bar)
	}
	if strings.Contains(bar, "issues") || strings.Contains(bar, "session") {
		t.Fatalf("status bar must not hint v11 keys on an old daemon; got %q", bar)
	}
	if strings.Contains(bar, "\n") {
		t.Fatalf("the note must stay on one line")
	}
}

func TestV11DaemonEnablesSurfacesAndUnknownStaysQuiet(t *testing.T) {
	m := v11TestModel(t, 11)
	if !m.v11() || m.daemonOutdated() {
		t.Fatalf("api_level 11 should enable v11")
	}
	if !m.settingsForm.WorkflowEnabled() {
		t.Fatalf("workflow settings should be enabled")
	}
	if strings.Contains(stripANSI(renderStatusBar(m, 220)), daemonOutdatedNote) {
		t.Fatalf("no outdated note on a v11 daemon")
	}
	if !strings.Contains(renderHelp(100, m.v11()), helpSessionsTitle) {
		t.Fatalf("help should list the v11 keys")
	}
	if m.refreshSessionsCmd() == nil {
		t.Fatalf("ListSessions should be polled on a v11 daemon")
	}

	// Before GetStatus answers: nothing new is shown, and no warning either.
	fresh := NewModel("p", &programRef{})
	fresh.connected = true
	if fresh.v11() || fresh.daemonOutdated() {
		t.Fatalf("an unknown api level must neither enable v11 nor warn")
	}

	// A reconnect to an older daemon takes the surfaces away again.
	m.applyDaemonStatus(&pb.DaemonStatus{ApiLevel: 0})
	if m.v11() || m.settingsForm.WorkflowEnabled() {
		t.Fatalf("downgrading the daemon should hide v11 again")
	}
}

// Regression: found by running the real TUI against a daemon. When the
// (empty) session list arrives before the tasks, the list is empty, the
// cursor sits at -1, and the scroll offset used to follow it — the first
// View after the tasks loaded then indexed items[-1] and the TUI crashed on
// startup.
func TestTaskListSurvivesSessionsLoadingBeforeTasks(t *testing.T) {
	tl := NewTaskList()
	tl.SetHeight(20)
	tl.SetSessions(nil) // nothing to show yet
	if tl.scrollOffset < 0 {
		t.Fatalf("scrollOffset = %d after an empty SetSessions", tl.scrollOffset)
	}
	tl.SetTasks([]*pb.Task{
		{TaskNumber: 1, Title: "One", Status: "ready"},
		{TaskNumber: 2, Title: "Two", Status: "done"},
	})
	_ = tl.View(60) // must not panic

	// And a list squeezed to almost nothing renders without panicking too.
	for _, h := range []int{0, 1, 2} {
		tl.SetHeight(h)
		_ = tl.View(60)
	}
}

// Work waiting for a finish choice shows once — in the Sessions group — and
// not a second time under Done.
func TestWaitingWorkIsListedOnce(t *testing.T) {
	tl := NewTaskList()
	tl.SetHeight(30)
	tl.SetTasks([]*pb.Task{
		{TaskNumber: 1, Title: "Merged long ago", Status: "done"},
		{TaskNumber: 2, Title: "Waiting for a choice", Status: "done", FinishState: "pending"},
	})
	waiting := []*pb.Session{{TaskNumber: 2, Title: "Waiting for a choice", State: "ready_to_finish"}}
	tl.SetSessions(waiting)
	sl := NewSessionList()
	sl.SetHeight(30)
	sl.SetSessions(waiting)
	var taskRows, sessionRowCount int
	for _, it := range tl.activeItems() {
		if it.task != nil && it.task.TaskNumber == 2 {
			taskRows++
		}
	}
	for _, it := range sl.activeItems() {
		if it.session != nil && it.session.TaskNumber == 2 {
			sessionRowCount++
		}
	}
	if sessionRowCount != 1 || taskRows != 0 {
		t.Fatalf("task 2 listed %d time(s) as a session and %d time(s) as a task; want 1 and 0", sessionRowCount, taskRows)
	}
	// Without the session list (old daemon) the task stays under Done.
	tl.SetSessions(nil)
	found := false
	for _, it := range tl.activeItems() {
		if it.task != nil && it.task.TaskNumber == 2 {
			found = true
		}
	}
	if !found {
		t.Fatalf("task 2 vanished when no session list is available")
	}
}

// ── The Sessions tab ─────────────────────────────────────────────

func TestSessionsTabIsFirstAndDefault(t *testing.T) {
	m := NewModel("test-project", &programRef{})
	if m.leftTab != tabSessions {
		t.Fatalf("the TUI should open on Sessions, got tab %d", m.leftTab)
	}
	if got, _ := leftTabAt(0); got != tabSessions {
		t.Fatalf("Sessions should lead the tab bar")
	}
	// Number keys follow the tab bar, left to right.
	m.focusedPanel = 0
	for i, want := range []int{tabSessions, tabTasks, tabDefinition, tabSettings} {
		m.handleKey(keyRunes(string(rune('1' + i))))
		if m.leftTab != want {
			t.Fatalf("key %d selected tab %d, want %d", i+1, m.leftTab, want)
		}
	}
}

// The header must stay one line whatever the branch is called: a wrapped
// header makes the view a row too tall and pushes the tab bar off screen.
func TestHeaderIsAlwaysOneLine(t *testing.T) {
	git := &pb.GitInfo{CurrentBranch: "claude/a-very-long-branch-name-that-does-not-fit-anywhere-at-all", IsDirty: true}
	for _, width := range []int{40, 60, 80, 100, 107, 140} {
		out := renderHeader(minimalProject(), tabSessions, &pb.AgentStatus{IsRunning: true, Mode: "chat"}, git, width, false, false)
		if n := strings.Count(out, "\n") + 1; n != 1 {
			t.Fatalf("width %d: header is %d lines", width, n)
		}
		plain := stripANSI(out)
		for _, tab := range []string{"Sessions", "Tasks", "Definition", "Settings"} {
			if width >= 80 && !strings.Contains(plain, tab) {
				t.Fatalf("width %d: tab %q missing from %q", width, tab, plain)
			}
		}
	}
}

func historyLog(id, conv, mode, started string, transcript bool) *pb.LogEntry {
	return &pb.LogEntry{
		LogId: id, ConversationId: conv, Mode: mode, Agent: "claude-code", HasTranscript: transcript,
		StartedAt: "2026-12-05T" + started + ":00Z", EndedAt: "2026-12-05T" + started + ":30Z",
	}
}

func TestHistoryListsConversationsNotRuns(t *testing.T) {
	logs := []*pb.LogEntry{
		historyLog("chat-0-a", "c1", "chat", "10:00", true),
		historyLog("session-0-b", "c1", "session", "15:00", true), // resumed c1
		historyLog("chat-0-idle", "c2", "chat", "11:00", false),   // nobody typed
		historyLog("0007-0-x", "c3", "task", "12:00", false),      // automated: kept
		historyLog("chat-0-live", "c4", "chat", "13:00", true),    // live right now
	}
	live := []*pb.Session{{SessionId: "s1", IsRunning: true, Mode: "session", ConversationId: "c4"}}
	got := groupConversations(logs, live)
	ids := make([]string, 0, len(got))
	for _, c := range got {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "c1,c3" {
		t.Fatalf("history = %v, want the resumed chat once and the task run", ids)
	}
	c1 := got[0]
	if len(c1.Runs) != 2 || c1.Shown().LogId != "session-0-b" || c1.First().LogId != "chat-0-a" {
		t.Fatalf("c1 runs = %+v", c1.Runs)
	}
	if conversationTitle(c1) != "Chat" {
		t.Fatalf("a resumed chat is still titled Chat, got %q", conversationTitle(c1))
	}
	if !conversationCanResume(c1) || conversationCanResume(got[1]) {
		t.Fatalf("only the conversation with a transcript can be resumed")
	}
}

func TestSessionsTabHistoryKeys(t *testing.T) {
	m := v11TestModel(t, 11)
	m.leftTab = tabSessions
	m.sessions = sampleSessions()
	m.sessList().SetSessions(m.sessions)
	m.historyLogs = []*pb.LogEntry{historyLog("chat-0-a", "c1", "chat", "10:00", true)}
	m.applyHistory()

	out := stripANSI(m.sessList().View(100))
	if !strings.Contains(out, "History (1)") || !strings.Contains(out, "Chat") {
		t.Fatalf("History group missing:\n%s", out)
	}

	// Walk down to the History row.
	for i := 0; i < 10 && m.sessList().selectedConversation() == nil; i++ {
		m.handleLeftPanelKey(tea.KeyMsg{Type: tea.KeyDown})
	}
	if m.sessList().selectedConversation() == nil {
		t.Fatalf("could not reach the History row")
	}
	bar := stripANSI(renderStatusBar(m, 220))
	if !strings.Contains(bar, "read") || !strings.Contains(bar, "resume") {
		t.Fatalf("a resumable History row should hint read and resume; got %q", bar)
	}
	if cmd := m.handleLeftPanelKey(keyRunes("r")); cmd == nil {
		t.Fatalf("r on a resumable conversation should start a session")
	}
	if cmd := m.handleLeftPanelKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil {
		t.Fatalf("Enter on a History row should load its transcript")
	}

	// The transcript takes the right panel; Esc gives the terminal back.
	m.handleMessage(LogContentMsg{Entry: m.historyLogs[0], Content: "## User\n\nhi"})
	if m.rightTab != rightTranscript || m.focusedPanel != 1 {
		t.Fatalf("an opened transcript should take the right panel (tab %d, focus %d)", m.rightTab, m.focusedPanel)
	}
	m.handleRightPanelKey(tea.KeyMsg{Type: tea.KeyEscape})
	if m.rightTab != rightTerminal || m.focusedPanel != 0 {
		t.Fatalf("Esc should return to the terminal and the list")
	}
}

// The view must be exactly as tall as the terminal: one row more and the
// terminal scrolls the header — the tab bar — off the top.
func TestViewFitsTheTerminalHeight(t *testing.T) {
	for _, size := range [][2]int{{107, 30}, {80, 24}, {160, 50}} {
		m := v11TestModel(t, 11)
		m.leftTab = tabSessions
		m.width, m.height = size[0], size[1]
		m.updateDimensions()
		m.gitInfo = &pb.GitInfo{CurrentBranch: "claude/friendly-goldberg-vadin8", IsDirty: true}
		m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
		lines := strings.Split(stripANSI(m.View()), "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: view is %d lines tall", size[0], size[1], len(lines))
		}
		if !strings.Contains(lines[0], "Sessions") || !strings.Contains(lines[0], "Tasks") {
			t.Fatalf("%dx%d: first line is not the tab bar: %q", size[0], size[1], lines[0])
		}
	}
}

// The status bar shares its line with the update notice and the connection
// state; however much that takes, the hints must give way rather than wrap —
// a second line pushes the header off the screen.
func TestStatusBarNeverWraps(t *testing.T) {
	for _, width := range []int{60, 80, 100, 107, 140} {
		m := v11TestModel(t, 11)
		m.leftTab = tabSessions
		m.width, m.height = width, 30
		m.updateDimensions()
		m.updateVersion = "10.3.0"
		m.applySessions(SessionsLoadedMsg{Sessions: sampleSessions(), Seq: 1})
		for _, focus := range []int{0, 1} {
			m.focusedPanel = focus
			bar := renderStatusBar(m, width)
			if strings.Contains(bar, "\n") || ansi.StringWidth(bar) > width {
				t.Fatalf("width %d focus %d: status bar is %d wide / wraps: %q", width, focus, ansi.StringWidth(bar), stripANSI(bar))
			}
			if width < 80 {
				continue // below the minimum size the view is a notice, not the layout
			}
			lines := strings.Split(stripANSI(m.View()), "\n")
			if len(lines) != 30 || !strings.Contains(lines[0], "Sessions") {
				t.Fatalf("width %d focus %d: view is %d lines, first %q", width, focus, len(lines), lines[0])
			}
		}
		// Even a bar that does not size itself — a long error — stays put.
		m.err = errString(strings.Repeat("something went wrong ", 20))
		if lines := strings.Split(stripANSI(m.View()), "\n"); len(lines) != 30 {
			t.Fatalf("width %d: a long error made the view %d lines tall", width, len(lines))
		}
	}
}
