package metrics

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTranscriptUsageCountsEachMessageOnce(t *testing.T) {
	// One response is written as two lines (two content blocks) repeating
	// the same usage; it must count once. The second response has its own.
	body := `{"type":"user","message":{"role":"user","content":"hi"}}
{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":2,"cache_creation_input_tokens":100,"cache_read_input_tokens":50,"output_tokens":5}}}
{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":2,"cache_creation_input_tokens":100,"cache_read_input_tokens":50,"output_tokens":30}}}
not json
{"type":"assistant","message":{"id":"m2","usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":150,"output_tokens":10}}}
`
	path := filepath.Join(t.TempDir(), "s.jsonl")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	u, err := TranscriptUsage(path)
	if err != nil {
		t.Fatal(err)
	}
	if u.Messages != 2 || u.Input != 5 || u.Output != 40 || u.CacheWrite != 100 || u.CacheRead != 200 {
		t.Fatalf("usage = %+v", u)
	}
	if u.Total() != 345 {
		t.Fatalf("total = %d, want 345", u.Total())
	}
}

func TestTranscriptUsageMissingFile(t *testing.T) {
	u, err := TranscriptUsage(filepath.Join(t.TempDir(), "nope.jsonl"))
	if err != nil || u.Messages != 0 || u.Total() != 0 {
		t.Fatalf("usage = %+v, err = %v", u, err)
	}
}
