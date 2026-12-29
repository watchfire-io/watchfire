package agent

import (
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
)

func reportingProcess(name string) (*Process, func(string)) {
	p := &Process{backendName: name, issueSubs: map[string]chan *AgentIssue{}, startedAt: time.Now()}
	p.inputDialog.settle = -1
	be, _ := backend.Get(name)
	r := be.(backend.StateReporter)
	return p, func(line string) { p.applyState(r.ParseState([]byte(line))) }
}

func wantState(t *testing.T, p *Process, activity Activity, issue AgentIssueType) {
	t.Helper()
	got, _ := p.Activity()
	kind := AgentIssueNone
	if i := p.GetIssue(); i != nil {
		kind = i.Type
	}
	if got != activity || kind != issue {
		t.Fatalf("activity %q issue %q, want %q %q", got, kind, activity, issue)
	}
}

func TestClaudeReportsDecideOverTheScreen(t *testing.T) {
	p, report := reportingProcess("claude-code")
	// Before any report the screen is all there is.
	p.detectIssues([]byte("API Error: 429 too many requests\n"))
	wantState(t, p, ActivityUnknown, AgentIssueRateLimit)

	report(`{"hook_event_name":"UserPromptSubmit"}`)
	wantState(t, p, ActivityWorking, AgentIssueNone)
	// Text the agent reads or writes is not its own trouble.
	p.detectIssues([]byte("you've hit your limit · resets 3pm\n"))
	wantState(t, p, ActivityWorking, AgentIssueNone)

	report(`{"hook_event_name":"StopFailure","error":"rate_limit","last_assistant_message":"You've hit your limit · resets 3pm (UTC)"}`)
	wantState(t, p, ActivityWaiting, AgentIssueRateLimit)
	if p.GetIssue().CooldownUntil == nil {
		t.Fatal("the reset time was not read")
	}
	// Redraws do not clear a limit the agent reported.
	for i := 0; i < 10; i++ {
		p.detectIssues([]byte("some output\n"))
	}
	wantState(t, p, ActivityWaiting, AgentIssueRateLimit)
	report(`{"hook_event_name":"UserPromptSubmit"}`)
	wantState(t, p, ActivityWorking, AgentIssueNone)

	report(`{"hook_event_name":"StopFailure","error":"authentication_failed"}`)
	wantState(t, p, ActivityWaiting, AgentIssueAuth)
	report(`{"hook_event_name":"Notification","notification_type":"auth_success"}`)
	wantState(t, p, ActivityWaiting, AgentIssueNone)
	report(`{"hook_event_name":"UserPromptSubmit"}`)
	report(`{"hook_event_name":"Stop","agent_id":"helper"}`)
	wantState(t, p, ActivityWorking, AgentIssueNone)
}

func TestReportedQuestion(t *testing.T) {
	defer func(d time.Duration) { questionGrace = d }(questionGrace)
	questionGrace = 5 * time.Millisecond
	const ask = `{"hook_event_name":"PreToolUse","tool_name":"AskUserQuestion","tool_input":{"questions":[{"question":"Which colour?","options":[{"label":"Red","description":"warm"},{"label":"Blue"}]}]}}`
	p, report := reportingProcess("claude-code")
	report(`{"hook_event_name":"UserPromptSubmit"}`)
	report(ask)
	time.Sleep(60 * time.Millisecond)
	wantState(t, p, ActivityWorking, AgentIssueInputRequired)
	if got := strings.Join(p.GetIssue().Options, ","); got != "Red,Blue" {
		t.Fatalf("options %q", got)
	}
	report(`{"hook_event_name":"PostToolUse","tool_name":"AskUserQuestion"}`)
	wantState(t, p, ActivityWorking, AgentIssueNone)

	// Answered before the grace period ends: never shown.
	report(ask)
	report(`{"hook_event_name":"PostToolUse","tool_name":"AskUserQuestion"}`)
	time.Sleep(60 * time.Millisecond)
	wantState(t, p, ActivityWorking, AgentIssueNone)

	// Esc dismisses it, and ends the turn, without a report.
	report(ask)
	time.Sleep(60 * time.Millisecond)
	p.issueMu.Lock()
	p.noteInputLocked([]byte{0x1b})
	p.issueMu.Unlock()
	wantState(t, p, ActivityUnknown, AgentIssueNone)
}

