// Package project handles project management for the daemon.
package project

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/models"
)

// Manager handles project operations.
type Manager struct {
	// updateMu keeps two updates from each saving a file the other has
	// changed since it was read.
	updateMu sync.Mutex
}

// NewManager creates a new project manager.
func NewManager() *Manager {
	return &Manager{}
}

// CreateOptions contains options for creating a project.
type CreateOptions struct {
	Path             string
	Name             string
	Definition       string
	DefaultAgent     string
	AutoMerge        bool
	AutoDeleteBranch bool
	AutoStartTasks   bool
	// v11 — GitExclude hides .watchfire/ through .git/info/exclude instead
	// of appending to and committing .gitignore, so init leaves no trace in
	// a repository the user does not own.
	GitExclude bool
	// v12 — Sandbox is the project's own setting; "" follows the global one.
	Sandbox string
	// v11 — optional workflow settings applied at creation.
	Workflow *Workflow
}

// Workflow carries the v11 workflow settings of a project (finish action,
// branch and worktree naming, PR target). The zero value is "v10 behavior".
type Workflow struct {
	FinishAction   string
	PRDraft        bool
	BaseRef        string
	BranchTemplate string
	PushRemote     string
	PRBaseRepo     string
	PRBaseBranch   string
	WorktreeRoot   string
	SetupCommand   string
	MaxParallel    int
}

// MaxParallelLimit caps how many run-all lanes a project may run.
const MaxParallelLimit = 16

// applyWorkflow validates w and copies it onto p.
func applyWorkflow(p *models.Project, w *Workflow) error {
	if w == nil {
		return nil
	}
	if err := models.ValidateFinishAction(w.FinishAction, true); err != nil {
		return err
	}
	if w.MaxParallel < 0 || w.MaxParallel > MaxParallelLimit {
		return fmt.Errorf("max_parallel must be between 0 and %d", MaxParallelLimit)
	}
	if repo := strings.TrimSpace(w.PRBaseRepo); repo != "" {
		owner, name, ok := strings.Cut(repo, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return fmt.Errorf("pr_base_repo %q must be owner/name", repo)
		}
	}
	p.FinishAction = w.FinishAction
	p.PRDraft = w.PRDraft
	p.BaseRef = strings.TrimSpace(w.BaseRef)
	p.BranchTemplate = strings.TrimSpace(w.BranchTemplate)
	p.PushRemote = strings.TrimSpace(w.PushRemote)
	p.PRBaseRepo = strings.TrimSpace(w.PRBaseRepo)
	p.PRBaseBranch = strings.TrimSpace(w.PRBaseBranch)
	p.WorktreeRoot = strings.TrimSpace(w.WorktreeRoot)
	p.SetupCommand = strings.TrimSpace(w.SetupCommand)
	p.MaxParallel = w.MaxParallel
	return nil
}

// applyChecks validates c, copies it onto p and records it as the user's
// choice, which an agent editing project.yaml cannot do (see RestoreChecks).
func applyChecks(p *models.Project, c *models.ProjectChecks) error {
	if c == nil {
		return nil
	}
	checks, err := c.Normalize()
	if err != nil {
		return err
	}
	if checks.Reviewer != "" {
		if _, ok := backend.Get(checks.Reviewer); !ok {
			return fmt.Errorf("unknown reviewer %q: %w", checks.Reviewer, backend.ErrUnknownBackend)
		}
	}
	p.ProjectChecks = checks
	return config.ApproveChecks(p.ProjectID, checks)
}

// ProjectWithEntry pairs a loaded project with its index entry data (path, position).
type ProjectWithEntry struct {
	Project  *models.Project
	Path     string
	Position int
}

// UpdateOptions contains options for updating a project.
type UpdateOptions struct {
	ProjectID           string
	Name                *string
	Color               *string
	DefaultAgent        *string
	AutoMerge           *bool
	AutoDeleteBranch    *bool
	AutoStartTasks      *bool
	Definition          *string
	SecretsInstructions *string
	NotificationsMuted  *bool

	// v6 (#0090) — Sandbox + Status surfacing.
	Sandbox *string
	Status  *string

	// v11 — when non-nil, replaces the project's whole workflow block.
	Workflow *Workflow

	// v12 — when non-nil, replaces the project's whole checks block.
	Checks *models.ProjectChecks

	// v6 (#0091) — full per-project notifications block override. When
	// non-nil, replaces the entire on-disk notifications struct (including
	// Muted, OverrideEvents, Events, QuietHoursOverride). Mutually exclusive
	// with NotificationsMuted; when both are set, the full block wins and
	// the legacy field is ignored.
	Notifications *models.ProjectNotifications

	// v6 (#0091) — per-project Slack channel + Discord guild bindings.
	// Empty string clears the binding (= inherit global default). nil
	// means "leave the field as-is".
	SlackChannel   *string
	DiscordGuildID *string
}

