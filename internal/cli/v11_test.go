package cli

import (
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

func TestCheckAPILevel(t *testing.T) {
	if err := checkAPILevel(11, "11.0.0", 11); err != nil {
		t.Errorf("current daemon rejected: %v", err)
	}
	if err := checkAPILevel(12, "12.0.0", 11); err != nil {
		t.Errorf("newer daemon rejected: %v", err)
	}
	// A pre-v11 daemon reports neither field.
	err := checkAPILevel(0, "", 11)
	if err == nil {
		t.Fatal("old daemon accepted")
	}
	if !strings.Contains(err.Error(), "watchfire daemon stop") {
		t.Errorf("error does not say how to fix it: %v", err)
	}
	if err := checkAPILevel(10, "10.3.0", 11); err == nil || !strings.Contains(err.Error(), "10.3.0") {
		t.Errorf("error does not name the daemon version: %v", err)
	}
}

func sessionFixture() []*pb.Session {
	return []*pb.Session{
		{SessionId: "", ProjectId: "p", IsRunning: true, State: "running", Slot: 1, Mode: "chat", Title: "Chat", Agent: "claude-code"},
		{SessionId: "abc12345", ProjectId: "p", IsRunning: true, State: "needs_input", Slot: 2, TaskNumber: 7, Title: "Fix login", Kind: "session", Branch: "watchfire/0007-fix-login", Agent: "codex", Issue: &pb.AgentIssue{IssueType: "input_required"}},
		{SessionId: "zzz99999", ProjectId: "p", IsRunning: true, State: "running", Slot: 3, TaskNumber: 2, Title: "Queue task", Mode: "start-all"},
		{ProjectId: "p", State: "ready_to_finish", TaskNumber: 5, Title: "Old work", FinishError: "could not open PR", Branch: "watchfire/0005-old-work"},
	}
}

func TestResolveSession(t *testing.T) {
	ss := sessionFixture()
	cases := []struct {
		ref         string
		wantRunning bool
		wantTask    int32
		wantID      string
		wantErr     bool
	}{
		{"abc12345", true, 7, "abc12345", false}, // by session id
		{"3", true, 2, "zzz99999", false},        // by slot
		{"7", true, 7, "abc12345", false},        // by task number
		{"#7", true, 7, "abc12345", false},
		{"5", false, 5, "", false}, // waiting work, by task number
		{"5", true, 0, "", true},   // …but it is not running
		{"1", true, 0, "", false},  // slot 1 = the main agent
		{"99", false, 0, "", true},
		{"nope", true, 0, "", true},
	}
	for _, c := range cases {
		got, err := resolveSession(ss, c.ref, c.wantRunning)
		if c.wantErr {
			if err == nil {
				t.Errorf("resolveSession(%q, running=%v) = %+v, want error", c.ref, c.wantRunning, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("resolveSession(%q): %v", c.ref, err)
			continue
		}
		if got.TaskNumber != c.wantTask || got.SessionId != c.wantID {
			t.Errorf("resolveSession(%q) = task %d id %q, want task %d id %q", c.ref, got.TaskNumber, got.SessionId, c.wantTask, c.wantID)
		}
	}

	// "2" is slot 2 (task 7) and also task number 2 (slot 3): the slot wins.
	got, err := resolveSession(ss, "2", true)
	if err != nil || got.SessionId != "abc12345" {
		t.Errorf("ambiguous ref resolved to %+v (err %v), want the session in slot 2", got, err)
	}
}

func TestFormatSessionRows(t *testing.T) {
	rows := formatSessionRows(sessionFixture(), false)
	if len(rows) != 5 {
		t.Fatalf("got %d rows", len(rows))
	}
	joined := strings.Join(rows, "\n")
	for _, want := range []string{
		"SLOT", "needs you", "ready to finish", "#0007", "input_required",
		"main agent, chat", "last attempt: could not open PR", "watchfire/0007-fix-login",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("table missing %q:\n%s", want, joined)
		}
	}
	// Waiting work has no slot.
	if !strings.HasPrefix(rows[4], "-  ") {
		t.Errorf("waiting row should show '-' for the slot: %q", rows[4])
	}
	if withProject := formatSessionRows(sessionFixture(), true); !strings.HasPrefix(withProject[0], "PROJECT") {
		t.Errorf("--all header = %q", withProject[0])
	}
}

func resetFinishFlags() {
	sessionFinishPR, sessionFinishPush, sessionFinishMerge = false, false, false
	sessionFinishKeepBranch, sessionFinishKeepWorktree, sessionFinishDiscard = false, false, false
	sessionAction = ""
}

func TestChosenFinishAction(t *testing.T) {
	t.Cleanup(resetFinishFlags)

	resetFinishFlags()
	if _, err := chosenFinishAction(); err == nil {
		t.Errorf("no flag accepted")
	}

	resetFinishFlags()
	sessionFinishPR = true
	if got, err := chosenFinishAction(); err != nil || got != models.FinishPR {
		t.Errorf("--pr → %q, %v", got, err)
	}

	resetFinishFlags()
	sessionFinishPR, sessionFinishMerge = true, true
	if _, err := chosenFinishAction(); err == nil {
		t.Errorf("two flags accepted")
	}

	resetFinishFlags()
	sessionAction = "keep-branch" // dashes are accepted on the command line
	if got, err := chosenFinishAction(); err != nil || got != models.FinishKeepBranch {
		t.Errorf("--action keep-branch → %q, %v", got, err)
	}

	resetFinishFlags()
	sessionAction = "ask"
	if _, err := chosenFinishAction(); err == nil {
		t.Errorf(`"ask" accepted as a finish choice`)
	}

	resetFinishFlags()
	sessionFinishDiscard = true
	if got, err := chosenFinishAction(); err != nil || got != models.FinishDiscard {
		t.Errorf("--discard → %q, %v", got, err)
	}
}

func TestFinishSummary(t *testing.T) {
	task := &pb.Task{TaskNumber: 7, Branch: "fix/7-x", WorktreePath: "/wt/7", PrUrl: "https://github.com/a/b/pull/3"}
	if s := finishSummary(task, models.FinishPR); !strings.Contains(s, "https://github.com/a/b/pull/3") {
		t.Errorf("PR summary = %q", s)
	}
	if s := finishSummary(&pb.Task{TaskNumber: 7, FinishError: "no changes to publish"}, models.FinishPR); !strings.Contains(s, "no changes") {
		t.Errorf("empty-PR summary = %q", s)
	}
	if s := finishSummary(task, models.FinishKeepBranch); !strings.Contains(s, "fix/7-x") {
		t.Errorf("keep-branch summary = %q", s)
	}
	if s := finishSummary(task, models.FinishKeepWorktree); !strings.Contains(s, "/wt/7") {
		t.Errorf("keep-worktree summary = %q", s)
	}
}

func TestParseIssueNumbers(t *testing.T) {
	got, err := parseIssueNumbers([]string{"412", "#415", "https://github.com/elastic/kibana/issues/9001"})
	if err != nil || !reflect.DeepEqual(got, []int32{412, 415, 9001}) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, bad := range []string{"abc", "0", "-3", "https://github.com/a/b/pull/7"} {
		if _, err := parseIssueNumbers([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestParseIssueSelection(t *testing.T) {
	offered := []int32{10, 12, 15, 20}
	cases := []struct {
		in      string
		want    []int32
		wantErr bool
	}{
		{"", nil, false},
		{"none", nil, false},
		{"all", offered, false},
		{"12", []int32{12}, false},
		{"#12, 20", []int32{12, 20}, false},
		{"20 10 20", []int32{10, 20}, false}, // deduped and sorted
		{"11-16", []int32{12, 15}, false},    // a range picks what was offered inside it
		{"10-12,20", []int32{10, 12, 20}, false},
		{"13", nil, true}, // not offered
		{"x", nil, true},
		{"20-10", nil, true},
	}
	for _, c := range cases {
		got, err := parseIssueSelection(c.in, offered)
		if c.wantErr {
			if err == nil {
				t.Errorf("parseIssueSelection(%q) = %v, want error", c.in, got)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseIssueSelection(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
}

func TestIssueListHelpers(t *testing.T) {
	issues := []*pb.GitHubIssue{
		{Number: 1, Title: "One", Labels: []string{"bug"}},
		{Number: 2, Title: "Two", ImportedTaskNumber: 14},
	}
	if got := importableNumbers(issues); !reflect.DeepEqual(got, []int32{1}) {
		t.Errorf("importable = %v", got)
	}
	rows := strings.Join(formatIssueRows(issues), "\n")
	if !strings.Contains(rows, "[bug]") || !strings.Contains(rows, "already task #0014") {
		t.Errorf("rows:\n%s", rows)
	}
	if joinIssueNumbers([]int32{1, 2}) != "#1, #2" {
		t.Errorf("joinIssueNumbers")
	}
}

// Only flags the user passed are applied — a flag left out must never
// clear an existing setting.
func TestWorkflowFlagsApplyOnlyWhatWasPassed(t *testing.T) {
	var wfFlags workflowFlags
	cmd := &cobra.Command{Use: "x"}
	wfFlags.register(cmd)
	if err := cmd.ParseFlags([]string{"--finish", "pr", "--max-parallel", "3"}); err != nil {
		t.Fatal(err)
	}
	wf := project.Workflow{BaseRef: "upstream/main", PushRemote: "fork", FinishAction: models.FinishMerge}
	if !wfFlags.apply(cmd, &wf) {
		t.Fatal("apply reported no change")
	}
	want := project.Workflow{BaseRef: "upstream/main", PushRemote: "fork", FinishAction: models.FinishPR, MaxParallel: 3}
	if wf != want {
		t.Errorf("workflow = %+v, want %+v", wf, want)
	}

	// An explicitly empty value clears just that one setting.
	var wfFlags2 workflowFlags
	cmd2 := &cobra.Command{Use: "x"}
	wfFlags2.register(cmd2)
	if err := cmd2.ParseFlags([]string{"--push-remote", ""}); err != nil {
		t.Fatal(err)
	}
	wfFlags2.apply(cmd2, &wf)
	if wf.PushRemote != "" || wf.BaseRef != "upstream/main" {
		t.Errorf("after clearing push remote: %+v", wf)
	}

	var wfFlags3 workflowFlags
	cmd3 := &cobra.Command{Use: "x"}
	wfFlags3.register(cmd3)
	_ = cmd3.ParseFlags(nil)
	if wfFlags3.apply(cmd3, &wf) {
		t.Errorf("no flags passed but apply reported a change")
	}
}

func TestDescribeWorkflow(t *testing.T) {
	legacy := strings.Join(describeWorkflow(&models.Project{AutoMerge: true, AutoDeleteBranch: true}), "\n")
	for _, want := range []string{"legacy — merge locally", "watchfire/{number}", "origin", ".watchfire/worktrees", "current HEAD"} {
		if !strings.Contains(legacy, want) {
			t.Errorf("legacy description missing %q:\n%s", want, legacy)
		}
	}
	work := strings.Join(describeWorkflow(&models.Project{
		FinishAction: models.FinishPR, PRDraft: true, BaseRef: "upstream/main", PushRemote: "fork",
		PRBaseRepo: "elastic/kibana", PRBaseBranch: "main", WorktreeRoot: "~/.watchfire/worktrees",
		SetupCommand: "yarn kbn bootstrap", MaxParallel: 3,
	}), "\n")
	for _, want := range []string{"pr (draft)", "upstream/main", "fork", "elastic/kibana @ main", "~/.watchfire/worktrees", "yarn kbn bootstrap", "watchfire/{number}-{slug}", "3"} {
		if !strings.Contains(work, want) {
			t.Errorf("work-repo description missing %q:\n%s", want, work)
		}
	}
}

func TestTaskAnnotations(t *testing.T) {
	if got := taskAnnotations(&models.Task{TaskNumber: 1, Title: "plain", Status: models.TaskStatusReady}); got != "" {
		t.Errorf("a v10 task got annotations: %q", got)
	}
	cases := map[string]*models.Task{
		"issue #412":   {Source: &models.TaskSource{Number: 412}},
		"needs finish": {FinishState: models.FinishStatePending},
		"HTTP 422":     {FinishState: models.FinishStatePending, FinishError: "HTTP 422"},
		"pull/9":       {FinishState: models.FinishStateFinished, FinishedWith: models.FinishPR, PRURL: "https://github.com/a/b/pull/9"},
		"keep branch":  {FinishState: models.FinishStateFinished, FinishedWith: models.FinishKeepBranch},
		"session list": {Kind: models.TaskKindSession, Status: models.TaskStatusReady},
	}
	for want, task := range cases {
		if got := taskAnnotations(task); !strings.Contains(got, want) {
			t.Errorf("annotations for %+v = %q, want it to contain %q", task, got, want)
		}
	}
	// A locally merged task reads as it always did.
	merged := &models.Task{Status: models.TaskStatusDone, FinishState: models.FinishStateFinished, FinishedWith: models.FinishMerge}
	if got := taskAnnotations(merged); got != "" {
		t.Errorf("merged task annotations = %q, want none", got)
	}
}

func TestFormatPRRowsPutsAttentionFirst(t *testing.T) {
	rows := formatPRRows([]*pb.Task{
		{TaskNumber: 1, Title: "Merged one", PrUrl: "https://github.com/a/b/pull/1", PrNumber: 1, PrState: "merged"},
		{TaskNumber: 2, Title: "Quiet one", PrUrl: "https://github.com/a/b/pull/2", PrNumber: 2, PrState: "open", PrChecks: "passing", PrReview: "approved"},
		{TaskNumber: 3, Title: "Broken one", PrUrl: "https://github.com/a/b/pull/3", PrNumber: 3, PrState: "open", PrChecks: "failing", PrReview: "changes_requested", PrNeedsAttention: true},
	})
	if len(rows) != 7 {
		t.Fatalf("got %d rows", len(rows))
	}
	if !strings.Contains(rows[1], "Broken one") || !strings.Contains(rows[1], "failing") || !strings.Contains(rows[1], "changes requested") {
		t.Errorf("the PR needing attention should be first: %q", rows[1])
	}
	if !strings.Contains(rows[3], "Quiet one") || !strings.Contains(rows[5], "Merged one") {
		t.Errorf("order wrong:\n%s", strings.Join(rows, "\n"))
	}
	if !strings.Contains(rows[2], "https://github.com/a/b/pull/3") {
		t.Errorf("URL line missing: %q", rows[2])
	}
}

func TestPRStatusWords(t *testing.T) {
	cases := map[string]*models.Task{
		"": {PRURL: "https://x/a/b/pull/1"},
		"open, checks failing, changes requested": {PRURL: "u", PRState: "open", PRChecks: "failing", PRReview: "changes_requested"},
		"draft, checks pending":                   {PRURL: "u", PRState: "draft", PRChecks: "pending"},
		"merged":                                  {PRURL: "u", PRState: "merged", PRChecks: "failing"}, // stale check info is not shown once merged
	}
	for want, task := range cases {
		if got := prStatusWords(task); got != want {
			t.Errorf("prStatusWords(%+v) = %q, want %q", task, got, want)
		}
	}
}
