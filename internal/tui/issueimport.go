// Package tui — v11 GitHub issue import overlay.
//
// `g` on the Tasks tab lists the repository's open issues through
// TaskService.ListGitHubIssues (the daemon shells out to `gh`) and imports
// the checked ones as tasks. Issues that already have a task are shown
// dimmed with their task number and cannot be selected.
package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	pb "github.com/watchfire-io/watchfire/proto"
)

// issueImportVisibleRows is how many issues the checklist shows at once.
const issueImportVisibleRows = 12

// IssueImport is the import overlay state.
type IssueImport struct {
	filter      textinput.Model
	filterFocus bool

	repo     string
	issues   []*pb.GitHubIssue
	selected map[int32]bool
	cursor   int
	scroll   int

	status    string // "draft" | "ready" — status of the created tasks
	loading   bool
	importing bool
	err       string
	note      string // non-error hint (e.g. "nothing selected")
	fetchSeq  int
}

// NewIssueImport creates the overlay state; the caller fires the first fetch.
func NewIssueImport() *IssueImport {
	ti := textinput.New()
	ti.Placeholder = "filter (GitHub search terms) — Enter to search"
	ti.CharLimit = 200
	ti.Width = 50
	return &IssueImport{
		filter:   ti,
		selected: map[int32]bool{},
		status:   "draft",
	}
}

// Query returns the trimmed filter text.
func (ii *IssueImport) Query() string { return strings.TrimSpace(ii.filter.Value()) }

// Status returns the status the imported tasks are created with.
func (ii *IssueImport) Status() string { return ii.status }

// ToggleStatus flips between importing as drafts (default) and as ready.
func (ii *IssueImport) ToggleStatus() {
	if ii.status == "draft" {
		ii.status = "ready"
	} else {
		ii.status = "draft"
	}
}

// BeginFetch marks a fetch as in flight and returns its sequence number.
func (ii *IssueImport) BeginFetch() int {
	ii.fetchSeq++
	ii.loading = true
	ii.err = ""
	ii.note = ""
	return ii.fetchSeq
}

// SetIssues installs a fetched list. Selections survive a re-filter for
// issues still listed and still importable; everything else is dropped.
func (ii *IssueImport) SetIssues(repo string, issues []*pb.GitHubIssue) {
	ii.loading = false
	ii.err = ""
	ii.repo = repo
	ii.issues = issues
	kept := map[int32]bool{}
	for _, is := range issues {
		if is != nil && ii.selected[is.Number] && issueSelectable(is) {
			kept[is.Number] = true
		}
	}
	ii.selected = kept
	ii.cursor = 0
	ii.scroll = 0
}

// SetError shows a failed fetch / import inline.
func (ii *IssueImport) SetError(text string) {
	ii.loading = false
	ii.importing = false
	ii.err = text
}

// issueSelectable reports whether an issue can be imported: not when a
// task already exists for it.
func issueSelectable(is *pb.GitHubIssue) bool {
	return is != nil && is.ImportedTaskNumber == 0
}

// MoveUp / MoveDown move the checklist cursor.
func (ii *IssueImport) MoveUp() {
	if ii.cursor > 0 {
		ii.cursor--
	}
	ii.ensureVisible()
}

// MoveDown moves the cursor one issue down.
func (ii *IssueImport) MoveDown() {
	if ii.cursor < len(ii.issues)-1 {
		ii.cursor++
	}
	ii.ensureVisible()
}

func (ii *IssueImport) ensureVisible() {
	if ii.cursor < ii.scroll {
		ii.scroll = ii.cursor
	}
	if ii.cursor >= ii.scroll+issueImportVisibleRows {
		ii.scroll = ii.cursor - issueImportVisibleRows + 1
	}
}

// Toggle checks / unchecks the issue under the cursor. Already-imported
// issues are not selectable; returns whether anything changed.
func (ii *IssueImport) Toggle() bool {
	if ii.cursor < 0 || ii.cursor >= len(ii.issues) {
		return false
	}
	is := ii.issues[ii.cursor]
	if !issueSelectable(is) {
		return false
	}
	if ii.selected[is.Number] {
		delete(ii.selected, is.Number)
	} else {
		ii.selected[is.Number] = true
	}
	ii.note = ""
	return true
}

