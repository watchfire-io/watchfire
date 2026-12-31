//go:build !windows

package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	pb "github.com/watchfire-io/watchfire/proto"
)

// storedSession plants a finished session in the project's log directory,
// the way writeSessionLog leaves one: a .log with its header and the
// agent's JSONL transcript next to it.
func (e *e2e) storedSession(projectID, mode string, taskNumber int, claudeID, cwd string) string {
	e.t.Helper()
	entry, err := config.WriteLog(projectID, taskNumber, 0, "claude-code", mode, "stopped", time.Now().Add(-time.Hour), []string{"bye"})
	if err != nil {
		e.t.Fatalf("WriteLog: %v", err)
	}
	src := filepath.Join(e.home, entry.LogID+".src.jsonl")
	body := `{"type":"custom-title","customTitle":"x:chat","sessionId":"` + claudeID + `"}` + "\n"
	if cwd != "" {
		body += `{"type":"user","sessionId":"` + claudeID + `","cwd":"` + cwd + `","message":{"role":"user","content":"hi"}}` + "\n"
	}
	if err := os.WriteFile(src, []byte(body), 0o600); err != nil {
		e.t.Fatal(err)
	}
	if err := config.CopyTranscript(projectID, entry.LogID, src); err != nil {
		e.t.Fatalf("CopyTranscript: %v", err)
	}
	return entry.LogID
}

func (e *e2e) agentLogHas(sub string) bool {
	data, _ := os.ReadFile(e.agentLog)
	return strings.Contains(string(data), sub)
}

// A past session in the main checkout is resumed there, with the agent told
// which conversation to continue.
func TestE2EResumePastSessionInMainCheckout(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("resume-main", nil, false)
	const claudeID = "11111111-2222-3333-4444-555555555555"
	logID := e.storedSession(id, "chat", 0, claudeID, dir)

	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: logID, BaseRef: "main"}); err == nil {
		t.Errorf("a resumed session accepted a base ref")
	}
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: "../" + logID}); err == nil {
		t.Errorf("a log id with a path in it was accepted")
	}

	sess, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: logID})
	if err != nil {
		t.Fatalf("StartSession(resume): %v", err)
	}
	if !sess.IsRunning || sess.Workspace != SessionWorkspaceMain || sess.TaskNumber != 0 {
		t.Fatalf("resumed session = %+v, want running in the main checkout", sess)
	}
	// The live session and the log it resumed are one conversation.
	conv, err := config.LogConversationID(id, logID)
	if err != nil || conv == "" {
		t.Fatalf("LogConversationID: %q %v", conv, err)
	}
	if sess.ConversationId != conv {
		t.Errorf("resumed session is in conversation %q, the log in %q", sess.ConversationId, conv)
	}
	if sess.Title != "Chat (resumed)" {
		t.Errorf("title = %q, want it named after the chat it continues", sess.Title)
	}
	// One live session per conversation.
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: logID}); err == nil || !strings.Contains(err.Error(), "already live") {
		t.Errorf("resuming a conversation that is already live: err=%v", err)
	}
	e.waitFor("the agent to be started with --resume", 20*time.Second, func() bool {
		return e.agentLogHas("resume=" + claudeID)
	})
	// The agent had pruned its copy of the conversation; ours was put back.
	restored := filepath.Join(e.home, ".claude", "projects")
	var found bool
	_ = filepath.Walk(restored, func(p string, _ os.FileInfo, _ error) error {
		if filepath.Base(p) == claudeID+".jsonl" {
			found = true
		}
		return nil
	})
	if !found {
		t.Errorf("the stored transcript was not restored under %s", restored)
	}
}

