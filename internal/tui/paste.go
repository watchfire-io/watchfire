package tui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"google.golang.org/grpc"

	"github.com/watchfire-io/watchfire/internal/config"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
	// droppedKeep is how long a copied image is kept.
	droppedKeep = 7 * 24 * time.Hour
)

var (
	imageFileRe  = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|bmp|tiff?|heic)$`)
	unsafeNameRe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
)

// pasteCmd hands a paste to the agent as a paste. Bubble Tea takes the marks
// around it off; without them the agent sees fast typing, and does not
// recognise an image dropped on the terminal, which arrives as its path.
func pasteCmd(conn *grpc.ClientConn, projectID, sessionID, projectDir, text string) tea.Cmd {
	return func() tea.Msg {
		dir := ""
		if global, err := config.GlobalDir(); err == nil {
			dir = filepath.Join(global, "dropped")
		}
		data := pasteBytes(text, projectDir, dir, time.Now())
		return sendInputCmd(conn, projectID, sessionID, data)()
	}
}

// pasteBytes returns what to write for a pasted text. Dropped images become a
// paste each, of a path the agent can read.
func pasteBytes(text, projectDir, dir string, now time.Time) []byte {
	var out strings.Builder
	if images := droppedImages(text); len(images) > 0 {
		for i, path := range images {
			if kept, err := keepImage(path, projectDir, dir, now, i+1); err == nil {
				path = kept
			}
			out.WriteString(pasteStart + quotePath(path) + " " + pasteEnd)
		}
		return []byte(out.String())
	}
	// An end mark in the text itself would let the rest of it act as typing.
	return []byte(pasteStart + strings.ReplaceAll(text, pasteEnd, "") + pasteEnd)
}

// droppedImages returns the paths if the text is nothing but image files, as
// a terminal writes them: separated by spaces, escaped or quoted.
func droppedImages(text string) []string {
	words := splitWords(strings.TrimSpace(text))
	for _, w := range words {
		if !filepath.IsAbs(w) || !imageFileRe.MatchString(w) {
			return nil
		}
		if info, err := os.Stat(w); err != nil || !info.Mode().IsRegular() {
			return nil
		}
	}
	return words
}

// splitWords splits as a shell does; nil if a quote is left open.
func splitWords(s string) []string {
	var words []string
	var word strings.Builder
	var quote rune
	inWord, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'' && runtime.GOOS != "windows":
			escaped, inWord = true, true
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 || escaped {
		return nil
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

func quotePath(path string) string {
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(path, " \t") {
			return `"` + path + `"`
		}
		return path
	}
	var out strings.Builder
	for _, r := range path {
		if r < 0x80 && !strings.ContainsRune("_@%+=:,./-", r) &&
			(r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z') {
			out.WriteByte('\\')
		}
		out.WriteRune(r)
	}
	return out.String()
}

// keepImage copies an image from outside the project to where every agent can
// read it: a sandboxed one cannot read the Desktop, where screenshots land.
// The app does the same (gui/src/main/dropped-files.ts).
func keepImage(path, projectDir, dir string, now time.Time, n int) (string, error) {
	if projectDir != "" {
		root, err1 := filepath.EvalSymlinks(projectDir)
		file, err2 := filepath.EvalSymlinks(path)
		if err1 == nil && err2 == nil && strings.HasPrefix(file, root+string(filepath.Separator)) {
			return path, nil
		}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > droppedKeep {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	src, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	ext := filepath.Ext(path)
	stem := strings.Trim(unsafeNameRe.ReplaceAllString(strings.TrimSuffix(filepath.Base(path), ext), "-"), "-.")
	if stem == "" {
		stem = "file"
	}
	if len(stem) > 60 {
		stem = stem[:60]
	}
	target := filepath.Join(dir, fmt.Sprintf("%d-%d-%s%s", now.UnixMilli(), n, stem, ext))
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		return "", err
	}
	return target, dst.Close()
}
