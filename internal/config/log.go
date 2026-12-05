package config

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/models"

	"github.com/google/uuid"
)

// WriteLog writes a session log to disk with YAML header + scrollback content.
func WriteLog(projectID string, taskNumber, sessionNumber int, agent, mode, status string, startedAt time.Time, scrollback []string) (*models.LogEntry, error) {
	return WriteConversationLog(projectID, "", taskNumber, sessionNumber, agent, mode, status, startedAt, scrollback)
}

// WriteConversationLog is WriteLog for a session that knows which
// conversation it belongs to. An empty conversationID leaves the log to be
// given one the first time it is listed.
func WriteConversationLog(projectID, conversationID string, taskNumber, sessionNumber int, agent, mode, status string, startedAt time.Time, scrollback []string) (*models.LogEntry, error) {
	if err := EnsureGlobalLogsDir(); err != nil {
		return nil, fmt.Errorf("failed to ensure logs dir: %w", err)
	}

	logsDir, err := GlobalLogsDir()
	if err != nil {
		return nil, err
	}

	projectLogsDir := filepath.Join(logsDir, projectID)
	if mkErr := os.MkdirAll(projectLogsDir, 0o755); mkErr != nil {
		return nil, fmt.Errorf("failed to create project logs dir: %w", mkErr)
	}

	endedAt := time.Now().UTC()
	timestamp := startedAt.Format("2006-01-02T15-04-05")

	var logID string
	if taskNumber > 0 {
		logID = fmt.Sprintf("%04d-%d-%s", taskNumber, sessionNumber, timestamp)
	} else {
		logID = fmt.Sprintf("%s-%d-%s", mode, sessionNumber, timestamp)
	}

	entry := &models.LogEntry{
		LogID:         logID,
		ProjectID:     projectID,
		TaskNumber:    taskNumber,
		SessionNumber: sessionNumber,
		Agent:         agent,
		Mode:          mode,
		StartedAt:     startedAt.UTC().Format(time.RFC3339),
		EndedAt:       endedAt.Format(time.RFC3339),
		Status:        status,

		ConversationID: conversationID,
	}

	filePath := filepath.Join(projectLogsDir, logID+".log")
	f, err := os.Create(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to create log file: %w", err)
	}
	defer func() { _ = f.Close() }()

	w := bufio.NewWriter(f)
	_, _ = fmt.Fprintln(w, "---")
	_, _ = fmt.Fprintf(w, "project_id: %s\n", projectID)
	_, _ = fmt.Fprintf(w, "task_number: %d\n", taskNumber)
	_, _ = fmt.Fprintf(w, "session_number: %d\n", sessionNumber)
	_, _ = fmt.Fprintf(w, "agent: %s\n", agent)
	_, _ = fmt.Fprintf(w, "mode: %s\n", mode)
	_, _ = fmt.Fprintf(w, "started_at: %s\n", entry.StartedAt)
	_, _ = fmt.Fprintf(w, "ended_at: %s\n", entry.EndedAt)
	_, _ = fmt.Fprintf(w, "status: %s\n", status)
	if conversationID != "" {
		_, _ = fmt.Fprintf(w, "%s: %s\n", conversationIDKey, conversationID)
	}
	_, _ = fmt.Fprintln(w, "---")

	for _, line := range scrollback {
		_, _ = fmt.Fprintln(w, line)
	}

	return entry, w.Flush()
}

// ListLogs reads all log files for a project and returns their metadata (newest first).
func ListLogs(projectID string) ([]*models.LogEntry, error) {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return nil, err
	}

	projectLogsDir := filepath.Join(logsDir, projectID)
	dirEntries, err := os.ReadDir(projectLogsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	logs := make([]*models.LogEntry, 0, len(dirEntries))
	for _, e := range dirEntries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
			continue
		}

		entry, err := parseLogHeader(filepath.Join(projectLogsDir, e.Name()))
		if err != nil {
			continue
		}

		// Check if a JSONL transcript exists alongside the .log file
		jsonlName := strings.TrimSuffix(e.Name(), ".log") + ".jsonl"
		if _, statErr := os.Stat(filepath.Join(projectLogsDir, jsonlName)); statErr == nil {
			entry.HasTranscript = true
			if u, ok := ReadLogUsage(projectID, entry.LogID); ok {
				entry.Tokens = u.Total()
			}
		}
		if entry.ConversationID == "" {
			entry.ConversationID = assignConversationID(projectLogsDir, entry)
		}

		logs = append(logs, entry)
	}

	sort.Slice(logs, func(i, j int) bool {
		return logs[i].StartedAt > logs[j].StartedAt
	})

	return logs, nil
}