// ListProjects returns all registered projects with their index entry data.
func (m *Manager) ListProjects() ([]ProjectWithEntry, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}

	var results []ProjectWithEntry
	for _, entry := range index.Projects {
		project, err := config.LoadProject(entry.Path)
		if err != nil {
			continue // Skip projects that can't be loaded
		}
		if project != nil {
			results = append(results, ProjectWithEntry{
				Project:  project,
				Path:     entry.Path,
				Position: entry.Position,
			})
		}
	}

	return results, nil
}

// GetProject retrieves a project by ID with its index entry data.
func (m *Manager) GetProject(projectID string) (ProjectWithEntry, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ProjectWithEntry{}, err
	}

	entry := index.FindProject(projectID)
	if entry == nil {
		return ProjectWithEntry{}, fmt.Errorf("project not found: %s", projectID)
	}

	project, err := config.LoadProject(entry.Path)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if project == nil {
		return ProjectWithEntry{}, fmt.Errorf("project file not found: %s", entry.Path)
	}

	return ProjectWithEntry{
		Project:  project,
		Path:     entry.Path,
		Position: entry.Position,
	}, nil
}

// createsSandboxed reports whether the project's agents will be sandboxed. An
// imported project keeps the setting it has.
func createsSandboxed(opts CreateOptions) (bool, error) {
	value := opts.Sandbox
	if err := models.ValidateProjectSandbox(value); err != nil {
		return false, err
	}
	if config.ProjectExists(opts.Path) {
		if p, err := config.LoadProject(opts.Path); err == nil && p != nil {
			value = p.Sandbox
		}
	}
	global := ""
	if settings, err := config.LoadSettings(); err == nil && settings != nil {
		global = settings.Defaults.DefaultSandbox
	}
	return models.SandboxEnabled(models.ResolveSandbox("", value, global)), nil
}

// CreateProject initializes a new project, or imports an existing one if
// the folder already contains a .watchfire/ directory.
func (m *Manager) CreateProject(opts CreateOptions) (ProjectWithEntry, error) {
	// Sandbox preflight (#17): refuse registration under a denied root
	// (e.g. ~/Desktop) with the actionable message — agents could never run
	// there. Covers both the gRPC CreateProject path (GUI wizard) and the
	// in-process `watchfire init` path, for new projects and imports alike.
	// Only a sandboxed project is affected.
	sandboxed, err := createsSandboxed(opts)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if home, homeErr := os.UserHomeDir(); homeErr == nil && sandboxed {
		if denial := agent.CheckProjectPath(home, opts.Path); denial != nil {
			return ProjectWithEntry{}, denial
		}
	}

	// If already a project, register and return it (import)
	if config.ProjectExists(opts.Path) {
		if err := config.EnsureProjectRegistered(opts.Path); err != nil {
			return ProjectWithEntry{}, fmt.Errorf("failed to import project: %w", err)
		}
		return m.getProjectByPath(opts.Path)
	}

	// Ensure directory exists
	if err := os.MkdirAll(opts.Path, 0o755); err != nil {
		return ProjectWithEntry{}, fmt.Errorf("failed to create directory: %w", err)
	}

	// Check if git repo, initialize if not
	if err := ensureGitRepo(opts.Path); err != nil {
		return ProjectWithEntry{}, err
	}

	// Generate project ID
	projectID := uuid.New().String()

	// Use folder name if name not provided
	name := opts.Name
	if name == "" {
		name = filepath.Base(opts.Path)
	}

	// Create project
	p := models.NewProject(projectID, name, opts.Path)
	p.Definition = opts.Definition
	if opts.DefaultAgent != "" {
		p.DefaultAgent = opts.DefaultAgent
	}
	p.Sandbox = models.CanonicalProjectSandbox(opts.Sandbox)
	p.AutoMerge = opts.AutoMerge
	p.AutoDeleteBranch = opts.AutoDeleteBranch
	p.AutoStartTasks = opts.AutoStartTasks
	if err := applyWorkflow(p, opts.Workflow); err != nil {
		return ProjectWithEntry{}, err
	}

	// Create .watchfire directory structure
	if err := config.EnsureProjectDir(opts.Path); err != nil {
		return ProjectWithEntry{}, err
	}

	// Save project file
	if err := config.SaveProject(opts.Path, p); err != nil {
		return ProjectWithEntry{}, err
	}

	// Write default secrets/instructions.md if it doesn't exist
	secretsFile := config.ProjectSecretsInstructionsFile(opts.Path)
	if _, err := os.Stat(secretsFile); os.IsNotExist(err) {
		_ = os.WriteFile(secretsFile, []byte(defaultSecretsInstructions), 0o644)
	}

	if opts.GitExclude {
		// v11 — keep .watchfire/ out of `git status` without touching any
		// tracked file. .git/info/exclude is shared by every worktree.
		if err := addToGitExclude(opts.Path); err != nil {
			return ProjectWithEntry{}, err
		}
	} else {
		// Add .watchfire to .gitignore
		if err := addToGitignore(opts.Path); err != nil {
			return ProjectWithEntry{}, err
		}

		// Commit .gitignore change (non-fatal, ignore error)
		_ = commitGitignore(opts.Path)
	}

	// Register project in global index
	if err := config.RegisterProject(projectID, name, opts.Path); err != nil {
		return ProjectWithEntry{}, err
	}

	// Reload index to get the assigned position
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ProjectWithEntry{}, err
	}
	entry := index.FindProject(projectID)
	position := 0
	if entry != nil {
		position = entry.Position
	}

	return ProjectWithEntry{
		Project:  p,
		Path:     opts.Path,
		Position: position,
	}, nil
}

