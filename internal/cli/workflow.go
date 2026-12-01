package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/models"
)

// workflowFlags holds the flag values shared by `watchfire init` and
// `watchfire workflow`. Only flags the user actually passed are applied, so
// a flag left out never clears a setting.
type workflowFlags struct {
	finish, base, branchTemplate, pushRemote, prBase, prBaseBranch, worktreeRoot, setup string
	prDraft                                                                             bool
	maxParallel                                                                         int
}

func (w *workflowFlags) register(cmd *cobra.Command) {
	f := cmd.Flags()
	f.StringVar(&w.finish, "finish", "", "What to do with finished work: "+strings.Join(models.FinishActions(), ", ")+` ("" = legacy auto-merge settings)`)
	f.BoolVar(&w.prDraft, "pr-draft", false, "Open pull requests as drafts")
	f.StringVar(&w.base, "base", "", `Ref new branches start from, e.g. "upstream/main" (fetched first); "" = current HEAD`)
	f.StringVar(&w.branchTemplate, "branch-template", "", `Branch name template; placeholders {number} {slug} {issue} {id}`)
	f.StringVar(&w.pushRemote, "push-remote", "", `Remote branches are pushed to ("" = origin)`)
	f.StringVar(&w.prBase, "pr-base", "", `Repository pull requests target, owner/name ("" = the push remote's)`)
	f.StringVar(&w.prBaseBranch, "pr-base-branch", "", `Branch pull requests target ("" = derived from --base, else the default branch)`)
	f.StringVar(&w.worktreeRoot, "worktree-root", "", `Directory worktrees are created under ("" = <project>/.watchfire/worktrees)`)
	f.StringVar(&w.setup, "setup", "", "Command run once in each new worktree before the agent starts")
	f.IntVar(&w.maxParallel, "max-parallel", 0, "Sessions `watchfire run all` uses by default (0 or 1 = one at a time)")
}

// apply copies the flags the user passed onto wf and reports whether any
// was passed.
func (w *workflowFlags) apply(cmd *cobra.Command, wf *project.Workflow) bool {
	changed := false
	set := func(name string, fn func()) {
		if cmd.Flags().Changed(name) {
			fn()
			changed = true
		}
	}
	set("finish", func() { wf.FinishAction = w.finish })
	set("pr-draft", func() { wf.PRDraft = w.prDraft })
	set("base", func() { wf.BaseRef = w.base })
	set("branch-template", func() { wf.BranchTemplate = w.branchTemplate })
	set("push-remote", func() { wf.PushRemote = w.pushRemote })
	set("pr-base", func() { wf.PRBaseRepo = w.prBase })
	set("pr-base-branch", func() { wf.PRBaseBranch = w.prBaseBranch })
	set("worktree-root", func() { wf.WorktreeRoot = w.worktreeRoot })
	set("setup", func() { wf.SetupCommand = w.setup })
	set("max-parallel", func() { wf.MaxParallel = w.maxParallel })
	return changed
}

var (
	workflowCmdFlags workflowFlags
	workflowReset    bool
)

var workflowCmd = &cobra.Command{
	Use:   "workflow",
	Short: "Show or change how sessions branch, where they work and how they finish",
	Long: `Show or change the project's workflow settings.

Without flags, prints the current settings. With flags, changes exactly the
settings named and leaves the rest alone:

  watchfire workflow --finish pr --base upstream/main
  watchfire workflow --push-remote fork --pr-base elastic/kibana
  watchfire workflow --setup "yarn kbn bootstrap" --max-parallel 3

--reset clears every workflow setting, returning the project to the
auto-merge / auto-delete behaviour configured with 'watchfire configure'.

Finish actions:
  ask            keep branch and worktree and wait for 'watchfire session finish'
  pr             commit, push, open a pull request
  push           commit and push the branch
  merge          merge into the branch checked out in the project
  keep_branch    commit, remove the worktree, keep the branch
  keep_worktree  commit and leave everything in place`,
	RunE: runWorkflow,
}

