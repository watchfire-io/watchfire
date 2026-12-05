package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/watchfire-io/watchfire/internal/models"
)

// Workspace is where a task's work lives: its git branch and the worktree
// directory checked out on it.
//
// v10 derived both from the task number every time they were needed
// (watchfire/<n>, .watchfire/worktrees/<n>). v11 keeps that layout for
// projects that have not opted into any workflow setting ("legacy"), and
// otherwise records the branch and path on the task the first time it runs
// so they are never recomputed — a reset task number or a renamed task can
// no longer point at somebody else's branch.
type Workspace struct {
	Branch string
	Path   string
	// Managed is true when Branch/Path were read from the task (v11 rules).
	Managed bool
}

// LegacyBranch is the v10 branch name for a task number.
func LegacyBranch(taskNumber int) string {
	return fmt.Sprintf("watchfire/%04d", taskNumber)
}

// LegacyWorktreePath is the v10 worktree directory for a task number.
func LegacyWorktreePath(projectPath string, taskNumber int) string {
	return filepath.Join(ProjectWorktreesDir(projectPath), fmt.Sprintf("%04d", taskNumber))
}

// TaskWorkspace returns the branch and worktree path for a task: the values
// stored on the task when present, else the v10 layout. It never fails —
// an unreadable task file falls back to the legacy names, which is what
// every caller did before v11.
func TaskWorkspace(projectPath string, taskNumber int) Workspace {
	ws := Workspace{
		Branch: LegacyBranch(taskNumber),
		Path:   LegacyWorktreePath(projectPath, taskNumber),
	}
	t, err := LoadTask(projectPath, taskNumber)
	if err != nil || t == nil {
		return ws
	}
	return WorkspaceOf(projectPath, t)
}

// WorkspaceOf is TaskWorkspace for an already-loaded task.
func WorkspaceOf(projectPath string, t *models.Task) Workspace {
	ws := Workspace{
		Branch: LegacyBranch(t.TaskNumber),
		Path:   LegacyWorktreePath(projectPath, t.TaskNumber),
	}
	if t.Branch != "" {
		ws.Branch = t.Branch
		ws.Managed = true
	}
	if t.WorktreePath != "" {
		ws.Path = t.WorktreePath
		ws.Managed = true
	}
	return ws
}

// TaskBranch returns the branch a task's work is on.
func TaskBranch(projectPath string, taskNumber int) string {
	return TaskWorkspace(projectPath, taskNumber).Branch
}

// TaskWorktreePath returns the directory a task's worktree lives in.
func TaskWorktreePath(projectPath string, taskNumber int) string {
	return TaskWorkspace(projectPath, taskNumber).Path
}

// DefaultBranchTemplate is used for managed workspaces when the project
// sets no template. It carries the slug so a kept branch stays recognizable
// and a reused task number cannot collide with it.
const DefaultBranchTemplate = "watchfire/{number}-{slug}"

// RenderBranchName expands a branch template for a task. Placeholders:
// {number} (zero-padded task number), {slug} (from the title), {issue}
// (source issue number, or the task number when there is none) and {id}
// (the task's internal id). The result is sanitized into a valid ref name.
func RenderBranchName(template string, t *models.Task) string {
	if strings.TrimSpace(template) == "" {
		template = DefaultBranchTemplate
	}
	number := fmt.Sprintf("%04d", t.TaskNumber)
	issue := fmt.Sprintf("%d", t.TaskNumber)
	if t.Source != nil && t.Source.Number > 0 {
		issue = fmt.Sprintf("%d", t.Source.Number)
	}
	slug := Slugify(t.Title, 40)
	if slug == "" {
		slug = "task"
	}
	r := strings.NewReplacer(
		"{number}", number,
		"{slug}", slug,
		"{issue}", issue,
		"{id}", t.TaskID,
	)
	return sanitizeBranch(r.Replace(template), number)
}

// sanitizeBranch makes s safe for `git check-ref-format --branch`.
func sanitizeBranch(s, fallback string) string {
	var b strings.Builder
	prevDot, prevSlash := false, false
	for _, r := range s {
		ok := r == '-' || r == '_' || r == '.' || r == '/' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !ok {
			r = '-'
		}
		// No "..", no "//".
		if r == '.' && prevDot {
			continue
		}
		if r == '/' && prevSlash {
			continue
		}
		prevDot, prevSlash = r == '.', r == '/'
		b.WriteRune(r)
	}
	parts := strings.Split(b.String(), "/")
	clean := parts[:0]
	for _, p := range parts {
		p = strings.Trim(p, "-.")
		p = strings.TrimSuffix(p, ".lock")
		if p != "" {
			clean = append(clean, p)
		}
	}
	out := strings.Join(clean, "/")
	if out == "" || out == "HEAD" {
		return "watchfire/" + fallback
	}
	return out
}

// Slugify lower-cases s and reduces it to [a-z0-9-], collapsing runs and
// trimming to maxLen at a word boundary where possible.
func Slugify(s string, maxLen int) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(s) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if maxLen > 0 && len(out) > maxLen {
		out = out[:maxLen]
		if i := strings.LastIndexByte(out, '-'); i > maxLen/2 {
			out = out[:i]
		}
		out = strings.Trim(out, "-")
	}
	return out
}

// WorktreeBaseDir returns the directory a project's managed worktrees are
// created under. With no worktree_root that is the in-repo
// .watchfire/worktrees directory; otherwise <root>/<project_id>, so one
// root can serve every project. A leading "~" expands to the home dir and a
// relative root resolves against the project.
func WorktreeBaseDir(projectPath string, p *models.Project) string {
	root := ""
	if p != nil {
		root = strings.TrimSpace(p.WorktreeRoot)
	}
	if root == "" {
		return ProjectWorktreesDir(projectPath)
	}
	if root == "~" || strings.HasPrefix(root, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			root = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(root, "~"), "/"))
		}
	}
	if !filepath.IsAbs(root) {
		root = filepath.Join(projectPath, root)
	}
	id := "project"
	if p != nil && p.ProjectID != "" {
		id = p.ProjectID
	}
	return filepath.Join(filepath.Clean(root), id)
}

// WorktreeDirName is the directory name of a managed worktree.
func WorktreeDirName(t *models.Task) string {
	slug := Slugify(t.Title, 32)
	if slug == "" {
		return fmt.Sprintf("%04d", t.TaskNumber)
	}
	return fmt.Sprintf("%04d-%s", t.TaskNumber, slug)
}

// IsInside reports whether path is dir or lies beneath it.
func IsInside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel))
}
