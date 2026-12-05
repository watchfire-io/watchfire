package telegram

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// stubSessionCtl records what /sessions and /session ask the seam for.
type stubSessionCtl struct {
	mu       sync.Mutex
	sessions []SessionInfo
	starts   [][3]string // projectID, workspace, prompt
	stops    []int
	stopErr  error
}

func (c *stubSessionCtl) ListSessions(string) ([]SessionInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]SessionInfo(nil), c.sessions...), nil
}

func (c *stubSessionCtl) StartSession(_ context.Context, projectID, workspace, prompt string) (SessionInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.starts = append(c.starts, [3]string{projectID, workspace, prompt})
	info := SessionInfo{SessionID: "abc12345", Slot: 2, Title: "Fix the flaky test", Mode: "session", Workspace: workspace, Interactive: true, State: "running", Running: true}
	if workspace == sessionWorkspaceWorktree {
		info.TaskNumber = 7
		info.Branch = "watchfire/7-fix-the-flaky-test"
	}
	return info, nil
}

func (c *stubSessionCtl) StopSession(_ string, slot int) (SessionInfo, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stops = append(c.stops, slot)
	if c.stopErr != nil {
		return SessionInfo{}, c.stopErr
	}
	return SessionInfo{Slot: slot, Title: "Fix the flaky test", Workspace: sessionWorkspaceWorktree}, nil
}

func sessionBridge(ctl SessionController) *Bridge {
	b := runControlBridge(&stubRunner{}, idleSessions(), chatOnProject("p1"))
	b.SetSessionController(ctl)
	return b
}

// /sessions groups the project's sessions the way the GUI's Sessions tab
// does: interactive vs automated, each with its workspace.
func TestSessionsVerbListsBothTypes(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t, updateJSON(1, 42, 42, "nuno", "/sessions"))
	ctl := &stubSessionCtl{sessions: []SessionInfo{
		{Title: "Chat", Mode: "chat", Workspace: "main", Interactive: true, State: "running", Slot: 1, Agent: "claude-code", Running: true},
		{SessionID: "s1", Title: "Explore <parser>", Mode: "session", TaskNumber: 9, Workspace: "worktree", Branch: "watchfire/9-explore", Interactive: true, State: "needs_input", Slot: 2, Running: true},
		{SessionID: "s2", Title: "Lane task", Mode: "start-all", TaskNumber: 4, Workspace: "worktree", State: "running", Slot: 3, Running: true},
		{Title: "Done work", TaskNumber: 5, Workspace: "worktree", State: "ready_to_finish"},
	}}
	startBridge(t, sessionBridge(ctl))

	waitFor(t, "sessions reply", func() bool { return sentContaining(fake, "<b>Sessions</b>") })
	var text string
	for _, m := range fake.sentMessages() {
		if strings.Contains(m.Text, "<b>Sessions</b>") {
			text = m.Text
		}
	}
	for _, want := range []string{
		"<b>Interactive</b> (2)",
		"<b>Automated</b> (2)",
		"<b>Chat</b> — main checkout · claude-code · main agent",
		"⏸ <b>#0009 Explore &lt;parser&gt;</b> — watchfire/9-explore · needs you · slot 2",
		"<b>#0004 Lane task</b> — worktree · slot 3",
		"✅ <b>#0005 Done work</b> — worktree · ready to finish",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("/sessions missing %q in:\n%s", want, text)
		}
	}
	if strings.Index(text, "Interactive") > strings.Index(text, "Automated") {
		t.Errorf("interactive sessions must come first:\n%s", text)
	}
}

func TestSessionsVerbEmpty(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t, updateJSON(1, 42, 42, "nuno", "/sessions"))
	startBridge(t, sessionBridge(&stubSessionCtl{}))
	waitFor(t, "empty reply", func() bool {
		return sentContaining(fake, "<b>Interactive</b> (0)") && sentContaining(fake, "<b>Automated</b> (0)")
	})
}

