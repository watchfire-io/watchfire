package cli

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/models"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Initialize a new Watchfire project in the current directory",
	Long: `Initialize a new Watchfire project in the current directory.

This will:
  1. Check for git (initialize if needed)
  2. Create .watchfire/ directory structure
  3. Add .watchfire/ to .gitignore
  4. Create initial project.yaml
  5. Register project globally

For a repository you do not own (a work repo, an open-source checkout):

  watchfire init --work-repo

leaves no trace in the repository — .watchfire/ is hidden through
.git/info/exclude instead of a committed .gitignore change — keeps worktrees
outside it (~/.watchfire/worktrees), and finishes work by opening a pull
request instead of merging into your checkout. The individual settings can
be given or overridden with the flags below, and changed later with
'watchfire workflow'.`,
	RunE: runInit,
}

var (
	initWorkRepo   bool
	initGitExclude bool
	initWorkflow   workflowFlags
)

func init() {
	initCmd.Flags().BoolVar(&initWorkRepo, "work-repo", false, "Preset for a repository you do not own: --git-exclude, worktrees outside the repo, finish by opening a PR")
	initCmd.Flags().BoolVar(&initGitExclude, "git-exclude", false, "Hide .watchfire/ via .git/info/exclude instead of committing a .gitignore change")
	initWorkflow.register(initCmd)
}

// initWorkflowOptions resolves the workflow block and exclude mode for
// init from the flags: the --work-repo preset first, explicit flags on top.
// Returns nil when no workflow flag was given, so a plain `watchfire init`
// creates exactly the project it always did.
func initWorkflowOptions(cmd *cobra.Command) (*project.Workflow, bool, error) {
	wf := project.Workflow{}
	gitExclude := initGitExclude
	touched := false
	if initWorkRepo {
		gitExclude = true
		wf.FinishAction = models.FinishPR
		wf.WorktreeRoot = "~/.watchfire/worktrees"
		touched = true
	}
	if initWorkflow.apply(cmd, &wf) {
		touched = true
	}
	if !touched {
		return nil, gitExclude, nil
	}
	if err := models.ValidateFinishAction(wf.FinishAction, true); err != nil {
		return nil, false, err
	}
	return &wf, gitExclude, nil
}

func runInit(cmd *cobra.Command, args []string) error {
	// Get current directory
	cwd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get current directory: %w", err)
	}

	// Check if already a project
	if config.ProjectExists(cwd) {
		return fmt.Errorf("already a Watchfire project")
	}

	workflow, gitExclude, err := initWorkflowOptions(cmd)
	if err != nil {
		return err
	}

	reader := bufio.NewReader(os.Stdin)

	// Prompt for project name
	defaultName := filepath.Base(cwd)
	fmt.Printf("Project name [%s]: ", defaultName)
	name, _ := reader.ReadString('\n')
	name = strings.TrimSpace(name)
	if name == "" {
		name = defaultName
	}

	// Prompt for agent
	defaultAgent, err := promptAgent(reader)
	if err != nil {
		return err
	}

	if sandboxErr := config.EnsureSandboxDefault(agent.SandboxAvailable()); sandboxErr != nil {
		return sandboxErr
	}
	settings, err := config.LoadSettings()
	if err != nil {
		return err
	}
	sandbox, err := promptSandbox(reader, cwd, settings.Defaults.DefaultSandbox)
	if err != nil {
		return err
	}

	// Create project using the project manager
	mgr := project.NewManager()
	pwe, err := mgr.CreateProject(project.CreateOptions{
		Path:             cwd,
		Name:             name,
		DefaultAgent:     defaultAgent,
		Sandbox:          sandbox,
		AutoMerge:        settings.Defaults.AutoMerge,
		AutoDeleteBranch: settings.Defaults.AutoDeleteBranch,
		AutoStartTasks:   settings.Defaults.AutoStartTasks,
		GitExclude:       gitExclude,
		Workflow:         workflow,
	})
	if err != nil {
		return fmt.Errorf("failed to create project: %w", err)
	}

	fmt.Println()
	fmt.Println(styleSuccess.Render(fmt.Sprintf("Project '%s' initialized successfully!", pwe.Project.Name)))
	fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-5s", "ID")), styleValue.Render(pwe.Project.ProjectID))
	fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-5s", "Path")), styleValue.Render(cwd))
	if workflow != nil {
		fmt.Println()
		for _, line := range describeWorkflow(pwe.Project) {
			fmt.Println("  " + line)
		}
	}
	if gitExclude {
		fmt.Println(styleHint.Render("  .watchfire/ is hidden through .git/info/exclude — no tracked file was changed."))
	}
	fmt.Println("\nNext steps:")
	fmt.Printf("  - Run %s so that work is tested before it is merged\n", styleCommand.Render("watchfire checks suggest --apply"))
	fmt.Printf("  - Run %s to let an agent describe the project\n", styleCommand.Render("watchfire generate"))
	fmt.Printf("  - Run %s to open the TUI, which also has the project's settings\n", styleCommand.Render("watchfire"))
	fmt.Printf("  - Run %s to create your first task\n", styleCommand.Render("watchfire task add"))
	fmt.Printf("  - Run %s to see all tasks\n", styleCommand.Render("watchfire task list"))

	return nil
}

