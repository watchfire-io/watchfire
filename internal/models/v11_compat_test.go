package models

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// A task file written by v10.3 must load, and saving it back must not add
// a single v11 key — so a downgraded daemon reads exactly what it wrote.
func TestV10TaskFileRoundTripsWithoutNewKeys(t *testing.T) {
	src := `version: 1
task_id: cmpslg43
task_number: 143
title: Add retry to the uploader
prompt: Retry three times with backoff.
acceptance_criteria: Uploads survive one dropped connection.
agent: codex
status: done
success: true
position: 12
agent_sessions: 2
created_at: 2026-05-19T18:00:00Z
started_at: 2026-05-19T18:01:00Z
completed_at: 2026-05-19T18:20:00Z
updated_at: 2026-05-19T18:20:00Z
`
	var task Task
	if err := yaml.Unmarshal([]byte(src), &task); err != nil {
		t.Fatalf("v10 task does not load: %v", err)
	}
	if task.Kind != "" || task.Finish != "" || task.Branch != "" || task.Source != nil || task.FinishState != "" {
		t.Fatalf("v10 task picked up v11 values: %+v", task)
	}
	out, err := yaml.Marshal(&task)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"kind:", "finish:", "source:", "branch:", "worktree_path:", "finish_state:", "finished_with:", "pr_url:", "finish_error:"} {
		if strings.Contains(string(out), key) {
			t.Errorf("re-saved v10 task gained %q:\n%s", key, out)
		}
	}
	if string(out) != src {
		t.Errorf("v10 task changed across a load/save round trip:\n--- got ---\n%s--- want ---\n%s", out, src)
	}
}

func TestV10ProjectFileRoundTripsWithoutNewKeys(t *testing.T) {
	src := `version: 1
project_id: 3f0c9a52-1111-2222-3333-444455556666
name: demo
status: active
color: '#e07040'
default_agent: claude-code
sandbox: auto
auto_merge: true
auto_delete_branch: true
auto_start_tasks: false
notifications:
    muted: false
definition: Build the thing.
created_at: 2026-01-02T03:04:05Z
updated_at: 2026-01-02T03:04:05Z
next_task_number: 144
`
	var p Project
	if err := yaml.Unmarshal([]byte(src), &p); err != nil {
		t.Fatalf("v10 project does not load: %v", err)
	}
	if p.FinishAction != "" || p.WorktreeRoot != "" || p.MaxParallel != 0 {
		t.Fatalf("v10 project picked up v11 values: %+v", p)
	}
	out, err := yaml.Marshal(&p)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"finish_action", "pr_draft", "base_ref", "branch_template", "push_remote", "pr_base_repo", "pr_base_branch", "worktree_root", "setup_command", "max_parallel"} {
		if strings.Contains(string(out), key) {
			t.Errorf("re-saved v10 project gained %q:\n%s", key, out)
		}
	}
	if string(out) != src {
		t.Errorf("v10 project changed across a load/save round trip:\n--- got ---\n%s--- want ---\n%s", out, src)
	}
}

// A v10 project with none of the workflow settings must resolve to the
// legacy completion path for every queue task.
func TestLegacyProjectResolvesToLegacyPath(t *testing.T) {
	p := &Project{AutoMerge: true, AutoDeleteBranch: true}
	task := &Task{TaskNumber: 1, Title: "x"}
	if got := ResolveFinishAction(p, task); got != "" {
		t.Errorf("ResolveFinishAction = %q, want \"\" (legacy)", got)
	}
	if UsesManagedWorkspace(p, task) {
		t.Errorf("a v10 project must not use a managed workspace")
	}
}

func TestResolveFinishActionPrecedence(t *testing.T) {
	proj := &Project{FinishAction: FinishPR}
	if got := ResolveFinishAction(proj, &Task{}); got != FinishPR {
		t.Errorf("project setting: got %q", got)
	}
	if got := ResolveFinishAction(proj, &Task{Finish: FinishKeepBranch}); got != FinishKeepBranch {
		t.Errorf("task override: got %q", got)
	}
	if got := ResolveFinishAction(&Project{}, &Task{Kind: TaskKindSession}); got != FinishAsk {
		t.Errorf("hand-started session default: got %q, want ask", got)
	}
	if got := ResolveFinishAction(proj, &Task{Kind: TaskKindSession}); got != FinishPR {
		t.Errorf("session inherits project setting: got %q", got)
	}
	if got := ResolveFinishAction(nil, nil); got != "" {
		t.Errorf("nil inputs: got %q", got)
	}
}

func TestValidateFinishAction(t *testing.T) {
	for _, a := range FinishActions() {
		if err := ValidateFinishAction(a, false); err != nil {
			t.Errorf("%q rejected: %v", a, err)
		}
	}
	if err := ValidateFinishAction("", true); err != nil {
		t.Errorf("empty rejected with allowEmpty: %v", err)
	}
	for _, bad := range []string{"", FinishDiscard, "yolo"} {
		if err := ValidateFinishAction(bad, false); err == nil {
			t.Errorf("%q accepted as a configurable default", bad)
		}
	}
	// Discard may only ever be chosen explicitly; "ask" is not a choice.
	if err := ValidateExplicitFinishAction(FinishDiscard); err != nil {
		t.Errorf("explicit discard rejected: %v", err)
	}
	for _, bad := range []string{"", FinishAsk, "yolo"} {
		if err := ValidateExplicitFinishAction(bad); err == nil {
			t.Errorf("explicit %q accepted", bad)
		}
	}
}
