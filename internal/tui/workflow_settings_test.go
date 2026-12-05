package tui

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	pb "github.com/watchfire-io/watchfire/proto"
)

func fullWorkflow() *pb.ProjectWorkflow {
	return &pb.ProjectWorkflow{
		FinishAction:   "pr",
		PrDraft:        true,
		BaseRef:        "upstream/main",
		BranchTemplate: "fix/{issue}-{slug}",
		PushRemote:     "fork",
		PrBaseRepo:     "acme/widgets",
		PrBaseBranch:   "develop",
		WorktreeRoot:   "/tmp/wt",
		SetupCommand:   "make deps",
		MaxParallel:    3,
	}
}

func workflowForm(w *pb.ProjectWorkflow) *SettingsForm {
	p := minimalProject()
	p.Workflow = w
	f := NewSettingsForm()
	f.SetSize(120, 40)
	f.SetWorkflowEnabled(true)
	f.LoadFromProject(p)
	return f
}

// editRow drives a text row through StartEdit / FinishEdit.
func editRow(t *testing.T, f *SettingsForm, key, value string) EditOutcome {
	t.Helper()
	focusRow(t, f, key)
	if !f.StartEdit() {
		t.Fatalf("row %q is not editable", key)
	}
	f.InputModel().SetValue(value)
	return f.FinishEdit()
}

func TestWorkflowSectionHiddenUntilEnabled(t *testing.T) {
	f := NewSettingsForm()
	f.LoadFromProject(minimalProject())

	if len(f.sections()) != len(settingsSections) {
		t.Fatalf("the sidebar must be the v10 one until workflow is enabled")
	}
	for _, r := range f.rows {
		if r.Section == sectionWorkflow || r.Kind == rowKindWorkflow {
			t.Fatalf("workflow row %q present although the section is disabled", r.Key)
		}
	}
	if strings.Contains(f.View(), "Workflow") {
		t.Fatalf("the Workflow section must not render when disabled")
	}

	f.SetWorkflowEnabled(true)
	secs := f.sections()
	if len(secs) != len(settingsSections)+1 {
		t.Fatalf("enabling should add exactly one section")
	}
	for i, def := range secs {
		if def.ID == sectionAutomation {
			if secs[i+1].ID != sectionWorkflow {
				t.Fatalf("Workflow should follow Automation in the sidebar")
			}
		}
	}
	want := []string{
		workflowKeyFinishAction, workflowKeyPRDraft, workflowKeyBaseRef, workflowKeyBranchTemplate,
		workflowKeyPushRemote, workflowKeyPRBaseRepo, workflowKeyPRBaseBranch, workflowKeyWorktreeRoot,
		workflowKeySetupCommand, workflowKeyMaxParallel,
	}
	rows := f.rowsInSection(sectionWorkflow)
	if len(rows) != len(want) {
		t.Fatalf("expected %d workflow rows, got %d", len(want), len(rows))
	}
	for i, idx := range rows {
		if f.rows[idx].Key != want[i] {
			t.Errorf("workflow row %d = %q, want %q", i, f.rows[idx].Key, want[i])
		}
	}

	// Navigating the sidebar reaches the new section.
	f.MoveDown() // Automation
	f.MoveDown() // Workflow
	if f.ActiveSection() != sectionWorkflow {
		t.Fatalf("sidebar should reach Workflow, on section %d", f.ActiveSection())
	}
	if !strings.Contains(f.View(), "Finish action") {
		t.Fatalf("Workflow rows should render when the section is focused")
	}

	// Taking the section away while it is focused falls back to General.
	f.SetWorkflowEnabled(false)
	if f.ActiveSection() != sectionGeneral || f.sidebarCursor != 0 {
		t.Fatalf("focus should fall back to General; section=%d cursor=%d", f.ActiveSection(), f.sidebarCursor)
	}
}

func TestWorkflowFinishActionCycle(t *testing.T) {
	f := workflowForm(nil)
	row := findRow(f, workflowKeyFinishAction)
	if row == nil {
		t.Fatalf("finish action row missing")
	}
	wantValues := []string{"", "ask", "pr", "push", "merge", "keep_branch", "keep_worktree"}
	if len(row.CycleOptions) != len(wantValues) {
		t.Fatalf("expected %d finish options, got %d", len(wantValues), len(row.CycleOptions))
	}
	for i, v := range wantValues {
		if row.CycleOptions[i].Value != v {
			t.Errorf("option %d = %q, want %q", i, row.CycleOptions[i].Value, v)
		}
	}
	if row.CycleOptions[0].Display != "Legacy (auto-merge settings)" || row.CycleIndex != 0 {
		t.Fatalf("an unconfigured project should show the Legacy option")
	}

	focusRow(t, f, workflowKeyFinishAction)
	changed, _, val, kind := f.Toggle()
	if !changed || val != "ask" || kind != rowKindWorkflow {
		t.Fatalf("cycling should move to ask with the workflow kind; got %v %v %v", changed, val, kind)
	}
	// A legacy project gains a block that sets the finish action and
	// nothing else.
	if got := f.CurrentWorkflowConfig(); !proto.Equal(got, &pb.ProjectWorkflow{FinishAction: "ask"}) {
		t.Fatalf("block = %v", got)
	}
}

