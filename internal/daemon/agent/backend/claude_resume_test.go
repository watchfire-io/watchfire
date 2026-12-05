package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const resumeTranscript = `{"type":"custom-title","customTitle":"demo:chat","sessionId":"c5c49c05-d11b-4445-8bf3-90cc15f4e31f"}
{"type":"mode","sessionId":"c5c49c05-d11b-4445-8bf3-90cc15f4e31f"}
{"type":"user","sessionId":"c5c49c05-d11b-4445-8bf3-90cc15f4e31f","cwd":"/work/demo.app","message":{"role":"user","content":"hi"}}
`

func TestClaudeResumeInfo(t *testing.T) {
	dir := t.TempDir()
	stored := filepath.Join(dir, "chat-0.jsonl")
	if err := os.WriteFile(stored, []byte(resumeTranscript), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Claude{}
	id, wd, err := c.ResumeInfo(stored)
	if err != nil {
		t.Fatalf("ResumeInfo: %v", err)
	}
	if id != "c5c49c05-d11b-4445-8bf3-90cc15f4e31f" || wd != "/work/demo.app" {
		t.Fatalf("got id=%q workDir=%q", id, wd)
	}

	// A session nobody typed into has an ID but no conversation.
	empty := filepath.Join(dir, "empty.jsonl")
	head := strings.SplitAfterN(resumeTranscript, "\n", 3)
	if err := os.WriteFile(empty, []byte(head[0]+head[1]), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.ResumeInfo(empty); err == nil {
		t.Fatal("expected an error for a transcript with no conversation")
	}
}

func TestClaudeEnsureResumableRestoresPrunedTranscript(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	stored := filepath.Join(t.TempDir(), "chat-0.jsonl")
	if err := os.WriteFile(stored, []byte(resumeTranscript), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Claude{}
	const id = "c5c49c05-d11b-4445-8bf3-90cc15f4e31f"
	if err := c.EnsureResumable("/work/demo.app", id, stored); err != nil {
		t.Fatalf("EnsureResumable: %v", err)
	}
	want := filepath.Join(home, ".claude", "projects", "-work-demo-app", id+".jsonl")
	got, err := os.ReadFile(want)
	if err != nil || string(got) != resumeTranscript {
		t.Fatalf("restored transcript missing or wrong at %s: %v", want, err)
	}

	// Claude's own copy is newer than ours — it must never be overwritten.
	if err := os.WriteFile(want, []byte("newer"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.EnsureResumable("/work/demo.app", id, stored); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(want); string(got) != "newer" {
		t.Fatalf("existing transcript was overwritten: %q", got)
	}

	if _, err := c.SessionTranscriptPath("/work/demo.app", "../escape"); err == nil {
		t.Fatal("a session ID with a path separator must be rejected")
	}
}

func TestClaudeBuildCommandResume(t *testing.T) {
	c := &Claude{}
	cmd, err := c.BuildCommand(CommandOpts{SessionName: "demo:session", SystemPrompt: "sp", InitialPrompt: "carry on", ResumeSessionID: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(cmd.Args, " ")
	if !strings.Contains(joined, "--resume abc carry on") {
		t.Fatalf("resume flag must precede the prompt: %q", joined)
	}
	fresh, _ := c.BuildCommand(CommandOpts{SessionName: "demo:session", SystemPrompt: "sp"})
	if strings.Contains(strings.Join(fresh.Args, " "), "--resume") {
		t.Fatal("a fresh session must not pass --resume")
	}
}
