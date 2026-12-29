package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/models"
)

var checksCmd = &cobra.Command{
	Use:   "checks",
	Short: "Show or change what finished work must pass before it is merged",
	Long: `Show or change the project's checks.

A check is a command, such as your test or lint command. When an agent finishes
a task, Watchfire brings the work up to date with the branch it lands on, runs
the checks in the task's worktree, and merges only if they pass. Otherwise the
agent gets the output and up to three attempts to fix it; after that the task
waits for you and the run goes on with the next one.

  watchfire checks suggest            what this repository's build files offer
  watchfire checks suggest --apply    use that
  watchfire checks add test "npm test"
  watchfire checks remove test
  watchfire checks set --reviewer codex --timeout 20
  watchfire checks result 12          how task 12 did

A project without checks merges finished work as it is.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		_, p, err := checksProject()
		if err != nil {
			return err
		}
		printChecks(p)
		return nil
	},
}

func checksProject() (string, *models.Project, error) {
	path, err := getProjectPath()
	if err != nil {
		return "", nil, err
	}
	p, err := config.LoadProject(path)
	if err != nil || p == nil {
		return "", nil, fmt.Errorf("failed to load project configuration")
	}
	return path, p, nil
}

func saveChecks(p *models.Project, c models.ProjectChecks, wf *project.Workflow) error {
	pwe, err := project.NewManager().UpdateProject(project.UpdateOptions{ProjectID: p.ProjectID, Checks: &c, Workflow: wf})
	if err != nil {
		return err
	}
	fmt.Println(styleSuccess.Render("Checks updated."))
	printChecks(pwe.Project)
	return nil
}

func printChecks(p *models.Project) {
	for _, line := range describeChecks(p) {
		fmt.Println(line)
	}
}

func describeChecks(p *models.Project) []string {
	c := p.ProjectChecks
	out := make([]string, 0, len(c.Checks)+5)
	if len(c.Checks) == 0 {
		out = append(out, "No checks: finished work is merged as it is. Try `watchfire checks suggest`.")
	}
	for _, ch := range c.Checks {
		out = append(out, fmt.Sprintf("%-12s %s", ch.Name, ch.Command))
	}
	out = append(out, "", fmt.Sprintf("%-12s %s per check", "Timeout:", c.Timeout()))
	reviewer := c.Reviewer
	if reviewer == "" {
		reviewer = "off"
	}
	out = append(out, fmt.Sprintf("%-12s %s", "Reviewer:", reviewer))
	if c.RunCommand != "" {
		out = append(out, fmt.Sprintf("%-12s %s", "Run command:", c.RunCommand))
	}
	return out
}

var checksSuggestApply bool

var checksSuggestCmd = &cobra.Command{
	Use:   "suggest",
	Short: "Suggest checks from the repository's build files",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		path, p, err := checksProject()
		if err != nil {
			return err
		}
		s := config.SuggestChecks(path)
		if len(s.Checks.Checks) == 0 {
			fmt.Println(`Found nothing to suggest. Add your own: watchfire checks add test "<command>"`)
			return nil
		}
		if !checksSuggestApply {
			for _, ch := range s.Checks.Checks {
				fmt.Printf("%-12s %s\n", ch.Name, ch.Command)
			}
			if s.SetupCommand != "" && p.SetupCommand == "" {
				fmt.Printf("\n%-12s %s (run once in each new worktree)\n", "Setup:", s.SetupCommand)
			}
			if len(p.Checks) > 0 {
				fmt.Println(styleHint.Render("\nUse them with --apply. That replaces the checks you have now."))
			} else {
				fmt.Println(styleHint.Render("\nUse them with --apply."))
			}
			return nil
		}
		c := p.ProjectChecks
		c.Checks = s.Checks.Checks
		if c.RunCommand == "" {
			c.RunCommand = s.Checks.RunCommand
		}
		var wf *project.Workflow
		if s.SetupCommand != "" && p.SetupCommand == "" {
			w := workflowOf(p)
			w.SetupCommand = s.SetupCommand
			wf = &w
			fmt.Println("Setup command: " + s.SetupCommand)
		}
		return saveChecks(p, c, wf)
	},
}

var checksAddCmd = &cobra.Command{
	Use:   "add <name> <command>",
	Short: "Add a check, or change the command of an existing one",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(_ *cobra.Command, args []string) error {
		_, p, err := checksProject()
		if err != nil {
			return err
		}
		c := p.ProjectChecks
		added := models.Check{Name: args[0], Command: strings.Join(args[1:], " ")}
		var list []models.Check
		replaced := false
		for _, ch := range c.Checks {
			if ch.Name == added.Name {
				ch, replaced = added, true
			}
			list = append(list, ch)
		}
		if !replaced {
			list = append(list, added)
		}
		c.Checks = list
		return saveChecks(p, c, nil)
	},
}

var checksRemoveCmd = &cobra.Command{
	Use:   "remove <name>",
	Short: "Remove a check",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		_, p, err := checksProject()
		if err != nil {
			return err
		}
		c := p.ProjectChecks
		var list []models.Check
		for _, ch := range c.Checks {
			if ch.Name != args[0] {
				list = append(list, ch)
			}
		}
		if len(list) == len(c.Checks) {
			return fmt.Errorf("there is no check named %q", args[0])
		}
		c.Checks = list
		return saveChecks(p, c, nil)
	},
}

var checksReviewer, checksRun string
var checksTimeout int

var checksSetCmd = &cobra.Command{
	Use:   "set",
	Short: "Set the reviewer, the timeout or the run command",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		_, p, err := checksProject()
		if err != nil {
			return err
		}
		c := p.ProjectChecks
		f := cmd.Flags()
		if !f.Changed("reviewer") && !f.Changed("timeout") && !f.Changed("run") {
			return fmt.Errorf("nothing to set: pass --reviewer, --timeout or --run")
		}
		if f.Changed("reviewer") {
			c.Reviewer = checksReviewer
		}
		if f.Changed("timeout") {
			c.CheckTimeout = checksTimeout
		}
		if f.Changed("run") {
			c.RunCommand = checksRun
		}
		return saveChecks(p, c, nil)
	},
}

var checksResultCmd = &cobra.Command{
	Use:   "result <task>",
	Short: "Show how a task's work did",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		path, _, err := checksProject()
		if err != nil {
			return err
		}
		n, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
		if err != nil {
			return fmt.Errorf("invalid task number: %s", args[0])
		}
		r, err := config.LoadVerifyResult(path, n)
		if err != nil {
			return err
		}
		if r == nil {
			fmt.Printf("Task #%04d has not been checked.\n", n)
			return nil
		}
		fmt.Print(describeResult(r))
		return nil
	},
}

func describeResult(r *models.VerifyResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Task #%04d: %s", r.TaskNumber, r.Status)
	if s := r.Summary(); s != "" {
		b.WriteString(" — " + s)
	}
	switch {
	case r.Attempt == 2:
		b.WriteString(" (after 1 fix)")
	case r.Attempt > 2:
		fmt.Fprintf(&b, " (after %d fixes)", r.Attempt-1)
	}
	b.WriteString("\n")
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "  %-9s %s  %s\n", strings.ReplaceAll(c.Status, "_", " "), c.Name, shortDuration(c.DurationMs))
		if c.Status == models.CheckFailed || c.Status == models.CheckTimedOut {
			b.WriteString("\n" + indent(c.Output) + "\n\n")
		}
	}
	if v := r.Review; v != nil {
		if v.Error != "" {
			fmt.Fprintf(&b, "  not reviewed: %s (%s)\n", v.Error, v.Agent)
		} else {
			fmt.Fprintf(&b, "  review by %s: %s\n\n%s\n", v.Agent, v.Status, indent(v.Text))
		}
	}
	return b.String()
}

func shortDuration(ms int64) time.Duration {
	d := time.Duration(ms) * time.Millisecond
	if d >= time.Second {
		d = d.Round(100 * time.Millisecond)
	}
	return d
}

func indent(s string) string { return "    " + strings.ReplaceAll(s, "\n", "\n    ") }

func init() {
	checksSuggestCmd.Flags().BoolVar(&checksSuggestApply, "apply", false, "Use the suggested checks")
	checksSetCmd.Flags().StringVar(&checksReviewer, "reviewer", "", `Agent that reviews the diff before it is merged, e.g. "codex" ("" = no review)`)
	checksSetCmd.Flags().IntVar(&checksTimeout, "timeout", 0, "Minutes one check may take (0 = 15)")
	checksSetCmd.Flags().StringVar(&checksRun, "run", "", "Command that starts the app, for trying work out")
	checksCmd.AddCommand(checksSuggestCmd, checksAddCmd, checksRemoveCmd, checksSetCmd, checksResultCmd)
	for _, c := range checksCmd.Commands() {
		c.SilenceUsage = true
	}
	rootCmd.AddCommand(checksCmd)
}
