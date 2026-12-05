package models

// LogEntry represents metadata for a single agent session log.
type LogEntry struct {
	LogID         string `yaml:"log_id"`
	ProjectID     string `yaml:"project_id"`
	TaskNumber    int    `yaml:"task_number"`
	SessionNumber int    `yaml:"session_number"`
	Agent         string `yaml:"agent"`
	Mode          string `yaml:"mode"`
	StartedAt     string `yaml:"started_at"`
	EndedAt       string `yaml:"ended_at"`
	Status        string `yaml:"status"`
	HasTranscript bool   `yaml:"has_transcript"` // true if a JSONL transcript is available
	// ConversationID ties together the runs of one conversation: a session
	// and every later session that resumed it share it. Logs written before
	// v11 get one the first time they are listed.
	ConversationID string `yaml:"conversation_id"`
	// Tokens is the session's total token usage, read from the usage
	// sidecar. Zero when the session has no token data.
	Tokens int64 `yaml:"-"`
}

// LogUsage is the token usage of one agent session, summed from its JSONL
// transcript. It is stored next to the session log as `<logID>.usage.json`
// so a rollup reads one small file instead of re-parsing the transcript.
//
// Input counts only uncached prompt tokens; cache reads and cache writes
// are reported separately because they are billed at different rates.
type LogUsage struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	// Messages is the number of model responses the totals were summed
	// from. Zero means the transcript carried no usage records.
	Messages int `json:"messages"`
}

// Total is every token the session processed.
func (u LogUsage) Total() int64 {
	return u.Input + u.Output + u.CacheRead + u.CacheWrite
}
