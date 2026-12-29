//go:build !windows

package server

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "github.com/watchfire-io/watchfire/proto"
)

// The agent's first run leaves a second file behind.
const leavesPrecious = `[ -f "$log.once" ] || { touch "$log.once"; echo p > precious.txt; }`

// "Ask for changes" continues on the task's branch; it used to delete it.
func TestE2EAskForChangesKeepsTheWork(t *testing.T) {
	t.Setenv("FAKE_AGENT_TASK_SECONDS", "0")
	rework := func(e *e2e, id string, n int32) error {
		_, err := e.review.RequestChanges(e.ctx(), &pb.RequestChangesRequest{ProjectId: id, TaskNumber: n, Message: "tweak it"})
		return err
	}
	kept := func(e *e2e, dir string) {
		if f := e.git(dir, "ls-tree", "--name-only", "watchfire/0001"); !strings.Contains(f, "precious") {
			t.Errorf("the first run's work is gone from the branch: %q", f)
		}
	}
	autoMerge := func(e *e2e, id string, on bool) {
		if _, err := e.projects.UpdateProject(e.ctx(), &pb.UpdateProjectRequest{ProjectId: id, AutoMerge: &on}); err != nil {
			t.Fatal(err)
		}
	}
	setup := func(t *testing.T) (*e2e, string, string, int32) {
		e := newE2E(t)
		id, dir := e.project("p", nil, false)
		autoMerge(e, id, false)
		n := e.readyTask(id, "one")
		e.script(".hook", leavesPrecious)
		return e, id, dir, n
	}

	t.Run("without auto-merge", func(t *testing.T) {
		e, id, dir, n := setup(t)
		e.runTask(id, n)
		kept(e, dir)
		if err := rework(e, id, n); err != nil {
			t.Fatal(err)
		}
		e.runTask(id, n)
		kept(e, dir)
	})

	t.Run("parked, then kept as a branch", func(t *testing.T) {
		e, id, dir, n := setup(t)
		autoMerge(e, id, true) // checks only run for work that will land
		e.checks(id, check("false"))
		e.startMode(id, "task", n)
		e.waitFor("parked", 30*time.Second, func() bool { return e.task(id, n).VerifyState == "failed" && len(e.running(id)) == 0 })
		if _, err := e.sessions.FinishSession(e.ctx(), &pb.FinishSessionRequest{ProjectId: id, TaskNumber: n, Action: "keep_branch"}); err != nil {
			t.Fatal(err)
		}
		if err := rework(e, id, n); err != nil {
			t.Fatal(err)
		}
		e.checks(id, check("true"))
		autoMerge(e, id, false)
		e.runTask(id, n)
		kept(e, dir)
	})

	t.Run("only on GitHub", func(t *testing.T) {
		e, id, dir, n := setup(t)
		bare := filepath.Join(e.home, "r.git")
		e.git(dir, "init", "-q", "--bare", bare)
		e.git(dir, "remote", "add", "origin", bare)
		e.runTask(id, n)
		e.git(dir, "push", "-q", "origin", "watchfire/0001")
		e.git(dir, "branch", "-D", "watchfire/0001")
		if err := rework(e, id, n); err == nil || !strings.Contains(err.Error(), "pull request") {
			t.Errorf("rework = %v, want a refusal", err)
		}
	})
}
