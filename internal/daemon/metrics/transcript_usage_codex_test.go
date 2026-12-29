package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/models"
)

func TestCodexTranscriptUsage(t *testing.T) {
	line := func(at, totals string) string {
		return `{"timestamp":"2026-12-29T` + at + `Z","type":"event_msg","payload":{"type":"token_count","info":` + totals + `}}` + "\n"
	}
	first := `{"total_token_usage":{"input_tokens":100,"cached_input_tokens":40,"output_tokens":7}}`
	second := `{"total_token_usage":{"input_tokens":250,"cached_input_tokens":90,"output_tokens":20}}`
	path := filepath.Join(t.TempDir(), "r.jsonl")
	// The same totals are repeated when only the limits changed.
	data := line("13:00:00", `null`) + line("13:00:01", first) + line("13:00:02", first) + line("14:00:01", second)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	all, err := TranscriptUsage(path)
	if want := (models.LogUsage{Input: 160, Output: 20, CacheRead: 90, Messages: 2}); err != nil || all != want {
		t.Errorf("all = %+v, %v; want %+v", all, err, want)
	}
	resumed, err := TranscriptUsageSince(path, time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC))
	if want := (models.LogUsage{Input: 100, Output: 13, CacheRead: 50, Messages: 1}); err != nil || resumed != want {
		t.Errorf("resumed = %+v, %v; want %+v", resumed, err, want)
	}
}
