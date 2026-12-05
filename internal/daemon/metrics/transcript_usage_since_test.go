package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A resumed session appends to the transcript of the session it continues;
// only the responses of this run may be counted for it.
func TestTranscriptUsageSinceSkipsEarlierRuns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	body := `{"type":"assistant","timestamp":"2026-12-01T10:00:00.000Z","message":{"id":"m1","usage":{"input_tokens":10,"output_tokens":100}}}
{"type":"assistant","timestamp":"2026-12-05T15:00:05.000Z","message":{"id":"m2","usage":{"input_tokens":1,"output_tokens":7}}}
{"type":"assistant","message":{"id":"m3","usage":{"input_tokens":2,"output_tokens":3}}}
`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := TranscriptUsage(path)
	if err != nil || all.Output != 110 || all.Messages != 3 {
		t.Fatalf("whole transcript: %+v %v", all, err)
	}
	since := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	run, err := TranscriptUsageSince(path, since)
	if err != nil {
		t.Fatal(err)
	}
	// m1 predates the run; m3 has no timestamp and is kept.
	if run.Output != 10 || run.Input != 3 || run.Messages != 2 {
		t.Fatalf("this run only: %+v", run)
	}
}
