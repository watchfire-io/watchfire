package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCleanStaleTemps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := EnsureGlobalDir(); err != nil {
		t.Fatal(err)
	}
	dir, _ := GlobalDir()
	old := time.Now().Add(-2 * time.Hour)
	files := map[string]struct {
		mod  time.Time
		kept bool
	}{
		"agents.yaml.123.tmp": {old, false},
		"agents.yaml.456.tmp": {time.Now(), true}, // may be a save in progress
		"settings.yaml":       {old, true},
		"notes.tmp":           {old, true}, // not one of ours
	}
	for name, f := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, f.mod, f.mod); err != nil {
			t.Fatal(err)
		}
	}
	CleanStaleTemps()
	for name, f := range files {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != f.kept {
			t.Errorf("%s: exists = %v, want %v", name, err == nil, f.kept)
		}
	}
}