// ReadLog reads a specific log file and returns metadata + content.
// Prefers JSONL transcript if available, falls back to raw scrollback log.
func ReadLog(projectID, logID string) (*models.LogEntry, string, error) {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return nil, "", err
	}

	// Try JSONL transcript first
	jsonlPath := filepath.Join(logsDir, projectID, logID+".jsonl")
	logPath := filepath.Join(logsDir, projectID, logID+".log")

	// Read metadata from the .log file (always present)
	data, err := os.ReadFile(logPath)
	if err != nil {
		return nil, "", fmt.Errorf("log not found: %w", err)
	}

	entry, fallbackBody := parseLogContent(string(data))
	if entry == nil {
		return nil, "", fmt.Errorf("invalid log format")
	}

	// If JSONL transcript exists, format and return it. Format depends on
	// which agent produced the transcript, so dispatch via the backend
	// registry keyed by the recorded agent name.
	if _, statErr := os.Stat(jsonlPath); statErr == nil {
		entry.HasTranscript = true
		if be, ok := backend.Get(entry.Agent); ok {
			formatted, fmtErr := be.FormatTranscript(jsonlPath)
			if fmtErr == nil && formatted != "" {
				return entry, formatted, nil
			}
		}
	}

	return entry, fallbackBody, nil
}

func parseLogHeader(path string) (*models.LogEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	scanner := bufio.NewScanner(f)
	entry := &models.LogEntry{}
	inHeader := false

	for scanner.Scan() {
		line := scanner.Text()
		if line == "---" {
			if !inHeader {
				inHeader = true
				continue
			}
			break
		}
		if inHeader {
			parseLogHeaderLine(entry, line)
		}
	}

	if entry.LogID == "" {
		entry.LogID = strings.TrimSuffix(filepath.Base(path), ".log")
	}

	return entry, nil
}

func parseLogContent(content string) (entry *models.LogEntry, body string) {
	lines := strings.Split(content, "\n")
	entry = &models.LogEntry{}
	headerEnd := -1
	inHeader := false

	for i, line := range lines {
		if line == "---" {
			if !inHeader {
				inHeader = true
				continue
			}
			headerEnd = i
			break
		}
		if inHeader {
			parseLogHeaderLine(entry, line)
		}
	}

	if headerEnd < 0 {
		return nil, ""
	}

	body = strings.Join(lines[headerEnd+1:], "\n")
	return entry, body
}

func parseLogHeaderLine(entry *models.LogEntry, line string) {
	parts := strings.SplitN(line, ": ", 2)
	if len(parts) != 2 {
		return
	}
	key := strings.TrimSpace(parts[0])
	val := strings.TrimSpace(parts[1])

	switch key {
	case "project_id":
		entry.ProjectID = val
	case "task_number":
		_, _ = fmt.Sscanf(val, "%d", &entry.TaskNumber)
	case "session_number":
		_, _ = fmt.Sscanf(val, "%d", &entry.SessionNumber)
	case "agent":
		entry.Agent = val
	case "mode":
		entry.Mode = val
	case "started_at":
		entry.StartedAt = val
	case "ended_at":
		entry.EndedAt = val
	case "status":
		entry.Status = val
	case conversationIDKey:
		entry.ConversationID = val
	}
}

// conversationIDKey is the log-header key of LogEntry.ConversationID.
const conversationIDKey = "conversation_id"

var conversationIDMu sync.Mutex

// assignConversationID gives a log written without a conversation ID one,
// and records it in the log's header so it is stable from then on.
//
// When the agent kept a transcript, the ID is the agent's own session ID:
// two logs of the same conversation — a session and a later one that resumed
// it — then land on the same ID without ever having been told about each
// other. Otherwise it is a fresh UUID.
func assignConversationID(projectLogsDir string, entry *models.LogEntry) string {
	// Listings run concurrently (the GUI, the insights rollup); only one of
	// them may assign, and the others must see what it wrote.
	conversationIDMu.Lock()
	defer conversationIDMu.Unlock()
	if fresh, err := parseLogHeader(filepath.Join(projectLogsDir, entry.LogID+".log")); err == nil && fresh.ConversationID != "" {
		return fresh.ConversationID
	}

	id := ""
	if entry.HasTranscript {
		if be, ok := backend.Get(entry.Agent); ok {
			if r, canResume := be.(backend.Resumer); canResume {
				id = r.TranscriptSessionID(filepath.Join(projectLogsDir, entry.LogID+".jsonl"))
			}
		}
	}
	if id == "" {
		id = uuid.NewString()
	}
	if err := addLogHeaderLine(filepath.Join(projectLogsDir, entry.LogID+".log"), conversationIDKey, id); err != nil {
		// Unwritable log dir: the ID still groups this listing; a transcript
		// yields the same one next time, a generated one does not.
		return id
	}
	return id
}