// promptAgent asks the user which agent should run tasks for this project.
// The default selection follows this rule:
//   - If the global Defaults.DefaultAgent is a registered backend, pre-select it.
//   - If it is empty ("Ask per project"), force an explicit choice.
//   - Otherwise fall back to claude-code (or the first registered backend).
func promptAgent(reader *bufio.Reader) (string, error) {
	backends := backend.List()
	if len(backends) == 0 {
		// No registered backends — fall back silently.
		return "claude-code", nil
	}

	// Resolve the default index.
	defaultIdx := -1
	settings, _ := config.LoadSettings()
	globalDefault := ""
	if settings != nil {
		globalDefault = settings.Defaults.DefaultAgent
	}
	if globalDefault != "" {
		for i, b := range backends {
			if b.Name() == globalDefault {
				defaultIdx = i
				break
			}
		}
	}
	if defaultIdx == -1 && globalDefault != "" {
		// Global default set but not registered: fall back.
		for i, b := range backends {
			if b.Name() == "claude-code" {
				defaultIdx = i
				break
			}
		}
	}
	if defaultIdx == -1 && globalDefault == "" {
		// "Ask per project" — no default, force explicit choice.
	} else if defaultIdx == -1 {
		defaultIdx = 0
	}

	fmt.Println("\nWhich agent will run tasks for this project?")
	for i, b := range backends {
		marker := " "
		if i == defaultIdx {
			marker = "*"
		}
		fmt.Printf("  %s %d) %s\n", marker, i+1, b.DisplayName())
	}

	for {
		if defaultIdx >= 0 {
			fmt.Printf("Select agent [%d]: ", defaultIdx+1)
		} else {
			fmt.Print("Select agent: ")
		}
		response, readErr := reader.ReadString('\n')
		response = strings.TrimSpace(response)

		if response == "" {
			if defaultIdx >= 0 {
				return backends[defaultIdx].Name(), nil
			}
			if readErr != nil {
				return "", errors.New("no agent chosen, and no default agent is set")
			}
			fmt.Println("  Please choose an agent.")
			continue
		}

		// Accept either the index or the backend name.
		for i, b := range backends {
			if response == b.Name() || response == fmt.Sprintf("%d", i+1) {
				return b.Name(), nil
			}
		}
		fmt.Println("  Invalid selection. Try again.")
	}
}

// promptSandbox asks whether the project's agents run sandboxed and returns
// the project setting: "auto" when the answer is what the global one says.
func promptSandbox(reader *bufio.Reader, path, global string) (string, error) {
	on := models.SandboxEnabled(models.ResolveSandbox("", "", global))
	fmt.Println("\nAgents run with your permissions. A sandbox keeps them out of your credentials")
	fmt.Println("and personal folders, and lets them write only to the project and to caches.")
	want := promptYesNo(reader, "Run this project's agents in a sandbox?", on)
	if home, err := os.UserHomeDir(); want && err == nil {
		if denial := agent.CheckProjectPath(home, path); denial != nil {
			fmt.Printf("  %s\n", denial)
			if !promptYesNo(reader, "Go on without a sandbox?", false) {
				return "", denial
			}
			want = false
		}
	}
	switch {
	case want == on:
		return models.SandboxSettingAuto, nil
	case want:
		return models.SandboxSettingOn, nil
	}
	return models.SandboxSettingNone, nil
}

func promptYesNo(reader *bufio.Reader, prompt string, defaultVal bool) bool {
	defaultStr := "Y/n"
	if !defaultVal {
		defaultStr = "y/N"
	}

	fmt.Printf("  %s [%s]: ", prompt, defaultStr)
	response, _ := reader.ReadString('\n')
	response = strings.TrimSpace(strings.ToLower(response))

	if response == "" {
		return defaultVal
	}
	return response == "y" || response == "yes"
}