// ToggleAll selects every importable issue, or clears the selection when
// they are all selected already.
func (ii *IssueImport) ToggleAll() {
	selectable := 0
	for _, is := range ii.issues {
		if issueSelectable(is) {
			selectable++
		}
	}
	if selectable > 0 && len(ii.SelectedNumbers()) == selectable {
		ii.selected = map[int32]bool{}
		return
	}
	for _, is := range ii.issues {
		if issueSelectable(is) {
			ii.selected[is.Number] = true
		}
	}
	ii.note = ""
}

// SelectedNumbers returns the checked issue numbers in list order.
func (ii *IssueImport) SelectedNumbers() []int32 {
	var out []int32
	for _, is := range ii.issues {
		if issueSelectable(is) && ii.selected[is.Number] {
			out = append(out, is.Number)
		}
	}
	return out
}

// ImportRequest builds the ImportGitHubIssues request for the current
// selection, or nil when nothing is selected.
func (ii *IssueImport) ImportRequest(projectID string) *pb.ImportGitHubIssuesRequest {
	nums := ii.SelectedNumbers()
	if len(nums) == 0 {
		return nil
	}
	return &pb.ImportGitHubIssuesRequest{
		ProjectId: projectID,
		Repo:      ii.repo,
		Numbers:   nums,
		Status:    ii.status,
	}
}

// View renders the overlay.
func (ii *IssueImport) View(width int) string {
	if width > 100 {
		width = 100
	}
	if width < 50 {
		width = 50
	}
	inner := width - 6
	dim := lipgloss.NewStyle().Foreground(colorDim)

	title := "Import GitHub issues"
	if ii.repo != "" {
		title += " — " + ii.repo
	}
	parts := []string{overlayTitleStyle.Render(title)}

	filterLabel := dim.Render("Filter: ")
	if ii.filterFocus {
		filterLabel = lipgloss.NewStyle().Foreground(colorCyan).Render("Filter: ")
		parts = append(parts, filterLabel+ii.filter.View())
	} else {
		q := ii.Query()
		if q == "" {
			q = dim.Render("(all open issues)")
		}
		parts = append(parts, filterLabel+q)
	}
	parts = append(parts, "")

	switch {
	case ii.loading:
		parts = append(parts, lipgloss.NewStyle().Foreground(colorCyan).Render("Loading issues…"))
	case len(ii.issues) == 0 && ii.err == "":
		parts = append(parts, dim.Render("No issues match."))
	default:
		end := ii.scroll + issueImportVisibleRows
		if end > len(ii.issues) {
			end = len(ii.issues)
		}
		if ii.scroll > 0 {
			parts = append(parts, dim.Render("  ▲ more"))
		}
		for i := ii.scroll; i < end; i++ {
			parts = append(parts, ii.renderRow(i, inner))
		}
		if end < len(ii.issues) {
			parts = append(parts, dim.Render("  ▼ more"))
		}
	}
	parts = append(parts, "")

	if ii.err != "" {
		parts = append(parts, lipgloss.NewStyle().Foreground(colorRed).Width(inner).Render("✗ "+ii.err), "")
	}

	statusLabel := taskDraftStyle.Render("Draft")
	if ii.status == "ready" {
		statusLabel = taskReadyStyle.Render("Ready")
	}
	summary := fmt.Sprintf("%d selected  ·  import as ", len(ii.SelectedNumbers()))
	parts = append(parts, summary+statusLabel)
	switch {
	case ii.importing:
		parts = append(parts, lipgloss.NewStyle().Foreground(colorCyan).Render("Importing…"))
	case ii.note != "":
		parts = append(parts, lipgloss.NewStyle().Foreground(colorYellow).Render(ii.note))
	}
	parts = append(parts, "")

	if ii.filterFocus {
		parts = append(parts, dim.Render("Enter search  |  Esc back to list"))
	} else {
		parts = append(parts, dim.Render("Space select  |  a all  |  t draft/ready  |  / filter  |  Enter import  |  Esc close"))
	}
	return overlayStyle.Width(width).Render(strings.Join(parts, "\n"))
}

func (ii *IssueImport) renderRow(i, width int) string {
	is := ii.issues[i]
	dim := lipgloss.NewStyle().Foreground(colorDim)

	check := "[ ]"
	if ii.selected[is.Number] {
		check = "[x]"
	}
	prefix := fmt.Sprintf("%s #%-5d ", check, is.Number)
	suffix := ""
	if !issueSelectable(is) {
		prefix = fmt.Sprintf(" ✓  #%-5d ", is.Number)
		suffix = fmt.Sprintf("  task #%04d", is.ImportedTaskNumber)
	} else if len(is.Labels) > 0 {
		suffix = "  [" + strings.Join(is.Labels, ", ") + "]"
	}
	available := width - ansi.StringWidth(prefix)
	if available < 10 {
		available = 10
	}
	if suffix != "" {
		suffix = ansi.Truncate(suffix, available/2, "…")
	}
	titleText := ansi.Truncate(is.Title, available-ansi.StringWidth(suffix), "…")

	var line string
	if !issueSelectable(is) {
		line = dim.Render(prefix + titleText + suffix)
	} else {
		line = prefix + titleText + dim.Render(suffix)
	}
	if i == ii.cursor && !ii.filterFocus {
		line = selectedItemStyle.Width(width).Render(line)
	}
	return line
}

