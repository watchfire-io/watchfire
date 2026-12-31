package backend

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/watchfire-io/watchfire/internal/models"
)

// ClaudeBackendName is the registry key for the Claude Code backend.
const ClaudeBackendName = "claude-code"

// Claude implements Backend for the Claude Code CLI.
type Claude struct{}

// Name returns the stable registry identifier.
func (c *Claude) Name() string { return ClaudeBackendName }

// DisplayName returns the human-readable label.
func (c *Claude) DisplayName() string { return "Claude Code" }

// ResolveExecutable locates the `claude` binary: settings map → PATH → fallbacks.
func (c *Claude) ResolveExecutable(s *models.Settings) (string, error) {
	if s != nil && s.Agents != nil {
		if cfg, ok := s.Agents[ClaudeBackendName]; ok && cfg != nil && cfg.Path != "" {
			if _, err := os.Stat(cfg.Path); err == nil {
				return cfg.Path, nil
			}
		}
	}

	if path, err := exec.LookPath("claude"); err == nil {
		return path, nil
	}

	homeDir, _ := os.UserHomeDir()
	fallbacks := []string{
		filepath.Join(homeDir, ".claude", "local", "claude"),
		filepath.Join(homeDir, ".local", "bin", "claude"),
		filepath.Join(homeDir, ".npm-global", "bin", "claude"),
	}
	if runtime.GOOS == "darwin" {
		fallbacks = append(fallbacks,
			"/opt/homebrew/bin/claude",
			"/usr/local/bin/claude",
		)
	} else {
		fallbacks = append(fallbacks,
			"/usr/local/bin/claude",
			"/usr/bin/claude",
		)
	}
	for _, p := range fallbacks {
		if runtime.GOOS == "windows" {
			p += ".exe"
		}
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}

	return "", fmt.Errorf("claude binary not found. Install Claude Code or set path in ~/.watchfire/settings.yaml")
}

// BuildCommand produces the Claude Code PTY invocation.
func (c *Claude) BuildCommand(opts CommandOpts) (Command, error) {
	promptFlag, prompt := "--append-system-prompt", opts.SystemPrompt
	if runtime.GOOS == "windows" && opts.EventsFile != "" {
		// A command line holds 32,767 characters there, and a project's
		// definition alone can be longer.
		file := filepath.Join(filepath.Dir(opts.EventsFile), "system-prompt.md")
		if err := os.WriteFile(file, []byte(prompt), 0o600); err != nil {
			return Command{}, fmt.Errorf("write the system prompt: %w", err)
		}
		promptFlag, prompt = "--append-system-prompt-file", file
	}
	args := []string{
		"--name", opts.SessionName,
		promptFlag, prompt,
		"--dangerously-skip-permissions",
	}
	stateArgs, env := claudeStateArgs(opts.EventsFile)
	args = append(args, stateArgs...)
	if opts.ResumeSessionID != "" {
		args = append(args, "--resume", opts.ResumeSessionID)
	}
	if opts.InitialPrompt != "" {
		args = append(args, opts.InitialPrompt)
	}
	if len(opts.ExtraArgs) > 0 {
		args = append(args, opts.ExtraArgs...)
	}
	return Command{Args: args, Env: env, PasteInitialPrompt: false}, nil
}

// SandboxExtras returns the Claude-specific paths the sandbox policy must allow.
func (c *Claude) SandboxExtras() SandboxExtras {
	return SandboxExtras{
		WritableSubpaths: []string{"~/.claude"},
		WritableLiterals: []string{"~/.claude.json"},
		CachePatterns:    []string{"~/Library/Caches/claude-cli-nodejs"},
		StripEnv:         []string{"CLAUDECODE"},
	}
}

// InstallSystemPrompt is a no-op for Claude — the prompt is delivered via
// --append-system-prompt on the command line.
func (c *Claude) InstallSystemPrompt(workDir, composedPrompt string) error {
	return nil
}

