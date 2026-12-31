package agent

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	npmNodeShim = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\n" +
		"IF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
		"endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n"
	npmExeShim = "@ECHO off\r\nCALL :find_dp0\r\n\"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\bin\\claude.exe\"   %*\r\n"
	oldNpmShim = "@IF EXIST \"%~dp0\\node.exe\" (\r\n  \"%~dp0\\node.exe\"  \"%~dp0\\node_modules\\x\\cli.js\" %*\r\n)\r\n"
)

func TestShimTarget(t *testing.T) {
	for script, want := range map[string]string{
		npmNodeShim:            filepath.Join("d", "node_modules", "@openai", "codex", "bin", "codex.js"),
		npmExeShim:             filepath.Join("d", "node_modules", "@anthropic-ai", "claude-code", "bin", "claude.exe"),
		oldNpmShim:             filepath.Join("d", "node_modules", "x", "cli.js"),
		"@echo off\r\necho hi": "",
	} {
		if got := shimTarget(script, "d"); got != want {
			t.Errorf("shimTarget = %q, want %q", got, want)
		}
	}
}

func TestUnwrapShim(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "claude.cmd"), npmExeShim)
	write(t, filepath.Join(dir, "codex.CMD"), npmNodeShim)
	write(t, filepath.Join(dir, "node.exe"), "")
	write(t, filepath.Join(dir, "mine.bat"), "@echo off\r\n")
	args := []string{"line one\nline two"}

	if path, got, err := unwrapShim(filepath.Join(dir, "claude.cmd"), args); err != nil || filepath.Base(path) != "claude.exe" || len(got) != 1 {
		t.Errorf("exe: %q %q %v", path, got, err)
	}
	if path, got, err := unwrapShim(filepath.Join(dir, "codex.CMD"), args); err != nil || filepath.Base(path) != "node.exe" || len(got) != 2 || got[1] != args[0] {
		t.Errorf("node: %q %q %v", path, got, err)
	}
	if _, _, err := unwrapShim(filepath.Join(dir, "mine.bat"), args); err == nil {
		t.Error("a script of another kind was accepted")
	}
	self, _ := os.Executable()
	if path, got, err := unwrapShim(self, args); err != nil || path != self || len(got) != 1 {
		t.Errorf("program: %q %q %v", path, got, err)
	}
}