// /session starts an interactive session: in its own worktree by default,
// in the main checkout when asked, with the prompt passed through whole.
func TestSessionVerbStarts(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t,
		updateJSON(1, 42, 42, "nuno", "/session fix the flaky test"),
		updateJSON(2, 42, 42, "nuno", "/session main tidy the readme"),
		updateJSON(3, 42, 42, "nuno", "/session worktree main is broken"),
		// A prompt that begins with "stop" is a prompt, not the stop verb.
		updateJSON(4, 42, 42, "nuno", "/session Stop the flaky retry loop"),
	)
	ctl := &stubSessionCtl{}
	startBridge(t, sessionBridge(ctl))

	waitFor(t, "four starts", func() bool {
		ctl.mu.Lock()
		defer ctl.mu.Unlock()
		return len(ctl.starts) == 4
	})
	ctl.mu.Lock()
	starts := append([][3]string(nil), ctl.starts...)
	ctl.mu.Unlock()
	want := [][3]string{
		{"p1", "worktree", "fix the flaky test"},
		{"p1", "main", "tidy the readme"},
		{"p1", "worktree", "main is broken"},
		{"p1", "worktree", "Stop the flaky retry loop"},
	}
	for i := range want {
		if starts[i] != want[i] {
			t.Errorf("start %d = %v, want %v", i, starts[i], want[i])
		}
	}
	waitFor(t, "worktree confirmation", func() bool {
		return sentContaining(fake, "in its own worktree on <code>watchfire/7-fix-the-flaky-test</code>")
	})
	waitFor(t, "main confirmation", func() bool { return sentContaining(fake, "Session started in the main checkout") })
}

// A session nobody can type into from Telegram needs a prompt.
func TestSessionVerbNeedsPrompt(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t,
		updateJSON(1, 42, 42, "nuno", "/session"),
		updateJSON(2, 42, 42, "nuno", "/session main"),
	)
	ctl := &stubSessionCtl{}
	startBridge(t, sessionBridge(ctl))
	waitFor(t, "usage", func() bool { return sentContaining(fake, "Usage: /session") })
	waitFor(t, "prompt asked for", func() bool { return sentContaining(fake, "Give the session something to do") })
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	if len(ctl.starts) != 0 {
		t.Fatalf("a prompt-less /session started %v", ctl.starts)
	}
}

func TestSessionVerbStops(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t,
		updateJSON(1, 42, 42, "nuno", "/session stop 2"),
		updateJSON(2, 42, 42, "nuno", "/session stop two"),
	)
	ctl := &stubSessionCtl{}
	startBridge(t, sessionBridge(ctl))
	waitFor(t, "stopped", func() bool { return sentContaining(fake, "🛑 Stopped session") })
	waitFor(t, "usage for a bad slot", func() bool { return sentContaining(fake, "Usage: /session stop") })
	ctl.mu.Lock()
	defer ctl.mu.Unlock()
	if len(ctl.stops) != 1 || ctl.stops[0] != 2 {
		t.Fatalf("stops = %v, want [2]", ctl.stops)
	}
}

func TestSessionVerbStopError(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t, updateJSON(1, 42, 42, "nuno", "/session stop 1"))
	startBridge(t, sessionBridge(&stubSessionCtl{stopErr: errors.New("slot 1 is the project's main agent — use /stop for that")}))
	waitFor(t, "refusal", func() bool { return sentContaining(fake, "use /stop for that") })
}

func TestSessionVerbsWithoutController(t *testing.T) {
	withTestEnv(t)
	fake := newFakeBotAPI(t, updateJSON(1, 42, 42, "nuno", "/sessions"))
	startBridge(t, runControlBridge(&stubRunner{}, idleSessions(), chatOnProject("p1")))
	waitFor(t, "not wired", func() bool { return sentContaining(fake, "Sessions are not wired up") })
}

func TestParseSessionArgs(t *testing.T) {
	for _, tc := range []struct{ in, ws, prompt string }{
		{"fix it", "worktree", "fix it"},
		{"main fix it", "main", "fix it"},
		{"MAIN  fix it", "main", "fix it"},
		{"worktree fix it", "worktree", "fix it"},
		{"main", "main", ""},
		{"mainline is red", "worktree", "mainline is red"},
	} {
		ws, prompt := parseSessionArgs(tc.in)
		if ws != tc.ws || prompt != tc.prompt {
			t.Errorf("parseSessionArgs(%q) = %q, %q; want %q, %q", tc.in, ws, prompt, tc.ws, tc.prompt)
		}
	}
}