// LocateTranscript finds the Claude Code JSONL transcript for a session.
// workDir is where claude ran; sessionHint is the --name value (matches
// customTitle in the JSONL first line).
func (c *Claude) LocateTranscript(workDir string, started time.Time, sessionHint string) (string, error) {
	if workDir == "" || sessionHint == "" {
		return "", fmt.Errorf("workDir and sessionHint are required")
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}

	transcriptDir := filepath.Join(homeDir, ".claude", "projects", claudeProjectDirName(workDir))

	entries, err := os.ReadDir(transcriptDir)
	if err != nil {
		return "", fmt.Errorf("transcript dir not found: %w", err)
	}

	// Session names are REUSED across runs (every chat session in a
	// project is "<slug>:chat"), so several transcripts can carry the
	// same customTitle. Returning the first directory-order match picked
	// an arbitrary — usually old, dead — file: watch mode then replayed
	// a stale conversation and tailed a file nobody was writing. Filter
	// matches to files touched at/after this session's start and take
	// the freshest. The cutoff is the start itself, NOT start-minus-
	// slack: a predecessor session (same reused name) always dies
	// before this one starts, so its final mtime precedes `started` —
	// and a slack window re-admits a predecessor killed seconds earlier
	// (observed live after a daemon restart). Both timestamps come from
	// the same machine clock, so no skew allowance is needed.
	cutoff := started
	var (
		best      string
		bestMtime time.Time
	)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		path := filepath.Join(transcriptDir, e.Name())
		title, err := readClaudeTranscriptTitle(path)
		if err != nil || title != sessionHint {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		mt := info.ModTime()
		if mt.Before(cutoff) {
			continue // a previous session that reused the name
		}
		if best == "" || mt.After(bestMtime) {
			best, bestMtime = path, mt
		}
	}
	if best != "" {
		return best, nil
	}

	return "", fmt.Errorf("no transcript found for session %q in %s", sessionHint, transcriptDir)
}

// ResumeInfo reads the session ID and working directory out of a stored
// Claude Code transcript. Every line carries the session ID; the working
// directory first appears on a conversation line, so a transcript with no
// exchange at all has nothing to resume.
func (c *Claude) ResumeInfo(storedTranscript string) (sessionID, workDir string, err error) {
	f, err := os.Open(storedTranscript) //nolint:gosec // daemon-controlled session log dir
	if err != nil {
		return "", "", err
	}
	defer func() { _ = f.Close() }()

	// Lines can be several megabytes (tool results are inlined).
	r := bufio.NewReaderSize(f, 256*1024)
	for sessionID == "" || workDir == "" {
		line, readErr := r.ReadBytes('\n')
		if len(line) > 0 {
			var entry struct {
				SessionID string `json:"sessionId"`
				Cwd       string `json:"cwd"`
			}
			if json.Unmarshal(line, &entry) == nil {
				if sessionID == "" {
					sessionID = entry.SessionID
				}
				if workDir == "" {
					workDir = entry.Cwd
				}
			}
		}
		if readErr != nil {
			break
		}
	}
	if sessionID == "" || workDir == "" {
		return "", "", fmt.Errorf("the transcript holds no conversation to resume")
	}
	return sessionID, workDir, nil
}

// TranscriptSessionID reads the session ID off the head of a transcript;
// every line carries it, starting with the first.
func (c *Claude) TranscriptSessionID(storedTranscript string) string {
	f, err := os.Open(storedTranscript) //nolint:gosec // daemon-controlled session log dir
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	r := bufio.NewReaderSize(f, 64*1024)
	for i := 0; i < 20; i++ {
		line, readErr := r.ReadBytes('\n')
		var entry struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(line, &entry) == nil && entry.SessionID != "" {
			return entry.SessionID
		}
		if readErr != nil {
			break
		}
	}
	return ""
}