// openIssueImport opens the overlay and fetches the unfiltered list.
func (m *Model) openIssueImport() tea.Cmd {
	m.issueImport = NewIssueImport()
	m.activeOverlay = overlayIssueImport
	if m.conn == nil {
		return nil
	}
	seq := m.issueImport.BeginFetch()
	return listGitHubIssuesCmd(m.conn, m.projectID, "", seq)
}

// handleIssueImportKey routes input while the import overlay is open.
func (m *Model) handleIssueImportKey(msg tea.KeyMsg) tea.Cmd {
	ii := m.issueImport
	if ii == nil {
		m.activeOverlay = overlayNone
		return nil
	}

	if ii.filterFocus {
		switch msg.Type {
		case tea.KeyEscape:
			ii.filterFocus = false
			ii.filter.Blur()
			return nil
		case tea.KeyEnter:
			ii.filterFocus = false
			ii.filter.Blur()
			if m.conn == nil {
				return nil
			}
			seq := ii.BeginFetch()
			return listGitHubIssuesCmd(m.conn, m.projectID, ii.Query(), seq)
		}
		newTI, _ := ii.filter.Update(msg)
		ii.filter = newTI
		return nil
	}

	switch msg.String() {
	case "esc", "q":
		m.activeOverlay = overlayNone
		m.issueImport = nil
		return nil
	}
	if ii.importing {
		return nil
	}
	switch msg.String() {
	case "/":
		ii.filterFocus = true
		ii.filter.Focus()
	case "up", "k":
		ii.MoveUp()
	case "down", "j":
		ii.MoveDown()
	case " ":
		ii.Toggle()
	case "a":
		ii.ToggleAll()
	case "t":
		ii.ToggleStatus()
	case "enter":
		if ii.loading || m.conn == nil {
			return nil
		}
		req := ii.ImportRequest(m.projectID)
		if req == nil {
			ii.note = "Nothing selected — Space checks an issue, a checks all."
			return nil
		}
		ii.importing = true
		ii.err = ""
		ii.note = ""
		return importGitHubIssuesCmd(m.conn, req)
	}
	return nil
}

// handleIssuesLoaded installs a ListGitHubIssues response (or its error).
func (m *Model) handleIssuesLoaded(msg GitHubIssuesLoadedMsg) {
	ii := m.issueImport
	if ii == nil || msg.Seq != ii.fetchSeq {
		return // overlay closed, or a newer filter superseded this fetch
	}
	if msg.Err != nil {
		ii.SetError(grpcErrText(msg.Err))
		return
	}
	ii.SetIssues(msg.List.GetRepo(), msg.List.GetIssues())
}

// handleIssuesImported reacts to ImportGitHubIssues: errors stay inline,
// success closes the overlay and reloads the task list.
func (m *Model) handleIssuesImported(msg GitHubIssuesImportedMsg) tea.Cmd {
	if msg.Err != nil {
		if m.issueImport != nil {
			m.issueImport.SetError(grpcErrText(msg.Err))
			return nil
		}
		m.err = fmt.Errorf("issue import failed: %s", grpcErrText(msg.Err))
		return clearErrorAfter(clearErrorTimeout)
	}
	status := "draft"
	if m.issueImport != nil {
		status = m.issueImport.Status()
	}
	if m.activeOverlay == overlayIssueImport {
		m.activeOverlay = overlayNone
	}
	m.issueImport = nil

	created := msg.Resp.GetTasks()
	text := fmt.Sprintf("Imported %d issue%s as %s", len(created), plural(len(created)), status)
	if n := len(msg.Resp.GetSkipped()); n > 0 {
		text += fmt.Sprintf(" (%d already imported)", n)
	}
	m.statusMessage = text
	m.showSaved = true
	cmds := []tea.Cmd{clearSavedAfter(clearSavedTimeout)}
	if m.conn != nil {
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
	}
	return tea.Batch(cmds...)
}
