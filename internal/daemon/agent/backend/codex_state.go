package backend

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Codex writes everything it does to the session's rollout file as it
// happens, so that file is both transcript and state report.

type codexRolloutLine struct {
	Timestamp time.Time `json:"timestamp"`
	Type      string    `json:"type"`
	Payload   struct {
		Type      string          `json:"type"`
		ID        string          `json:"id"`
		Cwd       string          `json:"cwd"`
		Source    json.RawMessage `json:"source"`
		Timestamp time.Time       `json:"timestamp"`
		Error     *struct {
			Message string          `json:"message"`
			Info    json.RawMessage `json:"codex_error_info"`
		} `json:"error"`
	} `json:"payload"`
}

// StateFile implements StateReporter.
func (c *Codex) StateFile(_, workDir, sessionName string, started time.Time) string {
	path, err := c.LocateTranscript(workDir, started, sessionName)
	if err != nil {
		return ""
	}
	return path
}

// ParseState implements StateReporter.
func (c *Codex) ParseState(line []byte) StateEvent {
	var l codexRolloutLine
	if json.Unmarshal(line, &l) != nil || l.Type != "event_msg" {
		return StateEvent{}
	}
	out := StateEvent{At: l.Timestamp}
	switch l.Payload.Type {
	case "task_started", "turn_started":
		out.Kind = StateWorking
	case "turn_aborted":
		out.Kind = StateIdle
	case "task_complete", "turn_complete":
		out.Kind = StateIdle
		if e := l.Payload.Error; e != nil {
			out.Message = e.Message
			// The info is a name, or an object keyed by it.
			info := string(e.Info)
			switch {
			case strings.Contains(info, "usage_limit_exceeded"):
				out.Kind = StateLimited
			case strings.Contains(info, "unauthorized"):
				out.Kind = StateAuth
			}
		}
	}
	return out
}

// codexSessionMeta reads the first line of a rollout.
func codexSessionMeta(path string) (codexRolloutLine, error) {
	var l codexRolloutLine
	f, err := os.Open(path) //nolint:gosec // daemon-controlled session dirs
	if err != nil {
		return l, err
	}
	defer func() { _ = f.Close() }()
	line, _ := bufio.NewReaderSize(f, 64*1024).ReadBytes('\n')
	if err := json.Unmarshal(line, &l); err != nil {
		return l, err
	}
	if l.Type != "session_meta" {
		return l, fmt.Errorf("not a codex session file")
	}
	return l, nil
}

// codexHelperRollout reports whether a rollout belongs to a helper agent the
// session started: its source is an object, a session's own is a name.
func codexHelperRollout(path string) bool {
	meta, err := codexSessionMeta(path)
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(meta.Payload.Source)), "{")
}

// ResumeInfo implements Resumer.
func (c *Codex) ResumeInfo(storedTranscript string) (sessionID, workDir string, err error) {
	meta, err := codexSessionMeta(storedTranscript)
	if err != nil || meta.Payload.ID == "" || meta.Payload.Cwd == "" {
		return "", "", fmt.Errorf("the transcript holds no conversation to resume")
	}
	return meta.Payload.ID, meta.Payload.Cwd, nil
}

// TranscriptSessionID implements Resumer.
func (c *Codex) TranscriptSessionID(storedTranscript string) string {
	meta, err := codexSessionMeta(storedTranscript)
	if err != nil {
		return ""
	}
	return meta.Payload.ID
}

// SessionTranscriptPath implements Resumer. A Codex session keeps its files
// in its own session home, so there is no path that follows from the ID.
func (c *Codex) SessionTranscriptPath(_, _ string) (string, error) {
	return "", fmt.Errorf("codex keeps transcripts per session home")
}

// EnsureResumable implements Resumer; InstallResume does the work, once the
// session home exists.
func (c *Codex) EnsureResumable(_, _, storedTranscript string) error {
	_, err := os.Stat(storedTranscript)
	return err
}

var codexSessionIDRe = regexp.MustCompile(`^[0-9A-Za-z-]{1,64}$`)

// InstallResume implements ResumeInstaller: it puts the stored rollout where
// `codex resume <id>` looks for it.
func (c *Codex) InstallResume(sessionName, sessionID, storedTranscript string) error {
	if !codexSessionIDRe.MatchString(sessionID) {
		return fmt.Errorf("codex: invalid session id %q", sessionID)
	}
	home, err := codexSessionHomeForName(sessionName)
	if err != nil {
		return err
	}
	meta, err := codexSessionMeta(storedTranscript)
	if err != nil {
		return err
	}
	at := meta.Payload.Timestamp
	if at.IsZero() {
		at = meta.Timestamp
	}
	data, err := os.ReadFile(storedTranscript) //nolint:gosec // daemon-controlled session log dir
	if err != nil {
		return err
	}
	sessions := filepath.Join(home, "sessions")
	// A crash can leave the last session's files behind under the same name.
	if err := os.RemoveAll(sessions); err != nil {
		return err
	}
	dir := filepath.Join(sessions, at.Format("2006"), at.Format("01"), at.Format("02"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	name := fmt.Sprintf("rollout-%s-%s.jsonl", at.Format("2006-01-02T15-04-05"), sessionID)
	return os.WriteFile(filepath.Join(dir, name), data, 0o600)
}

// codexInjectedText reports whether a user message is context Codex added
// rather than something the user wrote.
func codexInjectedText(text string) bool {
	text = strings.TrimSpace(text)
	for _, p := range []string{"<environment_context>", "<user_instructions>", "<skills_instructions>", "<permissions instructions>", "# AGENTS.md instructions"} {
		if strings.HasPrefix(text, p) {
			return true
		}
	}
	return false
}

var (
	_ StateReporter   = (*Codex)(nil)
	_ StateReporter   = (*Claude)(nil)
	_ Resumer         = (*Codex)(nil)
	_ ResumeInstaller = (*Codex)(nil)
)