// UpdateProject updates a project's settings.
func (m *Manager) UpdateProject(opts UpdateOptions) (ProjectWithEntry, error) {
	m.updateMu.Lock()
	defer m.updateMu.Unlock()

	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ProjectWithEntry{}, err
	}

	entry := index.FindProject(opts.ProjectID)
	if entry == nil {
		return ProjectWithEntry{}, fmt.Errorf("project not found: %s", opts.ProjectID)
	}

	p, err := config.LoadProject(entry.Path)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if p == nil {
		return ProjectWithEntry{}, fmt.Errorf("project file not found: %s", entry.Path)
	}

	// Apply updates
	if opts.Name != nil {
		p.Name = *opts.Name
		entry.Name = *opts.Name
	}
	if opts.Color != nil {
		p.Color = *opts.Color
	}
	if opts.DefaultAgent != nil {
		p.DefaultAgent = *opts.DefaultAgent
	}
	if opts.AutoMerge != nil {
		p.AutoMerge = *opts.AutoMerge
	}
	if opts.AutoDeleteBranch != nil {
		p.AutoDeleteBranch = *opts.AutoDeleteBranch
	}
	if opts.AutoStartTasks != nil {
		p.AutoStartTasks = *opts.AutoStartTasks
	}
	if opts.Definition != nil {
		p.Definition = *opts.Definition
	}
	if opts.SecretsInstructions != nil {
		p.SecretsInstructions = *opts.SecretsInstructions
	}
	if opts.NotificationsMuted != nil {
		p.Notifications.Muted = *opts.NotificationsMuted
	}
	if opts.Notifications != nil {
		// Full-block update wins over the legacy Muted-only path.
		p.Notifications = *opts.Notifications
	}
	if opts.Sandbox != nil {
		// v11.1 — "auto" follows the global default; "on" / "none" override it.
		if err := models.ValidateProjectSandbox(*opts.Sandbox); err != nil {
			return ProjectWithEntry{}, err
		}
		p.Sandbox = models.CanonicalProjectSandbox(*opts.Sandbox)
	}
	if opts.Status != nil {
		p.Status = *opts.Status
	}
	if err := applyWorkflow(p, opts.Workflow); err != nil {
		return ProjectWithEntry{}, err
	}
	if err := applyChecks(p, opts.Checks); err != nil {
		return ProjectWithEntry{}, err
	}
	if opts.SlackChannel != nil {
		p.Integrations.SlackChannel = *opts.SlackChannel
	}
	if opts.DiscordGuildID != nil {
		p.Integrations.DiscordGuildID = *opts.DiscordGuildID
	}

	p.UpdatedAt = time.Now().UTC()

	// Save project file
	if err := config.SaveProject(entry.Path, p); err != nil {
		return ProjectWithEntry{}, err
	}

	// Update global index if name changed
	if opts.Name != nil {
		if err := config.SaveProjectsIndex(index); err != nil {
			return ProjectWithEntry{}, err
		}
	}

	return ProjectWithEntry{
		Project:  p,
		Path:     entry.Path,
		Position: entry.Position,
	}, nil
}