// What cannot be resumed says why instead of quietly starting fresh.
func TestE2EResumeRefusals(t *testing.T) {
	e := newE2E(t)
	id, _ := e.project("resume-refuse", nil, false)

	gone := e.storedSession(id, "chat", 0, "aaaaaaaa-0000-0000-0000-000000000001", filepath.Join(e.home, "no-such-dir"))
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: gone}); err == nil || !strings.Contains(err.Error(), "is gone") {
		t.Errorf("resume in a missing folder: err=%v", err)
	}

	silent := e.storedSession(id, "chat", 0, "aaaaaaaa-0000-0000-0000-000000000002", "")
	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: silent}); err == nil || !strings.Contains(err.Error(), "no conversation") {
		t.Errorf("resume of a session with no conversation: err=%v", err)
	}

	if _, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, ResumeLogId: "chat-0-1999-01-01T00-00-00"}); err == nil {
		t.Errorf("resume of an unknown log was accepted")
	}
	if n := len(e.sessionsOf(id)); n != 0 {
		t.Errorf("%d sessions running after refused resumes, want 0", n)
	}
}

// A new worktree session can start from a chosen branch, and resuming it
// after a stop continues its last conversation.
func TestE2ESessionFromBranchAndResume(t *testing.T) {
	e := newE2E(t)
	id, dir := e.project("from-branch", nil, false)
	e.git(dir, "checkout", "-q", "-b", "develop")
	if err := os.WriteFile(filepath.Join(dir, "develop.txt"), []byte("only on develop\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.git(dir, "add", "-A")
	e.git(dir, "commit", "-q", "-m", "develop work")
	e.git(dir, "checkout", "-q", "main")

	info, err := e.projects.GetGitInfo(e.ctx(), &pb.ProjectId{ProjectId: id})
	if err != nil {
		t.Fatalf("GetGitInfo: %v", err)
	}
	if got := strings.Join(info.LocalBranches, ","); !strings.Contains(got, "develop") || !strings.Contains(got, "main") {
		t.Errorf("local branches = %q, want main and develop", got)
	}

	if _, stepErr := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, BaseRef: "no-such-branch"}); stepErr == nil {
		t.Errorf("an unknown base ref was accepted")
	}
	if _, stepErr := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Workspace: "main", BaseRef: "develop"}); stepErr == nil {
		t.Errorf("a main-checkout session accepted a base ref")
	}
	if tasks, _ := config.LoadAllTasks(dir); len(tasks) != 0 {
		t.Fatalf("refused starts left %d tasks behind", len(tasks))
	}

	sess, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, Prompt: "Build on develop", BaseRef: "develop"})
	if err != nil {
		t.Fatalf("StartSession(base_ref): %v", err)
	}
	if !fileExists(filepath.Join(sess.WorktreePath, "develop.txt")) {
		t.Errorf("the session's worktree does not start from develop")
	}
	if fileExists(filepath.Join(dir, "develop.txt")) {
		t.Errorf("the main checkout was switched to develop")
	}
	task, err := config.LoadTask(dir, int(sess.TaskNumber))
	if err != nil || task.BaseRef != "develop" {
		t.Fatalf("task base_ref = %q (%v), want develop", task.BaseRef, err)
	}

	// Stop it, leave a conversation behind, and resume: the agent is told
	// to continue that conversation in the same worktree.
	e.waitFor("the session to start", 20*time.Second, func() bool { return e.agentLogHas("session 0001") })
	if _, stepErr := e.sessions.StopSession(e.ctx(), &pb.SessionRef{ProjectId: id, SessionId: sess.SessionId}); stepErr != nil {
		t.Fatalf("StopSession: %v", stepErr)
	}
	e.waitFor("the session to stop", 20*time.Second, func() bool {
		for _, s := range e.sessionsOf(id) {
			if s.IsRunning {
				return false
			}
		}
		return true
	})
	const claudeID = "99999999-8888-7777-6666-555555555555"
	e.storedSession(id, "session", int(sess.TaskNumber), claudeID, sess.WorktreePath)

	again, err := e.sessions.StartSession(e.ctx(), &pb.StartSessionRequest{ProjectId: id, TaskNumber: sess.TaskNumber})
	if err != nil {
		t.Fatalf("StartSession(resume task): %v", err)
	}
	if again.WorktreePath != sess.WorktreePath || again.Branch != sess.Branch {
		t.Errorf("resumed in %s on %s, want %s on %s", again.WorktreePath, again.Branch, sess.WorktreePath, sess.Branch)
	}
	e.waitFor("the resumed agent to continue the conversation", 20*time.Second, func() bool {
		return e.agentLogHas("resume=" + claudeID)
	})
}
