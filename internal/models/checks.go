package models

import (
	"fmt"
	"strings"
	"time"
)

// Check is one command that must succeed before work is merged (v12).
type Check struct {
	Name    string `yaml:"name"`
	Command string `yaml:"command"`
}

// ProjectChecks is what a project requires of finished work. It is stored
// inline in project.yaml; the zero value means "nothing", and such a project
// behaves exactly as it did in v11.
type ProjectChecks struct {
	Checks       []Check `yaml:"checks,omitempty"`
	CheckTimeout int     `yaml:"check_timeout,omitempty"` // Minutes one check may take; 0 = DefaultCheckTimeout
	Reviewer     string  `yaml:"reviewer,omitempty"`      // Agent that reviews the diff before it lands; empty = no review
	RunCommand   string  `yaml:"run_command,omitempty"`   // Starts the app, for trying a task's work out
}

// DefaultCheckTimeout is how long one check may take when check_timeout is unset.
const DefaultCheckTimeout = 15 * time.Minute

// Timeout returns how long one check may take.
func (c ProjectChecks) Timeout() time.Duration {
	if c.CheckTimeout > 0 {
		return time.Duration(c.CheckTimeout) * time.Minute
	}
	return DefaultCheckTimeout
}

// Required reports whether finished work has anything to pass.
func (c ProjectChecks) Required() bool {
	return len(c.Checks) > 0 || c.Reviewer != ""
}

// Equal reports whether two configurations are the same.
func (c ProjectChecks) Equal(o ProjectChecks) bool {
	if len(c.Checks) != len(o.Checks) || c.CheckTimeout != o.CheckTimeout || c.Reviewer != o.Reviewer || c.RunCommand != o.RunCommand {
		return false
	}
	for i := range c.Checks {
		if c.Checks[i] != o.Checks[i] {
			return false
		}
	}
	return true
}

// maxCheckTimeout is one day, in minutes.
const maxCheckTimeout = 24 * 60

// Normalize trims the configuration, names unnamed checks after their
// command, and rejects what cannot work.
func (c ProjectChecks) Normalize() (ProjectChecks, error) {
	out := ProjectChecks{
		CheckTimeout: c.CheckTimeout,
		Reviewer:     strings.TrimSpace(c.Reviewer),
		RunCommand:   strings.TrimSpace(c.RunCommand),
	}
	if c.CheckTimeout < 0 || c.CheckTimeout > maxCheckTimeout {
		return out, fmt.Errorf("check timeout must be between 0 and %d minutes", maxCheckTimeout)
	}
	seen := map[string]bool{}
	for _, ch := range c.Checks {
		ch.Name, ch.Command = strings.TrimSpace(ch.Name), strings.TrimSpace(ch.Command)
		if ch.Command == "" {
			if ch.Name == "" {
				continue // an empty row in a form
			}
			return out, fmt.Errorf("check %q has no command", ch.Name)
		}
		if ch.Name == "" {
			ch.Name = ch.Command
		}
		if seen[ch.Name] {
			return out, fmt.Errorf("two checks are named %q", ch.Name)
		}
		seen[ch.Name] = true
		out.Checks = append(out.Checks, ch)
	}
	return out, nil
}

// Task.VerifyState values.
const (
	VerifyChecking   = "checking"   // Checks are running, or waiting their turn
	VerifyFixing     = "fixing"     // They failed; an agent is, or will be, working on it
	VerifyPassed     = "passed"     // The work passed and was handed to the finish step
	VerifyFailed     = "failed"     // Parked: waits for the user
	VerifyOverridden = "overridden" // Parked, then finished anyway by the user
)

// Check outcomes.
const (
	CheckRunning  = "running"
	CheckPassed   = "passed"
	CheckFailed   = "failed"
	CheckTimedOut = "timed_out"
)

// CheckResult is the outcome of one check.
type CheckResult struct {
	Name       string `yaml:"name"`
	Command    string `yaml:"command"`
	Status     string `yaml:"status"`
	ExitCode   int    `yaml:"exit_code,omitempty"`
	DurationMs int64  `yaml:"duration_ms,omitempty"`
	Output     string `yaml:"output,omitempty"` // Tail of the combined output
}

// ReviewResult is the reviewing agent's verdict.
type ReviewResult struct {
	Agent      string `yaml:"agent"`
	Status     string `yaml:"status"` // running | passed | failed | "" when Error is set
	Text       string `yaml:"text,omitempty"`
	Error      string `yaml:"error,omitempty"` // Why there was no verdict; the work was not held back for it
	DurationMs int64  `yaml:"duration_ms,omitempty"`
}

// VerifyResult is the latest verification of a task, stored next to it as
// `<n>.checks.yaml`.
type VerifyResult struct {
	Version    int           `yaml:"version"`
	TaskNumber int           `yaml:"task_number"`
	Status     string        `yaml:"status"`                // running | passed | failed
	Attempt    int           `yaml:"attempt"`               // 1 = first verification; +1 per fix
	BaseCommit string        `yaml:"base_commit,omitempty"` // What the work was tested on top of
	Commit     string        `yaml:"commit,omitempty"`      // The tested commit
	StartedAt  time.Time     `yaml:"started_at"`
	FinishedAt *time.Time    `yaml:"finished_at,omitempty"`
	Conflicts  []string      `yaml:"conflicts,omitempty"` // Files that conflict with the target branch
	Checks     []CheckResult `yaml:"checks,omitempty"`
	Review     *ReviewResult `yaml:"review,omitempty"`

	// The command that is running, for a daemon that finds it orphaned.
	PID          int    `yaml:"pid,omitempty"`
	ProcessStart string `yaml:"process_start,omitempty"`
}

// Summary says in one line why verification failed, or "" when it did not.
func (r *VerifyResult) Summary() string {
	if r == nil || r.Status != CheckFailed {
		return ""
	}
	if len(r.Conflicts) > 0 {
		return "conflicts with the target branch: " + strings.Join(r.Conflicts, ", ")
	}
	var failed []string
	for _, c := range r.Checks {
		switch c.Status {
		case CheckFailed:
			failed = append(failed, c.Name)
		case CheckTimedOut:
			failed = append(failed, c.Name+" (timed out)")
		}
	}
	if len(failed) > 0 {
		return "checks failed: " + strings.Join(failed, ", ")
	}
	if r.Review != nil && r.Review.Status == CheckFailed {
		return "the reviewer (" + r.Review.Agent + ") asked for changes"
	}
	return "verification failed"
}