// getProjectByPath loads a project and its index entry by filesystem path.
func (m *Manager) getProjectByPath(projectPath string) (ProjectWithEntry, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ProjectWithEntry{}, err
	}

	entry := index.FindProjectByPath(projectPath)
	if entry == nil {
		return ProjectWithEntry{}, fmt.Errorf("project not found at path: %s", projectPath)
	}

	p, err := config.LoadProject(entry.Path)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if p == nil {
		return ProjectWithEntry{}, fmt.Errorf("project file not found: %s", entry.Path)
	}

	return ProjectWithEntry{
		Project:  p,
		Path:     entry.Path,
		Position: entry.Position,
	}, nil
}

// ReorderProjects reorders projects by updating their positions in the index.
func (m *Manager) ReorderProjects(projectIDs []string) ([]ProjectWithEntry, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}

	// Build a map of project ID → entry index for quick lookup
	entryMap := make(map[string]int, len(index.Projects))
	for i, entry := range index.Projects {
		entryMap[entry.ProjectID] = i
	}

	// Reorder: build new slice in the requested order
	reordered := make([]models.ProjectEntry, 0, len(index.Projects))
	seen := make(map[string]bool, len(projectIDs))
	for pos, id := range projectIDs {
		idx, ok := entryMap[id]
		if !ok {
			continue
		}
		entry := index.Projects[idx]
		entry.Position = pos + 1
		reordered = append(reordered, entry)
		seen[id] = true
	}

	// Append any projects not in the request (preserve their relative order)
	for _, entry := range index.Projects {
		if !seen[entry.ProjectID] {
			entry.Position = len(reordered) + 1
			reordered = append(reordered, entry)
		}
	}

	index.Projects = reordered
	if err := config.SaveProjectsIndex(index); err != nil {
		return nil, err
	}

	return m.ListProjects()
}

// DeleteProject removes a project from the registry.
// Note: This does NOT delete the .watchfire directory, only unregisters the project.
func (m *Manager) DeleteProject(projectID string) error {
	return config.UnregisterProject(projectID)
}

// RegenerateProjectID mints a new UUID, rewrites the project file, and
// updates the global index entry. The project path stays the same. The
// prior ID is logged at INFO level for diagnostics.
func (m *Manager) RegenerateProjectID(projectID string) (ProjectWithEntry, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ProjectWithEntry{}, err
	}
	entry := index.FindProject(projectID)
	if entry == nil {
		return ProjectWithEntry{}, fmt.Errorf("project not found: %s", projectID)
	}
	p, err := config.LoadProject(entry.Path)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if p == nil {
		return ProjectWithEntry{}, fmt.Errorf("project file not found: %s", entry.Path)
	}

	oldID := p.ProjectID
	newID := uuid.New().String()
	p.ProjectID = newID
	p.UpdatedAt = time.Now().UTC()

	if err := config.SaveProject(entry.Path, p); err != nil {
		return ProjectWithEntry{}, err
	}

	// Update the global index in-place: drop the stale entry, insert the
	// new one at the same position so display ordering is preserved.
	pos := entry.Position
	name := entry.Name
	path := entry.Path
	index.RemoveProject(oldID)
	index.Projects = append(index.Projects, models.ProjectEntry{
		ProjectID: newID,
		Name:      name,
		Path:      path,
		Position:  pos,
	})
	if err := config.SaveProjectsIndex(index); err != nil {
		return ProjectWithEntry{}, err
	}

	fmt.Printf("[project] regenerated ID for %q: %s → %s\n", name, oldID, newID)

	return ProjectWithEntry{
		Project:  p,
		Path:     path,
		Position: pos,
	}, nil
}

// ResetTaskNumbering recomputes `next_task_number` from the on-disk task
// list. With zero tasks it sets to 1. Persists project.yaml and returns
// the updated entry.
func (m *Manager) ResetTaskNumbering(projectID string) (ProjectWithEntry, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return ProjectWithEntry{}, err
	}
	entry := index.FindProject(projectID)
	if entry == nil {
		return ProjectWithEntry{}, fmt.Errorf("project not found: %s", projectID)
	}
	p, err := config.LoadProject(entry.Path)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if p == nil {
		return ProjectWithEntry{}, fmt.Errorf("project file not found: %s", entry.Path)
	}

	highest, err := config.HighestTaskNumber(entry.Path)
	if err != nil {
		return ProjectWithEntry{}, err
	}
	if highest <= 0 {
		p.NextTaskNumber = 1
	} else {
		p.NextTaskNumber = highest + 1
	}
	p.UpdatedAt = time.Now().UTC()

	if err := config.SaveProject(entry.Path, p); err != nil {
		return ProjectWithEntry{}, err
	}

	return ProjectWithEntry{
		Project:  p,
		Path:     entry.Path,
		Position: entry.Position,
	}, nil
}