// The daemon REPLACES the whole workflow block on update, so whatever
// single row changes, the request must carry every other field intact.
func TestWorkflowSaveAlwaysSendsTheFullBlock(t *testing.T) {
	// Untouched form: the block round-trips exactly.
	f := workflowForm(fullWorkflow())
	if got := f.CurrentWorkflowConfig(); !proto.Equal(got, fullWorkflow()) {
		t.Fatalf("round trip changed the block:\n got %v\nwant %v", got, fullWorkflow())
	}

	// Toggle one boolean.
	focusRow(t, f, workflowKeyPRDraft)
	if changed, _, _, kind := f.Toggle(); !changed || kind != rowKindWorkflow {
		t.Fatalf("PR-as-draft toggle did not register")
	}
	want := fullWorkflow()
	want.PrDraft = false
	req := buildUpdateProjectRequest("pid", map[string]interface{}{"workflow": f.CurrentWorkflowConfig()})
	if !proto.Equal(req.Workflow, want) {
		t.Fatalf("after toggling PR draft the request should carry the full block:\n got %v\nwant %v", req.Workflow, want)
	}

	// Edit one text field — on top of the toggle, as the form shows it.
	out := editRow(t, f, workflowKeyPushRemote, "origin")
	if !out.Changed || out.Kind != rowKindWorkflow {
		t.Fatalf("text edit should report a workflow change: %+v", out)
	}
	want.PushRemote = "origin"
	if got := f.CurrentWorkflowConfig(); !proto.Equal(got, want) {
		t.Fatalf("after editing push remote:\n got %v\nwant %v", got, want)
	}

	// Clearing a field sends it empty, still with everything else.
	if out := editRow(t, f, workflowKeySetupCommand, ""); !out.Changed {
		t.Fatalf("clearing the setup command should be a change")
	}
	want.SetupCommand = ""
	if got := f.CurrentWorkflowConfig(); !proto.Equal(got, want) {
		t.Fatalf("after clearing setup command:\n got %v\nwant %v", got, want)
	}

	// Every individual row, changed alone, leaves all the others intact.
	for _, key := range []string{
		workflowKeyBaseRef, workflowKeyBranchTemplate, workflowKeyPushRemote, workflowKeyPRBaseRepo,
		workflowKeyPRBaseBranch, workflowKeyWorktreeRoot, workflowKeySetupCommand,
	} {
		g := workflowForm(fullWorkflow())
		editRow(t, g, key, "changed")
		got := g.CurrentWorkflowConfig()
		same := 0
		wf := fullWorkflow()
		for _, pair := range [][2]string{
			{got.BaseRef, wf.BaseRef}, {got.BranchTemplate, wf.BranchTemplate}, {got.PushRemote, wf.PushRemote},
			{got.PrBaseRepo, wf.PrBaseRepo}, {got.PrBaseBranch, wf.PrBaseBranch}, {got.WorktreeRoot, wf.WorktreeRoot},
			{got.SetupCommand, wf.SetupCommand},
		} {
			if pair[0] == pair[1] {
				same++
			}
		}
		if same != 6 || got.FinishAction != "pr" || !got.PrDraft || got.MaxParallel != 3 {
			t.Errorf("editing %s disturbed other fields: %v", key, got)
		}
	}

	// A request without a workflow change carries no block at all, so
	// unrelated saves never touch it.
	if req := buildUpdateProjectRequest("pid", map[string]interface{}{"name": "x"}); req.Workflow != nil {
		t.Fatalf("an unrelated update must not send a workflow block")
	}
}

func TestWorkflowUnknownFinishActionIsPreserved(t *testing.T) {
	w := fullWorkflow()
	w.FinishAction = "teleport" // from a newer daemon
	f := workflowForm(w)
	focusRow(t, f, workflowKeyPRDraft)
	f.Toggle()
	if got := f.CurrentWorkflowConfig().FinishAction; got != "teleport" {
		t.Fatalf("an unknown finish action must survive an unrelated save, got %q", got)
	}
}