// addLogHeaderLine inserts "key: value" before the header's closing "---".
// The file is rewritten through a temp file so a crash leaves it whole.
func addLogHeaderLine(path, key, value string) error {
	data, err := os.ReadFile(path) //nolint:gosec // daemon-controlled session log dir
	if err != nil {
		return err
	}
	const open = "---\n"
	if !bytes.HasPrefix(data, []byte(open)) {
		return fmt.Errorf("log has no header")
	}
	end := bytes.Index(data[len(open):], []byte("\n---\n"))
	if end < 0 {
		return fmt.Errorf("log header is not closed")
	}
	at := len(open) + end + 1 // just past the newline that ends the last header line
	out := make([]byte, 0, len(data)+len(key)+len(value)+3)
	out = append(out, data[:at]...)
	out = append(out, key+": "+value+"\n"...)
	out = append(out, data[at:]...)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil { //nolint:gosec // same mode as the log itself
		return err
	}
	return os.Rename(tmp, path)
}

// LogConversationID returns the conversation a log belongs to, assigning
// one first if the log predates conversation IDs.
func LogConversationID(projectID, logID string) (string, error) {
	logs, err := ListLogs(projectID)
	if err != nil {
		return "", err
	}
	for _, l := range logs {
		if l.LogID == logID {
			return l.ConversationID, nil
		}
	}
	return "", fmt.Errorf("log not found: %s", logID)
}

// DeleteLog removes a session log's .log file and its optional .jsonl
// transcript sibling. Returns an error if the .log file is missing or any
// other filesystem error occurs. Missing .jsonl files are tolerated.
func DeleteLog(projectID, logID string) error {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return err
	}

	projectLogsDir := filepath.Join(logsDir, projectID)
	logPath := filepath.Join(projectLogsDir, logID+".log")
	jsonlPath := filepath.Join(projectLogsDir, logID+".jsonl")

	if err := os.Remove(logPath); err != nil {
		return fmt.Errorf("failed to delete log file: %w", err)
	}

	if err := os.Remove(jsonlPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to delete transcript file: %w", err)
	}
	_ = os.Remove(filepath.Join(projectLogsDir, logID+logUsageSuffix))

	return nil
}

// CopyTranscript copies a JSONL transcript file to the watchfire logs directory.
func CopyTranscript(projectID, logID, srcPath string) error {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return err
	}

	dstPath := filepath.Join(logsDir, projectID, logID+".jsonl")

	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	dst, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer func() { _ = dst.Close() }()

	_, err = io.Copy(dst, src)
	return err
}

// logUsageSuffix names the token-usage sidecar written next to a session log.
const logUsageSuffix = ".usage.json"

// LogTranscriptPath returns where a session log's JSONL transcript lives.
// The file exists only for sessions whose backend exposed a transcript.
func LogTranscriptPath(projectID, logID string) (string, error) {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(logsDir, projectID, logID+".jsonl"), nil
}

// ReadLogUsage reads a session log's token-usage sidecar. ok is false when
// the sidecar does not exist or cannot be parsed.
func ReadLogUsage(projectID, logID string) (usage models.LogUsage, ok bool) {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return usage, false
	}
	data, err := os.ReadFile(filepath.Join(logsDir, projectID, logID+logUsageSuffix)) //nolint:gosec // daemon-controlled path
	if err != nil {
		return usage, false
	}
	if json.Unmarshal(data, &usage) != nil {
		return models.LogUsage{}, false
	}
	return usage, true
}

// WriteLogUsage persists a session log's token-usage sidecar.
func WriteLogUsage(projectID, logID string, usage models.LogUsage) error {
	logsDir, err := GlobalLogsDir()
	if err != nil {
		return err
	}
	data, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(logsDir, projectID, logID+logUsageSuffix), data, 0o644) //nolint:gosec // process-private data
}
