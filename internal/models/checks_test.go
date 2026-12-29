package models

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestProjectChecksNormalize(t *testing.T) {
	got, err := ProjectChecks{Checks: []Check{{Command: " go test "}, {}, {Name: "lint", Command: "make lint"}}, Reviewer: " codex "}.Normalize()
	if err != nil || len(got.Checks) != 2 || got.Checks[0] != (Check{Name: "go test", Command: "go test"}) || got.Reviewer != "codex" {
		t.Errorf("got %+v, %v", got, err)
	}
	for _, bad := range []ProjectChecks{
		{Checks: []Check{{Name: "x"}}},
		{Checks: []Check{{Name: "x", Command: "a"}, {Name: "x", Command: "b"}}},
		{CheckTimeout: -1}, {CheckTimeout: 100000},
	} {
		if _, err := bad.Normalize(); err == nil {
			t.Errorf("%+v was accepted", bad)
		}
	}
}

func TestChecksLeaveOldFilesAlone(t *testing.T) {
	p, _ := yaml.Marshal(Project{})
	task, _ := yaml.Marshal(Task{})
	for _, field := range []string{"checks", "check_timeout", "reviewer", "run_command", "depends_on", "verify_state", "verify_attempts"} {
		if strings.Contains(string(p), field+":") || strings.Contains(string(task), field+":") {
			t.Errorf("an unused %q is written to YAML", field)
		}
	}
}

func TestReopenKeepsTheFailureOfAParkedTask(t *testing.T) {
	parked := &Task{Status: TaskStatusDone, VerifyState: VerifyFailed, VerifyAttempts: 3}
	parked.Reopen()
	if parked.VerifyState != VerifyFixing || parked.VerifyAttempts != 0 {
		t.Errorf("got %q %d", parked.VerifyState, parked.VerifyAttempts)
	}
	passed := &Task{Status: TaskStatusDone, VerifyState: VerifyPassed}
	passed.Reopen()
	if passed.VerifyState != "" {
		t.Errorf("got %q", passed.VerifyState)
	}
}
