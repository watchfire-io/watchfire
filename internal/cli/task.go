package cli

import (
	"bufio"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
)

var taskCmd = &cobra.Command{
	Use:   "task",
	Short: "Manage tasks",
	Long:  `Manage tasks for the current project.`,
}

var taskListDeleted bool

var taskListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List tasks",
	RunE:    runTaskList,
}

var taskAddCmd = &cobra.Command{
	Use:   "add",
	Short: "Add a new task",
	RunE:  runTaskAdd,
}

var taskEditCmd = &cobra.Command{
	Use:   "[task-number]",
	Short: "Edit a task",
	Args:  cobra.ExactArgs(1),
	RunE:  runTaskEdit,
}

var taskDeleteCmd = &cobra.Command{
	Use:     "delete [task-number]",
	Aliases: []string{"rm"},
	Short:   "Soft delete a task",
	Args:    cobra.ExactArgs(1),
	RunE:    runTaskDelete,
}

var taskRestoreCmd = &cobra.Command{
	Use:   "restore [task-number]",
	Short: "Restore a soft-deleted task",
	Args:  cobra.ExactArgs(1),
	RunE:  runTaskRestore,
}

func init() {
	taskListCmd.Flags().BoolVar(&taskListDeleted, "deleted", false, "Show soft-deleted tasks")

	taskCmd.AddCommand(taskAddCmd)
	taskCmd.AddCommand(taskDeleteCmd)
	taskCmd.AddCommand(taskEditCmd)
	taskCmd.AddCommand(taskListCmd)
	taskCmd.AddCommand(taskRestoreCmd)
}

func getProjectPath() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}

	if !config.ProjectExists(cwd) {
		return "", fmt.Errorf("not a Watchfire project. Run 'watchfire init' first")
	}

	// Self-heal: ensure project is in the global index
	if err := config.EnsureProjectRegistered(cwd); err != nil {
		return "", fmt.Errorf("failed to register project: %w", err)
	}

	return cwd, nil
}

func runTaskList(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}

	if taskListDeleted {
		return runTaskListDeleted(projectPath)
	}

	mgr := task.NewManager()
	tasks, err := mgr.ListTasks(projectPath, task.ListOptions{
		IncludeDeleted: false,
	})
	if err != nil {
		return err
	}

	if len(tasks) == 0 {
		fmt.Println(styleHint.Render("No tasks. Run 'watchfire task add' to create one."))
		printMalformedTaskWarning(projectPath)
		return nil
	}

	// Group by status
	groups := map[models.TaskStatus][]*models.Task{
		models.TaskStatusDraft: {},
		models.TaskStatusReady: {},
		models.TaskStatusDone:  {},
	}

	// v11 — sessions started by hand are not queue work; they get their
	// own group so the Draft/Ready/Done queue reads as it always did.
	var sessions []*models.Task
	for _, t := range tasks {
		if t.IsSession() {
			sessions = append(sessions, t)
			continue
		}
		groups[t.Status] = append(groups[t.Status], t)
	}

	// Print groups
	printTaskGroup(badgeReady.Render("Sessions"), sessions)
	printTaskGroup(badgeDraft.Render("Draft"), groups[models.TaskStatusDraft])
	printTaskGroup(badgeReady.Render("Ready"), groups[models.TaskStatusReady])
	printTaskGroup(badgeDone.Render("Done"), groups[models.TaskStatusDone])

	printMalformedTaskWarning(projectPath)

	return nil
}

// printMalformedTaskWarning surfaces any task files that exist on disk but
// failed to load (e.g. an unquoted `title:` with a literal `: `). Without this
// the file would be silently invisible — the loader drops it with only a
// daemon log line. Best-effort: a scan error is itself just a hint.
func printMalformedTaskWarning(projectPath string) {
	malformed, err := config.LoadMalformedTasks(projectPath)
	if err != nil || len(malformed) == 0 {
		return
	}

	fmt.Println()
	fmt.Println(styleWarn.Render(fmt.Sprintf("⚠ %d task file(s) failed to load and are NOT scheduled:", len(malformed))))
	for _, mf := range malformed {
		fmt.Printf("  %s  %s\n", styleHint.Render(mf.FileName), mf.Error)
	}
	fmt.Println(styleHint.Render("  Fix the YAML (single-quote any title containing ': '), or recreate via 'watchfire task add'."))
}

