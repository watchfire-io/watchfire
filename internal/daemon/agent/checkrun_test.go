//go:build !windows

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
)

func checkIn(ctx context.Context, t *testing.T, command string, timeout time.Duration) (models.CheckResult, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	proj := &models.Project{Sandbox: "none"}
	out, err := workspaceCommand{
		projectPath: dir, proj: proj, ws: config.Workspace{Path: dir, Branch: "b"}, taskNumber: 7,
		path: "/bin/sh", args: []string{"-c", command}, timeout: timeout,
	}.run(ctx)
	r := models.CheckResult{Status: models.CheckPassed, Output: out}
	if err != nil {
		r.Status = err.Error()
	}
	return r, dir
}

func TestWorkspaceCommandTimeoutKillsChildren(t *testing.T) {
	started := time.Now()
	r, dir := checkIn(context.Background(), t, "echo before; (sleep 2; touch late) & sleep 30", 500*time.Millisecond)
	if r.Status != errCheckTimeout.Error() || r.Output != "before" {
		t.Errorf("got %+v", r)
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("took %s", time.Since(started))
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Stat(filepath.Join(dir, "late")); err == nil {
		t.Error("a child of the check survived its timeout")
	}
}

func TestWorkspaceCommandLeftoverServer(t *testing.T) {
	started := time.Now()
	r, _ := checkIn(context.Background(), t, "sleep 60 & echo ok", time.Minute)
	if r.Status != models.CheckPassed || r.Output != "ok" {
		t.Errorf("got %+v", r)
	}
	if time.Since(started) > 10*time.Second {
		t.Errorf("a leftover background process held the check for %s", time.Since(started))
	}
}

func TestWorkspaceCommandCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	started := time.Now()
	r, _ := checkIn(ctx, t, "sleep 30", time.Minute)
	if r.Status == models.CheckPassed || time.Since(started) > 5*time.Second {
		t.Errorf("got %+v after %s", r, time.Since(started))
	}
}

func TestRunCheckResults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	run := func(command string) models.CheckResult {
		return runCheck(context.Background(), dir, &models.Project{Sandbox: "none"},
			config.Workspace{Path: dir, Branch: "b"}, 7, models.Check{Name: "c", Command: command}, nil)
	}
	if r := run(`echo "$CI $WATCHFIRE_TASK_NUMBER $WATCHFIRE_BRANCH"`); r.Status != models.CheckPassed || r.Output != "1 7 b" {
		t.Errorf("got %+v", r)
	}
	if r := run("echo no >&2; exit 3"); r.Status != models.CheckFailed || r.ExitCode != 3 || r.Output != "no" {
		t.Errorf("got %+v", r)
	}
	r := run("i=0; while [ $i -lt 20000 ]; do echo line-$i-padding; i=$((i+1)); done; exit 1")
	if len(r.Output) > maxCheckOutput+100 || !strings.HasSuffix(r.Output, "line-19999-padding") || !strings.HasPrefix(r.Output, "[earlier output omitted]\nline-") {
		t.Errorf("tail is wrong: %d bytes, starts %q", len(r.Output), r.Output[:60])
	}
}

func TestParseVerdict(t *testing.T) {
	for _, c := range []struct {
		in       string
		pass, ok bool
		body     string
	}{
		{"fine\nVERDICT: PASS\n", true, true, "fine"},
		{"bad\n**VERDICT: FAIL**", false, true, "bad"},
		{"I end with VERDICT: PASS or FAIL", false, false, "I end with VERDICT: PASS or FAIL"},
		{"VERDICT: PASS\nno wait\nVERDICT: FAIL\ntokens used", false, true, "VERDICT: PASS\nno wait"},
	} {
		pass, body, ok := parseVerdict(c.in)
		if pass != c.pass || ok != c.ok || body != c.body {
			t.Errorf("parseVerdict(%q) = %v %q %v", c.in, pass, body, ok)
		}
	}
}