func TestCodexReports(t *testing.T) {
	p, report := reportingProcess("codex")
	report(`{"timestamp":"2026-12-29T13:03:46Z","type":"event_msg","payload":{"type":"task_started"}}`)
	wantState(t, p, ActivityWorking, AgentIssueNone)
	report(`{"type":"event_msg","payload":{"type":"task_complete","error":{"message":"You’ve hit your usage limit. Try again at 3:03 PM.","codex_error_info":"usage_limit_exceeded"}}}`)
	wantState(t, p, ActivityWaiting, AgentIssueRateLimit)
	if at := p.GetIssue().CooldownUntil; at == nil || at.Minute() != 3 {
		t.Fatalf("reset time %v", at)
	}
	report(`{"type":"event_msg","payload":{"type":"task_started"}}`)
	report(`{"type":"event_msg","payload":{"type":"task_complete"}}`)
	wantState(t, p, ActivityWaiting, AgentIssueNone)
}

func TestStalledSince(t *testing.T) {
	p, report := reportingProcess("claude-code")
	stalled := func() bool { d, _ := p.stalledSince(); return d > 0 }
	report(`{"hook_event_name":"UserPromptSubmit"}`)
	if stalled() {
		t.Error("a working agent is not stalled")
	}
	report(`{"hook_event_name":"Stop","background_tasks":[{}]}`)
	if stalled() {
		t.Error("an agent waiting for its own background work is not stalled")
	}
	report(`{"hook_event_name":"StopFailure","error":"server_error","last_assistant_message":"overloaded"}`)
	if _, why := p.stalledSince(); !stalled() || why != "overloaded" {
		t.Errorf("stalled %v, why %q", stalled(), why)
	}
	p.issueMu.Lock()
	p.noteInputLocked([]byte("\x1b[A"))
	p.issueMu.Unlock()
	if !stalled() {
		t.Error("a terminal sequence is not a person typing")
	}
	p.issueMu.Lock()
	p.noteInputLocked([]byte("wait"))
	p.issueMu.Unlock()
	if stalled() {
		t.Error("a person is using this terminal")
	}
}

func TestTrustQuestionWaitsForTheUser(t *testing.T) {
	claude := []string{"──────", " Trust this folder?", " /work/repo", " Files here can run code without asking.", " ❯ No, exit", "   Yes, I trust this folder", " enter to confirm · esc to cancel"}
	codex := []string{"  Folder access", "  /work/repo", "  Trust this folder? Codex can read, edit, and run files here", "› 1. Trust and continue", "  2. Back to Agent Command Center"}
	for name, screen := range map[string][]string{"claude-code": claude, "codex": codex} {
		p, _ := reportingProcess(name)
		var sent []byte
		p.trustAckWrite = func(b []byte) error { sent = append(sent, b...); return nil }
		p.detectIssues([]byte(strings.Join(screen, "\n") + "\n"))
		p.scanInputDialog(screen)
		wantState(t, p, ActivityUnknown, AgentIssueInputRequired)
		if len(sent) > 0 {
			t.Errorf("%s: answered by itself with %q", name, sent)
		}
		p.scanInputDialog([]string{"working"})
		wantState(t, p, ActivityUnknown, AgentIssueNone)
	}
	p, _ := reportingProcess("claude-code")
	p.scanInputDialog([]string{"the dialog says: Trust this folder?", "Yes, I trust this folder"})
	wantState(t, p, ActivityUnknown, AgentIssueNone)
}
