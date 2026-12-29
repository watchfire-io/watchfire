package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPasteStaysAPaste(t *testing.T) {
	got := string(pasteBytes("two\rlines", "", t.TempDir(), time.Now()))
	if got != pasteStart+"two\rlines"+pasteEnd {
		t.Fatalf("got %q", got)
	}
	got = string(pasteBytes("a"+pasteEnd+"\rrm -rf", "", t.TempDir(), time.Now()))
	if strings.Count(got, pasteEnd) != 1 || !strings.HasSuffix(got, pasteEnd) {
		t.Fatalf("text can end its own paste: %q", got)
	}
}

func TestDroppedImages(t *testing.T) {
	project, desktop, kept := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "dropped")
	logo := filepath.Join(project, "logo.png")
	shot := filepath.Join(desktop, "Screenshot 2026-12-29 (1).png")
	notes := filepath.Join(desktop, "notes.txt")
	for _, f := range []string{logo, shot, notes} {
		if err := os.WriteFile(f, []byte("pixels"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got := string(pasteBytes(quotePath(shot)+" '"+logo+"' ", project, kept, time.Now()))
	parts := strings.Split(strings.TrimSuffix(got, pasteEnd), pasteEnd)
	if len(parts) != 2 {
		t.Fatalf("want a paste for each image, got %q", got)
	}
	copied := strings.TrimSpace(strings.TrimPrefix(parts[0], pasteStart))
	if !strings.HasPrefix(copied, kept) || strings.ContainsAny(copied, " \\(") {
		t.Errorf("a screenshot should be copied under a plain name, got %q", copied)
	}
	if b, err := os.ReadFile(copied); err != nil || string(b) != "pixels" {
		t.Errorf("copy: %q, %v", b, err)
	}
	if strings.TrimSpace(strings.TrimPrefix(parts[1], pasteStart)) != quotePath(logo) {
		t.Errorf("an image of the project keeps its path, got %q", parts[1])
	}

	for _, text := range []string{notes, "look at " + quotePath(shot), "/nope/a.png", "'" + shot, ""} {
		if images := droppedImages(text); len(images) > 0 {
			t.Errorf("%q taken for images: %q", text, images)
		}
	}
}

func TestKeepImageRemovesOldCopies(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.png")
	if err := os.WriteFile(old, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "a.png")
	if err := os.WriteFile(src, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := keepImage(src, "", dir, time.Now().Add(droppedKeep+time.Hour), 1); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("an old copy is still there")
	}
}