// SessionTranscriptPath is ~/.claude/projects/<dir>/<session-id>.jsonl.
func (c *Claude) SessionTranscriptPath(workDir, sessionID string) (string, error) {
	if workDir == "" || sessionID == "" || strings.ContainsAny(sessionID, "/\\") {
		return "", fmt.Errorf("workDir and a valid session ID are required")
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(homeDir, ".claude", "projects", claudeProjectDirName(workDir), sessionID+".jsonl"), nil
}

// EnsureResumable puts the stored transcript back where Claude Code looks
// for it when Claude's own copy has been pruned. An existing copy is never
// touched: it is the newer of the two.
func (c *Claude) EnsureResumable(workDir, sessionID, storedTranscript string) error {
	dst, err := c.SessionTranscriptPath(workDir, sessionID)
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(dst); statErr == nil {
		return nil
	}
	data, err := os.ReadFile(storedTranscript) //nolint:gosec // daemon-controlled session log dir
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

// claudeProjectDirName reproduces Claude Code's per-project transcript
// directory name: the working directory with EVERY non-alphanumeric
// character replaced by "-" (observed: "/Users/x/source/n9o.xyz" →
// "-Users-x-source-n9o-xyz", "blowfish_examples" → "blowfish-examples";
// case is preserved). Replacing only "/" — the old behavior — missed
// dots and underscores, so projects like n9o.xyz never had a transcript
// located: no watch-mode relay and no session-log transcript capture.
func claudeProjectDirName(workDir string) string {
	var b strings.Builder
	b.Grow(len(workDir))
	for _, r := range workDir {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}

func readClaudeTranscriptTitle(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	if !scanner.Scan() {
		return "", fmt.Errorf("empty file")
	}

	var entry struct {
		Type        string `json:"type"`
		CustomTitle string `json:"customTitle"`
	}
	if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
		return "", err
	}
	if entry.Type != "custom-title" {
		return "", fmt.Errorf("first line is not custom-title")
	}
	return entry.CustomTitle, nil
}

type claudeTranscriptEntry struct {
	Type    string          `json:"type"`
	Message json.RawMessage `json:"message"`
}

type claudeTranscriptMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type claudeContentBlock struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Name  string `json:"name"`
	Input any    `json:"input"`
	ID    string `json:"id"`
}

// FormatTranscript reads a Claude Code JSONL transcript and renders it as
// readable User/Assistant/System text.
func (c *Claude) FormatTranscript(jsonlPath string) (string, error) {
	f, err := os.Open(jsonlPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	var sb strings.Builder
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for scanner.Scan() {
		var entry claudeTranscriptEntry
		if err := json.Unmarshal(scanner.Bytes(), &entry); err != nil {
			continue
		}
		switch entry.Type {
		case "user", "assistant", "system":
			formatClaudeMessage(&sb, entry)
		}
	}

	return sb.String(), scanner.Err()
}

func formatClaudeMessage(sb *strings.Builder, entry claudeTranscriptEntry) {
	var msg claudeTranscriptMessage
	if err := json.Unmarshal(entry.Message, &msg); err != nil || len(msg.Content) == 0 {
		return
	}

	var contentStr string
	if err := json.Unmarshal(msg.Content, &contentStr); err == nil {
		if strings.TrimSpace(contentStr) == "" {
			return
		}
		sb.WriteString("## ")
		sb.WriteString(claudeRoleLabel(msg.Role))
		sb.WriteString("\n\n")
		sb.WriteString(contentStr)
		sb.WriteString("\n\n")
		return
	}

	var blocks []claudeContentBlock
	if err := json.Unmarshal(msg.Content, &blocks); err != nil {
		return
	}

	hasToolResult := false
	for _, b := range blocks {
		if b.Type == "tool_result" {
			hasToolResult = true
			break
		}
	}
	if hasToolResult {
		return
	}

	var parts []string
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if strings.TrimSpace(b.Text) != "" {
				parts = append(parts, b.Text)
			}
		case "tool_use":
			parts = append(parts, fmt.Sprintf("[Tool: %s]", b.Name))
		case "thinking":
			// skip — internal reasoning
		}
	}

	if len(parts) == 0 {
		return
	}

	sb.WriteString("## ")
	sb.WriteString(claudeRoleLabel(msg.Role))
	sb.WriteString("\n\n")
	sb.WriteString(strings.Join(parts, "\n\n"))
	sb.WriteString("\n\n")
}

func claudeRoleLabel(role string) string {
	switch role {
	case "user":
		return "User"
	case "assistant":
		return "Assistant"
	case "system":
		return "System"
	default:
		return strings.Title(role) //nolint:staticcheck
	}
}

func init() {
	Register(&Claude{})
}