func TestWorkflowMaxParallelValidation(t *testing.T) {
	f := workflowForm(fullWorkflow())
	for _, bad := range []string{"17", "-1", "many", "2.5"} {
		if out := editRow(t, f, workflowKeyMaxParallel, bad); out.Err == "" || out.Changed {
			t.Errorf("max parallel %q should be rejected, got %+v", bad, out)
		}
		if got := f.CurrentWorkflowConfig().MaxParallel; got != 3 {
			t.Fatalf("a rejected value must not change the block, got %d", got)
		}
	}
	if out := editRow(t, f, workflowKeyMaxParallel, " 16 "); !out.Changed || out.Value != "16" {
		t.Fatalf("16 should be accepted, got %+v", out)
	}
	if got := f.CurrentWorkflowConfig().MaxParallel; got != 16 {
		t.Fatalf("max parallel = %d, want 16", got)
	}
	// Empty means 0 (one at a time).
	if out := editRow(t, f, workflowKeyMaxParallel, ""); !out.Changed || out.Value != "0" {
		t.Fatalf("empty should normalise to 0, got %+v", out)
	}
	if got := f.CurrentWorkflowConfig().MaxParallel; got != 0 {
		t.Fatalf("max parallel = %d, want 0", got)
	}
}

// ── Task form Finish selector ────────────────────────────────────

func TestTaskFormFinishSelector(t *testing.T) {
	// Disabled by default: the Tab ring is the v10 one and nothing is sent.
	plain := NewTaskForm("add", 70)
	if plain.FinishEnabled() || plain.Finish() != "" || strings.Contains(plain.View(), "Finish:") {
		t.Fatalf("the Finish selector must be absent until enabled")
	}

	tf := NewTaskForm("add", 70)
	tf.EnableFinish("pr", "")
	wantValues := []string{"", "ask", "pr", "push", "merge", "keep_branch", "keep_worktree"}
	if len(tf.finishOptions) != len(wantValues) {
		t.Fatalf("expected %d options, got %d", len(wantValues), len(tf.finishOptions))
	}
	for i, v := range wantValues {
		if tf.finishOptions[i].Value != v {
			t.Errorf("option %d = %q, want %q", i, tf.finishOptions[i].Value, v)
		}
	}
	if tf.finishOptions[0].Display != "Project default (Open PR)" {
		t.Fatalf("default label = %q", tf.finishOptions[0].Display)
	}
	if tf.Finish() != "" {
		t.Fatalf("a new task starts on the project default")
	}
	if !strings.Contains(tf.View(), "Finish:") {
		t.Fatalf("the selector should render")
	}

	// Tab reaches it after Status and wraps back to Title.
	for i := 0; i < taskFormFieldCount; i++ {
		tf.FocusNext()
	}
	if tf.FocusIndex() != taskFormFocusFinish {
		t.Fatalf("focus = %d, want the Finish field", tf.FocusIndex())
	}
	tf.FocusNext()
	if tf.FocusIndex() != taskFormFocusTitle {
		t.Fatalf("focus should wrap to Title")
	}

	// Cycling.
	tf.CycleFinishNext()
	tf.CycleFinishNext()
	if tf.Finish() != "pr" {
		t.Fatalf("two steps forward should land on pr, got %q", tf.Finish())
	}
	tf.CycleFinishPrev()
	tf.CycleFinishPrev()
	tf.CycleFinishPrev()
	if tf.Finish() != "keep_worktree" {
		t.Fatalf("stepping back past the start should wrap, got %q", tf.Finish())
	}

	// Edit mode restores the task's override; a legacy project says so.
	edit := NewTaskForm("edit", 70)
	edit.EnableFinish("", "merge")
	if edit.Finish() != "merge" {
		t.Fatalf("edit should restore the override, got %q", edit.Finish())
	}
	if edit.finishOptions[0].Display != "Project default (Legacy)" {
		t.Fatalf("legacy default label = %q", edit.finishOptions[0].Display)
	}
}

func TestTaskRequestsCarryFinish(t *testing.T) {
	if req := buildCreateTaskRequest("p", "t", "pr", "", "draft", "", ""); req.Finish != nil || req.Agent != nil || req.AcceptanceCriteria != nil {
		t.Fatalf("without overrides the create request is the v10 one: %+v", req)
	}
	if req := buildCreateTaskRequest("p", "t", "pr", "", "draft", "", "keep_branch"); req.GetFinish() != "keep_branch" {
		t.Fatalf("create should carry the finish override")
	}

	// Update: absent key = untouched, "" = clear the override.
	if req := buildUpdateTaskRequest("p", 3, map[string]interface{}{"title": "x"}); req.Finish != nil {
		t.Fatalf("finish must not be sent when the form has no selector")
	}
	req := buildUpdateTaskRequest("p", 3, map[string]interface{}{"finish": ""})
	if req.Finish == nil || *req.Finish != "" {
		t.Fatalf("choosing Project default must send an explicit empty finish")
	}
	if req := buildUpdateTaskRequest("p", 3, map[string]interface{}{"finish": "push"}); req.GetFinish() != "push" {
		t.Fatalf("update should carry the finish override")
	}
}