func runTaskListDeleted(projectPath string) error {
	tasks, err := config.LoadDeletedTasks(projectPath)
	if err != nil {
		return err
	}

	if len(tasks) == 0 {
		fmt.Println(styleHint.Render("No deleted tasks."))
		return nil
	}

	// Canonical order: newest first.
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].TaskNumber > tasks[j].TaskNumber
	})

	fmt.Println(styleLabel.Render("Deleted Tasks:"))
	for _, t := range tasks {
		fmt.Printf("  %s  %s\n", styleHint.Render(fmt.Sprintf("#%04d", t.TaskNumber)), t.Title)
	}

	return nil
}

func runTaskAdd(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}

	fmt.Println(styleBrand.Render("Creating new task"))
	fmt.Println()

	reader := bufio.NewReader(os.Stdin)

	// Prompt for title
	fmt.Print("Title: ")
	title, _ := reader.ReadString('\n')
	title = strings.TrimSpace(title)
	if title == "" {
		return fmt.Errorf("title is required")
	}

	// Prompt for prompt
	fmt.Print("Prompt (optional): ")
	prompt, _ := reader.ReadString('\n')
	prompt = strings.TrimSpace(prompt)

	// Prompt for acceptance criteria (optional)
	fmt.Print("Acceptance criteria (optional): ")
	criteria, _ := reader.ReadString('\n')
	criteria = strings.TrimSpace(criteria)

	// Prompt for status
	fmt.Print("Status [draft/ready] (draft): ")
	statusStr, _ := reader.ReadString('\n')
	statusStr = strings.TrimSpace(strings.ToLower(statusStr))
	if statusStr == "" {
		statusStr = "draft"
	}
	if statusStr != "draft" && statusStr != "ready" {
		return fmt.Errorf("status must be 'draft' or 'ready'")
	}

	mgr := task.NewManager()
	t, err := mgr.CreateTask(projectPath, task.CreateOptions{
		Title:              title,
		Prompt:             prompt,
		AcceptanceCriteria: criteria,
		Status:             statusStr,
	})
	if err != nil {
		return err
	}

	fmt.Println()
	fmt.Println(styleSuccess.Render(fmt.Sprintf("Task #%04d created successfully!", t.TaskNumber)))
	return nil
}

func runTaskEdit(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}

	taskNum, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid task number: %s", args[0])
	}

	mgr := task.NewManager()
	t, err := mgr.GetTask(projectPath, taskNum)
	if err != nil {
		return err
	}

	fmt.Println(styleBrand.Render(fmt.Sprintf("Editing task #%04d", taskNum)))
	fmt.Println()

	reader := bufio.NewReader(os.Stdin)

	// Edit title
	fmt.Printf("Title [%s]: ", t.Title)
	title, _ := reader.ReadString('\n')
	title = strings.TrimSpace(title)

	// Edit prompt
	fmt.Printf("Prompt [%s]: ", truncate(t.Prompt, 50))
	prompt, _ := reader.ReadString('\n')
	prompt = strings.TrimSpace(prompt)

	// Edit acceptance criteria
	fmt.Printf("Acceptance criteria [%s]: ", truncate(t.AcceptanceCriteria, 50))
	criteria, _ := reader.ReadString('\n')
	criteria = strings.TrimSpace(criteria)

	// Edit status
	fmt.Printf("Status [%s]: ", t.Status)
	statusStr, _ := reader.ReadString('\n')
	statusStr = strings.TrimSpace(strings.ToLower(statusStr))

	// Build update options
	opts := task.UpdateOptions{TaskNumber: taskNum}

	if title != "" {
		opts.Title = &title
	}
	if prompt != "" {
		opts.Prompt = &prompt
	}
	if criteria != "" {
		opts.AcceptanceCriteria = &criteria
	}
	if statusStr != "" {
		if statusStr != "draft" && statusStr != "ready" && statusStr != "done" {
			return fmt.Errorf("status must be 'draft', 'ready', or 'done'")
		}
		opts.Status = &statusStr
	}

	_, err = mgr.UpdateTask(projectPath, opts)
	if err != nil {
		return err
	}

	fmt.Println(styleSuccess.Render(fmt.Sprintf("Task #%04d updated.", taskNum)))
	return nil
}

