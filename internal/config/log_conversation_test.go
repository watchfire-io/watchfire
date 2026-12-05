package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func conversationOf(t *testing.T, projectID, logID string) string {
	t.Helper()
	id, err := LogConversationID(projectID, logID)
	if err != nil {
		t.Fatalf("LogConversationID(%s): %v", logID, err)
	}
	return id
}

// A session and a later one that resumed it keep the agent's session ID in
// their transcripts, so two logs written before conversation IDs existed
// still end up in the same conversation.
func TestLogsWithoutConversationIDGetOne(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	const project = "p1"
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	first, err := WriteLog(project, 0, 0, "claude-code", "chat", "stopped", start, []string{"line one", "---", "line three"})
	if err != nil {
		t.Fatal(err)
	}
	second, _ := WriteLog(project, 0, 0, "claude-code", "session", "stopped", start.Add(time.Hour), []string{"again"})
	silent, _ := WriteLog(project, 0, 0, "claude-code", "chat", "stopped", start.Add(2*time.Hour), nil)

	src := filepath.Join(t.TempDir(), "t.jsonl")
	if stepErr := os.WriteFile(src, []byte(`{"type":"custom-title","sessionId":"abc-123"}`+"\n"), 0o600); stepErr != nil {
		t.Fatal(stepErr)
	}
	for _, id := range []string{first.LogID, second.LogID} {
		if stepErr := CopyTranscript(project, id, src); stepErr != nil {
			t.Fatal(stepErr)
		}
	}

	if got := conversationOf(t, project, first.LogID); got != "abc-123" {
		t.Fatalf("conversation of a log with a transcript = %q, want the agent's session ID", got)
	}
	if got := conversationOf(t, project, second.LogID); got != "abc-123" {
		t.Fatalf("the resumed run landed in conversation %q, want abc-123", got)
	}

	// No transcript: a generated ID, the same on every later listing.
	generated := conversationOf(t, project, silent.LogID)
	if generated == "" || generated == "abc-123" {
		t.Fatalf("generated conversation ID = %q", generated)
	}
	if again := conversationOf(t, project, silent.LogID); again != generated {
		t.Fatalf("generated ID changed between listings: %q then %q", generated, again)
	}

	// The header gained one line; the body — including a "---" of its own —
	// is untouched.
	_, body, err := ReadLog(project, silent.LogID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(body) != "" {
		t.Errorf("empty log body became %q", body)
	}
	logsDir, _ := GlobalLogsDir()
	raw, _ := os.ReadFile(filepath.Join(logsDir, project, first.LogID+".log"))
	if !strings.HasSuffix(string(raw), "---\nline one\n---\nline three\n") {
		t.Errorf("log body was damaged by the header rewrite:\n%s", raw)
	}
	if strings.Count(string(raw), "conversation_id: ") != 1 {
		t.Errorf("want exactly one conversation_id line:\n%s", raw)
	}
}

// A session that knows its conversation writes it; nothing is derived.
func TestWriteConversationLogKeepsItsID(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	entry, err := WriteConversationLog("p1", "conv-9", 0, 0, "claude-code", "session", "stopped", time.Now().Add(-time.Minute), []string{"x"})
	if err != nil {
		t.Fatal(err)
	}
	if got := conversationOf(t, "p1", entry.LogID); got != "conv-9" {
		t.Fatalf("conversation = %q, want conv-9", got)
	}
}
