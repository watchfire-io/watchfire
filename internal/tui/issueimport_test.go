package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	pb "github.com/watchfire-io/watchfire/proto"
)

func sampleIssues() []*pb.GitHubIssue {
	return []*pb.GitHubIssue{
		{Number: 41, Title: "Crash on empty config", Labels: []string{"bug", "p1"}},
		{Number: 38, Title: "Already tracked", ImportedTaskNumber: 12},
		{Number: 35, Title: "Add dark mode"},
		{Number: 30, Title: "Docs typo", Labels: []string{"docs"}},
	}
}

func int32sEqual(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestIssueImportToggleSkipsImported(t *testing.T) {
	ii := NewIssueImport()
	ii.SetIssues("acme/widgets", sampleIssues())

	if !ii.Toggle() || !int32sEqual(ii.SelectedNumbers(), []int32{41}) {
		t.Fatalf("Space should check the issue under the cursor; got %v", ii.SelectedNumbers())
	}
	ii.MoveDown() // #38 — already has task #12
	if ii.Toggle() {
		t.Fatalf("an already-imported issue must not be selectable")
	}
	if !int32sEqual(ii.SelectedNumbers(), []int32{41}) {
		t.Fatalf("selection changed by toggling an imported issue: %v", ii.SelectedNumbers())
	}
	ii.MoveDown()
	ii.MoveDown() // #30
	ii.Toggle()
	// Selection is reported in list order, not click order.
	ii.MoveUp() // #35
	ii.Toggle()
	if !int32sEqual(ii.SelectedNumbers(), []int32{41, 35, 30}) {
		t.Fatalf("selected = %v, want [41 35 30]", ii.SelectedNumbers())
	}
	// Space again unchecks.
	ii.Toggle()
	if !int32sEqual(ii.SelectedNumbers(), []int32{41, 30}) {
		t.Fatalf("selected = %v, want [41 30]", ii.SelectedNumbers())
	}

	// Cursor is clamped.
	for i := 0; i < 10; i++ {
		ii.MoveDown()
	}
	if ii.cursor != 3 {
		t.Fatalf("cursor = %d, want 3", ii.cursor)
	}
}

func TestIssueImportSelectAll(t *testing.T) {
	ii := NewIssueImport()
	ii.SetIssues("acme/widgets", sampleIssues())

	ii.ToggleAll()
	if !int32sEqual(ii.SelectedNumbers(), []int32{41, 35, 30}) {
		t.Fatalf("a should select every importable issue (not #38); got %v", ii.SelectedNumbers())
	}
	// Everything selected already: a clears.
	ii.ToggleAll()
	if len(ii.SelectedNumbers()) != 0 {
		t.Fatalf("a on a full selection should clear it; got %v", ii.SelectedNumbers())
	}
	// A partial selection is completed, not cleared.
	ii.Toggle()
	ii.ToggleAll()
	if len(ii.SelectedNumbers()) != 3 {
		t.Fatalf("a on a partial selection should select all; got %v", ii.SelectedNumbers())
	}

	// Nothing importable: a is a harmless no-op.
	none := NewIssueImport()
	none.SetIssues("acme/widgets", []*pb.GitHubIssue{{Number: 1, ImportedTaskNumber: 2}})
	none.ToggleAll()
	if len(none.SelectedNumbers()) != 0 {
		t.Fatalf("nothing should be selectable")
	}
}

func TestIssueImportRequest(t *testing.T) {
	ii := NewIssueImport()
	ii.SetIssues("acme/widgets", sampleIssues())

	if ii.ImportRequest("proj") != nil {
		t.Fatalf("no selection → no request")
	}
	ii.ToggleAll()
	req := ii.ImportRequest("proj")
	if req == nil || req.ProjectId != "proj" || req.Repo != "acme/widgets" || !int32sEqual(req.Numbers, []int32{41, 35, 30}) {
		t.Fatalf("unexpected request %+v", req)
	}
	if req.Status != "draft" {
		t.Fatalf("issues import as drafts by default, got %q", req.Status)
	}
	ii.ToggleStatus()
	if got := ii.ImportRequest("proj").Status; got != "ready" {
		t.Fatalf("after the toggle issues import as ready, got %q", got)
	}
	ii.ToggleStatus()
	if ii.Status() != "draft" {
		t.Fatalf("toggle should flip back to draft")
	}
}

func TestIssueImportRefilterKeepsValidSelection(t *testing.T) {
	ii := NewIssueImport()
	ii.SetIssues("acme/widgets", sampleIssues())
	ii.ToggleAll() // 41, 35, 30

	// New filter result: #41 still there, #35 gone, #30 imported meanwhile.
	ii.SetIssues("acme/widgets", []*pb.GitHubIssue{
		{Number: 50, Title: "New one"},
		{Number: 41, Title: "Crash on empty config"},
		{Number: 30, Title: "Docs typo", ImportedTaskNumber: 13},
	})
	if !int32sEqual(ii.SelectedNumbers(), []int32{41}) {
		t.Fatalf("selection after refilter = %v, want [41]", ii.SelectedNumbers())
	}
	if ii.cursor != 0 {
		t.Fatalf("cursor should reset to the top of the new list")
	}
}

func TestIssueImportView(t *testing.T) {
	ii := NewIssueImport()
	ii.SetIssues("acme/widgets", sampleIssues())
	ii.Toggle()
	view := stripANSI(ii.View(100))
	for _, want := range []string{
		"Import GitHub issues — acme/widgets",
		"[x] #41", "Crash on empty config", "[bug, p1]",
		"#38", "Already tracked", "task #0012",
		"[ ] #35",
		"1 selected", "import as Draft",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("view should contain %q; got:\n%s", want, view)
		}
	}
	if strings.Contains(view, "[ ] #38") || strings.Contains(view, "[x] #38") {
		t.Errorf("an imported issue must not show a checkbox:\n%s", view)
	}

	ii.SetError("gh: command not found — install the GitHub CLI")
	if !strings.Contains(stripANSI(ii.View(100)), "gh: command not found") {
		t.Errorf("errors must be shown inline")
	}

	// Long lists scroll.
	var many []*pb.GitHubIssue
	for i := int32(1); i <= 30; i++ {
		many = append(many, &pb.GitHubIssue{Number: i, Title: "Issue"})
	}
	long := NewIssueImport()
	long.SetIssues("acme/widgets", many)
	for i := 0; i < 20; i++ {
		long.MoveDown()
	}
	view = stripANSI(long.View(100))
	if !strings.Contains(view, "▲ more") || !strings.Contains(view, "▼ more") || !strings.Contains(view, "#21 ") {
		t.Errorf("the checklist should scroll to keep the cursor visible:\n%s", view)
	}
}