func runTaskDelete(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}

	taskNum, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid task number: %s", args[0])
	}

	mgr := task.NewManager()
	_, err = mgr.DeleteTask(projectPath, taskNum)
	if err != nil {
		return err
	}

	fmt.Printf("Task #%04d deleted. Use 'watchfire task restore %d' to restore.\n", taskNum, taskNum)
	return nil
}

func runTaskRestore(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}

	taskNum, err := strconv.Atoi(args[0])
	if err != nil {
		return fmt.Errorf("invalid task number: %s", args[0])
	}

	mgr := task.NewManager()
	_, err = mgr.RestoreTask(projectPath, taskNum)
	if err != nil {
		return err
	}

	fmt.Printf("Task #%04d restored.\n", taskNum)
	return nil
}

func printTaskGroup(name string, tasks []*models.Task) {
	if len(tasks) == 0 {
		return
	}

	// Canonical order: newest first.
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].TaskNumber > tasks[j].TaskNumber
	})

	fmt.Printf("\n%s (%d):\n", name, len(tasks))
	for _, t := range tasks {
		status := ""
		if t.Status == models.TaskStatusDone {
			if t.Success != nil && *t.Success {
				status = " ✓"
			} else {
				status = " ✗"
			}
		}
		num := styleHint.Render(fmt.Sprintf("#%04d", t.TaskNumber))
		fmt.Printf("  %s  %s%s%s\n", num, t.Title, status, taskAnnotations(t))
	}
}

// taskAnnotations returns the v11 extras shown after a task's title: the
// issue it was imported from, a pending finish choice, the PR it became.
// Empty for a v10 task, so the list is unchanged for projects that use
// none of it.
func taskAnnotations(t *models.Task) string {
	var parts []string
	if t.Source != nil && t.Source.Number > 0 {
		parts = append(parts, fmt.Sprintf("issue #%d", t.Source.Number))
	}
	if t.Status != models.TaskStatusDone && len(t.DependsOn) > 0 {
		deps := make([]string, 0, len(t.DependsOn))
		for _, n := range t.DependsOn {
			deps = append(deps, fmt.Sprintf("#%04d", n))
		}
		parts = append(parts, "after "+strings.Join(deps, ", "))
	}
	switch t.VerifyState {
	case models.VerifyChecking:
		parts = append(parts, "checking")
	case models.VerifyFixing:
		parts = append(parts, fmt.Sprintf("fixing, attempt %d", t.VerifyAttempts))
	}
	switch {
	case t.VerifyState == models.VerifyFailed:
		parts = append(parts, "waits for you — "+t.FinishError)
	case t.FinishState == models.FinishStatePending && t.FinishError != "":
		parts = append(parts, "needs finish — "+t.FinishError)
	case t.FinishState == models.FinishStatePending:
		parts = append(parts, "needs finish")
	case t.IsSession() && t.Status != models.TaskStatusDone:
		parts = append(parts, "open — see 'watchfire session list'")
	case t.PRURL != "":
		parts = append(parts, t.PRURL)
		if st := prStatusWords(t); st != "" {
			parts = append(parts, st)
		}
	case t.FinishedWith != "" && t.FinishedWith != models.FinishMerge:
		parts = append(parts, strings.ReplaceAll(t.FinishedWith, "_", " "))
	}
	if len(parts) == 0 {
		return ""
	}
	return styleHint.Render("  (" + strings.Join(parts, "; ") + ")")
}

// prStatusWords summarizes a tracked pull request: "open, checks failing,
// changes requested". Empty until the daemon has read the PR once.
func prStatusWords(t *models.Task) string {
	var w []string
	if t.PRState != "" {
		w = append(w, t.PRState)
	}
	if t.HasOpenPR() {
		if t.PRChecks != "" {
			w = append(w, "checks "+t.PRChecks)
		}
		if t.PRReview != "" {
			w = append(w, strings.ReplaceAll(t.PRReview, "_", " "))
		}
	}
	return strings.Join(w, ", ")
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-3] + "..."
}