// UnregisterProject drops the entry from the global projects.yaml. The
// local .watchfire/ folder is left untouched.
func (m *Manager) UnregisterProject(projectID string) error {
	return config.UnregisterProject(projectID)
}

// ensureGitRepo checks if the directory is a git repo, initializes if not.
func ensureGitRepo(path string) error {
	gitDir := filepath.Join(path, ".git")
	if _, err := os.Stat(gitDir); err == nil {
		return nil // Already a git repo
	}

	cmd := exec.CommandContext(context.TODO(), "git", "init")
	cmd.Dir = path
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to initialize git: %w", err)
	}
	return nil
}

// addToGitignore adds .watchfire/ to the project's .gitignore.
func addToGitignore(projectPath string) error {
	gitignorePath := filepath.Join(projectPath, ".gitignore")

	// Read existing content
	var content []byte
	if _, err := os.Stat(gitignorePath); err == nil {
		content, err = os.ReadFile(gitignorePath)
		if err != nil {
			return fmt.Errorf("failed to read .gitignore: %w", err)
		}
	}

	// Check if already present
	if contains(string(content), ".watchfire/") {
		return nil
	}

	// Append entry
	f, err := os.OpenFile(gitignorePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("failed to open .gitignore: %w", err)
	}
	defer func() { _ = f.Close() }()

	// Add newline if file doesn't end with one
	if len(content) > 0 && content[len(content)-1] != '\n' {
		if _, err := f.WriteString("\n"); err != nil {
			return err
		}
	}

	if _, err := f.WriteString(".watchfire/\n"); err != nil {
		return fmt.Errorf("failed to write to .gitignore: %w", err)
	}

	return nil
}

// addToGitExclude adds .watchfire/ to the repository's private exclude file
// ($GIT_COMMON_DIR/info/exclude). Unlike .gitignore this is never tracked,
// so nothing shows up in `git status` or needs committing.
func addToGitExclude(projectPath string) error {
	cmd := exec.CommandContext(context.TODO(), "git", "rev-parse", "--git-common-dir")
	cmd.Dir = projectPath
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("failed to locate git directory: %w", err)
	}
	gitDir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(projectPath, gitDir)
	}
	infoDir := filepath.Join(gitDir, "info")
	if stepErr := os.MkdirAll(infoDir, 0o755); stepErr != nil {
		return fmt.Errorf("failed to create %s: %w", infoDir, stepErr)
	}
	excludePath := filepath.Join(infoDir, "exclude")
	content, _ := os.ReadFile(excludePath)
	if contains(string(content), ".watchfire/") {
		return nil
	}
	f, err := os.OpenFile(excludePath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", excludePath, err)
	}
	defer func() { _ = f.Close() }()
	if len(content) > 0 && content[len(content)-1] != '\n' {
		if _, err := f.WriteString("\n"); err != nil {
			return err
		}
	}
	if _, err := f.WriteString(".watchfire/\n"); err != nil {
		return fmt.Errorf("failed to write %s: %w", excludePath, err)
	}
	return nil
}

// commitGitignore commits the .gitignore change.
func commitGitignore(projectPath string) error {
	// Add .gitignore
	cmd := exec.CommandContext(context.TODO(), "git", "add", ".gitignore")
	cmd.Dir = projectPath
	if err := cmd.Run(); err != nil {
		return err
	}

	// Commit
	cmd = exec.CommandContext(context.TODO(), "git", "commit", "-m", "chore: add .watchfire to gitignore")
	cmd.Dir = projectPath
	return cmd.Run()
}

// contains checks if a string contains a substring.
func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || s != "" && containsHelper(s, substr))
}

func containsHelper(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

const defaultSecretsInstructions = `# Secrets & Setup Instructions

Use this file to tell agents how to access external services and credentials
for this project. Agents will read these instructions before starting work.

## Examples

### CLI Tools (already authenticated)
` + "```" + `
# Firebase — I'm already logged in via ` + "`firebase login`" + `
# Use ` + "`firebase use <project-id>`" + ` to switch projects

# AWS — credentials configured in default profile
# Use ` + "`aws sts get-caller-identity`" + ` to verify access

# gcloud — authenticated via ` + "`gcloud auth login`" + `
` + "```" + `

### Environment Variables
` + "```" + `
# Set these before running the app:
# export DATABASE_URL=<value>
# export API_KEY=<value>
` + "```" + `

### API Keys & Tokens
` + "```" + `
# Stripe test key: use the key in .env.local
# OpenAI: use the org key from 1Password CLI (` + "`op read ...`" + `)
` + "```" + `

---
Delete this sample content and replace with your own instructions.
`
