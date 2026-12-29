package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const codexRollout = `{"timestamp":"2026-12-29T13:03:46.717Z","type":"session_meta","payload":{"id":"01a2c1e6-5175-7143-b131-103336deb070","timestamp":"2026-12-29T13:03:46.672Z","cwd":"/work/repo","source":"cli"}}
{"timestamp":"2026-12-29T13:03:46.754Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>\n  <cwd>/work/repo</cwd>"}]}}
{"timestamp":"2026-12-29T13:03:46.755Z","type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"internal"}]}}
{"timestamp":"2026-12-29T13:03:46.761Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hello there"}]}}
{"timestamp":"2026-12-29T13:03:46.770Z","type":"response_item","payload":{"type":"function_call","name":"exec_command"}}
{"timestamp":"2026-12-29T13:03:46.780Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Hello back."}]}}
`

func TestCodexResumeRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stored := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(stored, []byte(codexRollout), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &Codex{}
	id, dir, err := c.ResumeInfo(stored)
	if err != nil || id != "01a2c1e6-5175-7143-b131-103336deb070" || dir != "/work/repo" {
		t.Fatalf("ResumeInfo = %q %q %v", id, dir, err)
	}
	if stepErr := c.InstallResume("p:session", id, stored); stepErr != nil {
		t.Fatal(stepErr)
	}
	found, err := c.LocateTranscript("/work/repo", time.Now(), "p:session")
	if err != nil || !strings.HasSuffix(found, "sessions/2026/12/29/rollout-2026-12-29T13-03-46-"+id+".jsonl") {
		t.Fatalf("installed at %q, %v", found, err)
	}
	// A helper agent's newer file is not the session's.
	helper := filepath.Join(filepath.Dir(found), "rollout-2026-12-29T14-00-00-x.jsonl")
	if stepErr := os.WriteFile(helper, []byte(`{"type":"session_meta","payload":{"id":"x","source":{"subagent":"review"}}}`+"\n"), 0o600); stepErr != nil {
		t.Fatal(stepErr)
	}
	if again, _ := c.LocateTranscript("/work/repo", time.Now(), "p:session"); again != found {
		t.Errorf("picked the helper's file %q", again)
	}
	cmd, err := c.BuildCommand(CommandOpts{SessionName: "p:session", ResumeSessionID: id, InitialPrompt: "go on"})
	if err != nil || !strings.HasSuffix(strings.Join(cmd.Args, " "), "resume "+id+" go on") {
		t.Errorf("args %v, %v", cmd.Args, err)
	}
	if err := c.InstallResume("p:session", "../../x", stored); err == nil {
		t.Error("accepted an id that leaves the folder")
	}
}

func TestCodexFormatsCurrentRollouts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	if err := os.WriteFile(path, []byte(codexRollout), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := (&Codex{}).FormatTranscript(path)
	want := "## User\n\nhello there\n\n## Assistant\n\n[Tool: exec_command]\n\n## Assistant\n\nHello back.\n\n"
	if err != nil || got != want {
		t.Errorf("got %q, %v", got, err)
	}
}