func TestIssueImportOverlayFlow(t *testing.T) {
	m := v11TestModel(t, 11)
	if cmd := m.handleTaskListKey(keyRunes("g")); cmd == nil {
		t.Fatalf("g should open the overlay and fetch issues")
	}
	if m.activeOverlay != overlayIssueImport || m.issueImport == nil || !m.issueImport.loading {
		t.Fatalf("overlay should be open and loading")
	}
	seq := m.issueImport.fetchSeq

	// A response for a superseded fetch is ignored.
	m.handleMessage(GitHubIssuesLoadedMsg{Seq: seq - 1, List: &pb.GitHubIssueList{Repo: "old/repo"}})
	if m.issueImport.repo != "" {
		t.Fatalf("a stale response must be dropped")
	}

	// A failed fetch shows the daemon's text inline.
	m.handleMessage(GitHubIssuesLoadedMsg{Seq: seq, Err: errString("gh CLI not found on PATH")})
	if m.issueImport.err != "gh CLI not found on PATH" || m.issueImport.loading || m.err != nil {
		t.Fatalf("fetch error should be inline; err=%q", m.issueImport.err)
	}

	// Filter: / focuses the line, typing edits it, Enter refetches.
	m.handleKey(keyRunes("/"))
	m.handleKey(keyRunes("a")) // must type into the filter, not select-all
	m.handleKey(keyRunes("pi"))
	if m.issueImport.Query() != "api" {
		t.Fatalf("filter text = %q, want api", m.issueImport.Query())
	}
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil || !m.issueImport.loading {
		t.Fatalf("Enter in the filter should refetch")
	}
	m.handleMessage(GitHubIssuesLoadedMsg{Seq: m.issueImport.fetchSeq,
		List: &pb.GitHubIssueList{Repo: "acme/widgets", Issues: sampleIssues()}})
	if m.issueImport.repo != "acme/widgets" || len(m.issueImport.issues) != 4 {
		t.Fatalf("issues not installed")
	}

	// Enter with nothing selected imports nothing.
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd != nil || m.issueImport.note == "" {
		t.Fatalf("Enter without a selection should only hint")
	}

	// Space, a, t, then Enter imports.
	m.handleKey(tea.KeyMsg{Type: tea.KeySpace})
	if !int32sEqual(m.issueImport.SelectedNumbers(), []int32{41}) {
		t.Fatalf("Space should select #41, got %v", m.issueImport.SelectedNumbers())
	}
	m.handleKey(keyRunes("a"))
	m.handleKey(keyRunes("t"))
	if len(m.issueImport.SelectedNumbers()) != 3 || m.issueImport.Status() != "ready" {
		t.Fatalf("a / t not applied: %v %s", m.issueImport.SelectedNumbers(), m.issueImport.Status())
	}
	if cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil || !m.issueImport.importing {
		t.Fatalf("Enter should import the selection")
	}

	// Import error: inline, overlay stays.
	m.handleMessage(GitHubIssuesImportedMsg{Err: errString("gh: rate limited")})
	if m.activeOverlay != overlayIssueImport || m.issueImport.err != "gh: rate limited" || m.issueImport.importing {
		t.Fatalf("import error should be inline and leave the overlay usable")
	}

	// Success: close and report.
	m.handleMessage(GitHubIssuesImportedMsg{Resp: &pb.ImportGitHubIssuesResponse{
		Tasks:   []*pb.Task{{TaskNumber: 20}, {TaskNumber: 21}},
		Skipped: []int32{30},
	}})
	if m.activeOverlay != overlayNone || m.issueImport != nil {
		t.Fatalf("overlay should close after a successful import")
	}
	if m.statusMessage != "Imported 2 issues as ready (1 already imported)" {
		t.Fatalf("status message = %q", m.statusMessage)
	}
}