func init() {
	workflowCmdFlags.register(workflowCmd)
	workflowCmd.Flags().BoolVar(&workflowReset, "reset", false, "Clear every workflow setting (back to v10 behaviour)")
	workflowCmd.SilenceUsage = true
	rootCmd.AddCommand(workflowCmd)
}

func runWorkflow(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}
	p, err := config.LoadProject(projectPath)
	if err != nil || p == nil {
		return fmt.Errorf("failed to load project configuration")
	}

	wf := workflowOf(p)
	changed := workflowCmdFlags.apply(cmd, &wf)
	if workflowReset {
		if changed {
			return fmt.Errorf("--reset cannot be combined with other workflow flags")
		}
		wf = project.Workflow{}
		changed = true
	}
	if !changed {
		for _, line := range describeWorkflow(p) {
			fmt.Println(line)
		}
		return nil
	}

	// Go through the project manager so the same validation applies as for
	// the TUI and GUI.
	mgr := project.NewManager()
	pwe, err := mgr.UpdateProject(project.UpdateOptions{ProjectID: p.ProjectID, Workflow: &wf})
	if err != nil {
		return err
	}
	fmt.Println(styleSuccess.Render("Workflow settings updated."))
	for _, line := range describeWorkflow(pwe.Project) {
		fmt.Println(line)
	}
	return nil
}

func workflowOf(p *models.Project) project.Workflow {
	return project.Workflow{
		FinishAction:   p.FinishAction,
		PRDraft:        p.PRDraft,
		BaseRef:        p.BaseRef,
		BranchTemplate: p.BranchTemplate,
		PushRemote:     p.PushRemote,
		PRBaseRepo:     p.PRBaseRepo,
		PRBaseBranch:   p.PRBaseBranch,
		WorktreeRoot:   p.WorktreeRoot,
		SetupCommand:   p.SetupCommand,
		MaxParallel:    p.MaxParallel,
	}
}

// describeWorkflow renders the workflow settings with their effective
// defaults spelled out, as plain lines.
func describeWorkflow(p *models.Project) []string {
	or := func(v, fallback string) string {
		if strings.TrimSpace(v) == "" {
			return fallback
		}
		return v
	}
	finish := p.FinishAction
	if finish == "" {
		switch {
		case p.AutoMerge:
			finish = "legacy — merge locally (auto_merge is on)"
		case p.AutoDeleteBranch:
			finish = "legacy — keep the branch (auto_merge is off)"
		default:
			finish = "legacy — keep branch and worktree (auto_merge and auto_delete_branch are off)"
		}
	} else if finish == models.FinishPR && p.PRDraft {
		finish = "pr (draft)"
	}
	lanes := p.MaxParallel
	if lanes < 1 {
		lanes = 1
	}
	rows := [][2]string{
		{"Finish action", finish},
		{"Base ref", or(p.BaseRef, "current HEAD")},
		{"Branch names", or(p.BranchTemplate, branchTemplateDefault(p))},
		{"Push remote", or(p.PushRemote, "origin")},
		{"PR target", or(p.PRBaseRepo, "the push remote's repository") + prBranchSuffix(p)},
		{"Worktrees", or(p.WorktreeRoot, ".watchfire/worktrees (inside the project)")},
		{"Setup command", or(p.SetupCommand, "none")},
		{"Parallel run-all", fmt.Sprintf("%d", lanes)},
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%-17s %s", r[0]+":", r[1]))
	}
	return out
}

func branchTemplateDefault(p *models.Project) string {
	if models.UsesManagedWorkspace(p, nil) {
		return config.DefaultBranchTemplate
	}
	return "watchfire/{number}"
}

func prBranchSuffix(p *models.Project) string {
	if p.PRBaseBranch != "" {
		return " @ " + p.PRBaseBranch
	}
	return ""
}
