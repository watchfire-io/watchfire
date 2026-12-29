package metrics

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/watchfire-io/watchfire/internal/models"
)

// transcriptLine is the part of a Claude Code JSONL transcript line that
// carries token usage. Other backends' transcripts have no such records and
// simply yield a zero LogUsage.
type transcriptLine struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	// Codex reports running totals for the whole conversation instead.
	Payload *struct {
		Type string `json:"type"`
		Info *struct {
			Total *codexTotals `json:"total_token_usage"`
		} `json:"info"`
	} `json:"payload"`
	Message *struct {
		ID    string `json:"id"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// codexTotals are Codex's running totals; Input includes the cached part.
type codexTotals struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

// TranscriptUsage sums the token usage recorded in a JSONL transcript.
//
// A transcript writes one line per content block, and every line of the same
// model response repeats that response's usage. Usage is therefore counted
// once per message ID (the last line seen wins, since it carries the final
// output count) rather than once per line.
//
// A missing file returns a zero LogUsage and no error.
func TranscriptUsage(path string) (models.LogUsage, error) {
	return TranscriptUsageSince(path, time.Time{})
}

// TranscriptUsageSince is TranscriptUsage for one run of a conversation: it
// skips responses stamped before `since`. A resumed session appends to the
// transcript of the session it continues, so without the cutoff every
// earlier run's tokens would be counted again. A zero `since`, or a line
// with no readable timestamp, counts.
func TranscriptUsageSince(path string, since time.Time) (models.LogUsage, error) {
	var out models.LogUsage
	f, err := os.Open(path) //nolint:gosec // daemon-controlled session log dir
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, err
	}
	defer func() { _ = f.Close() }()

	type usage struct{ in, out, cacheRead, cacheWrite int64 }
	byMessage := map[string]usage{}
	var order []string
	anonymous := 0
	// Codex: the totals before this run, the latest ones, and how often they
	// went up (one model response each).
	var before, latest codexTotals
	responses := 0

	// Transcript lines can be several megabytes (tool results are inlined),
	// so read with a Reader instead of a fixed-buffer Scanner.
	r := bufio.NewReaderSize(f, 256*1024)
	for {
		line, readErr := r.ReadBytes('\n')
		if len(line) > 0 {
			var tl transcriptLine
			parsed := json.Unmarshal(line, &tl) == nil
			if parsed && tl.Type == "event_msg" && tl.Payload != nil && tl.Payload.Type == "token_count" &&
				tl.Payload.Info != nil && tl.Payload.Info.Total != nil {
				total := *tl.Payload.Info.Total
				if stampedBefore(tl.Timestamp, since) {
					before = total
				} else if total != latest && total != before {
					responses++
				}
				latest = total
			}
			if parsed && tl.Message != nil && tl.Message.Usage != nil && !stampedBefore(tl.Timestamp, since) {
				u := tl.Message.Usage
				id := tl.Message.ID
				if id == "" {
					anonymous++
					id = "anon-" + strconv.Itoa(anonymous)
				}
				if _, seen := byMessage[id]; !seen {
					order = append(order, id)
				}
				byMessage[id] = usage{
					in:         u.InputTokens,
					out:        u.OutputTokens,
					cacheRead:  u.CacheReadInputTokens,
					cacheWrite: u.CacheCreationInputTokens,
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return models.LogUsage{}, readErr
		}
	}

	for _, id := range order {
		u := byMessage[id]
		out.Input += u.in
		out.Output += u.out
		out.CacheRead += u.cacheRead
		out.CacheWrite += u.cacheWrite
	}
	out.Messages = len(order) + responses
	if responses > 0 {
		out.Input += latest.Input - latest.Cached - (before.Input - before.Cached)
		out.Output += latest.Output - before.Output
		out.CacheRead += latest.Cached - before.Cached
		out.CacheWrite += latest.CacheWrite - before.CacheWrite
	}
	return out, nil
}

// stampedBefore reports whether a transcript timestamp is earlier than since.
func stampedBefore(stamp string, since time.Time) bool {
	if since.IsZero() || stamp == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil {
		return false
	}
	// A second of slack: the daemon stamps the start just before the agent
	// process exists, and both clocks are the same machine's.
	return t.Before(since.Add(-time.Second))
}
