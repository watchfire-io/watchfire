package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

var (
	importRepo     string
	importQuery    string
	importLabels   []string
	importAssignee string
	importState    string
	importLimit    int
	importAll      bool
	importReady    bool
	importComments bool
	importFinish   string
	importListOnly bool
)

var taskImportCmd = &cobra.Command{
	Use:   "import [issue-number...]",
	Short: "Create tasks from GitHub issues",
	Long: `Create tasks from GitHub issues (uses the gh CLI's login).

With issue numbers, imports exactly those:
  watchfire task import 412 415

Without numbers, lists the issues matching the filters and asks which to
import (or imports all of them with --all):
  watchfire task import --label bug --assignee @me
  watchfire task import --query "flaky test" --all

Issues are read from the project's PR base repository when one is set,
otherwise from the repository its push remote points at; --repo overrides.

Tasks are created as drafts unless --ready is given: issue text is written
by other people, so read it (or let wildfire's refine phase scope it)
before an agent acts on it. An issue that already has a task is skipped.
With the "pr" finish action the pull request closes the issue.`,
	RunE: runTaskImport,
}

func init() {
	f := taskImportCmd.Flags()
	f.StringVar(&importRepo, "repo", "", "Repository to read issues from (owner/name)")
	f.StringVar(&importQuery, "query", "", "Free-text search terms (GitHub issue search syntax)")
	f.StringSliceVar(&importLabels, "label", nil, "Only issues with this label (repeatable)")
	f.StringVar(&importAssignee, "assignee", "", "Only issues assigned to this login (@me for yourself)")
	f.StringVar(&importState, "state", "open", "Issue state: open, closed or all")
	f.IntVar(&importLimit, "limit", 30, "Maximum issues to list (1-100)")
	f.BoolVar(&importAll, "all", false, "Import every listed issue without asking")
	f.BoolVar(&importReady, "ready", false, "Create the tasks as ready instead of draft")
	f.BoolVar(&importComments, "comments", false, "Include the issue's comments in the task prompt")
	f.StringVar(&importFinish, "finish", "", "Finish action for the created tasks: "+strings.Join(models.FinishActions(), ", "))
	f.BoolVar(&importListOnly, "list", false, "Only list the matching issues; import nothing")
	taskImportCmd.SilenceUsage = true
	taskCmd.AddCommand(taskImportCmd)
}

func runTaskImport(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}
	if stepErr := models.ValidateFinishAction(importFinish, true); stepErr != nil {
		return stepErr
	}
	numbers, err := parseIssueNumbers(args)
	if err != nil {
		return err
	}
	project, err := config.LoadProject(projectPath)
	if err != nil || project == nil {
		return fmt.Errorf("failed to load project configuration")
	}

	if stepErr := EnsureDaemon(); stepErr != nil {
		return stepErr
	}
	conn, err := ConnectDaemon()
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if stepErr := requireAPILevel(conn, minSessionAPILevel); stepErr != nil {
		return stepErr
	}
	client := pb.NewTaskServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	if len(numbers) == 0 {
		list, listErr := client.ListGitHubIssues(ctx, &pb.ListGitHubIssuesRequest{
			ProjectId: project.ProjectID,
			Repo:      importRepo,
			Query:     importQuery,
			Labels:    importLabels,
			Assignee:  importAssignee,
			State:     importState,
			Limit:     int32(importLimit),
		})
		if listErr != nil {
			return fmt.Errorf("failed to list issues: %w", rpcErr(listErr))
		}
		if len(list.Issues) == 0 {
			fmt.Println(styleHint.Render(fmt.Sprintf("No matching issues in %s.", list.Repo)))
			return nil
		}
		fmt.Println(styleLabel.Render(fmt.Sprintf("Issues in %s:", list.Repo)))
		for _, line := range formatIssueRows(list.Issues) {
			fmt.Println(line)
		}
		if importListOnly {
			return nil
		}

		importable := importableNumbers(list.Issues)
		if len(importable) == 0 {
			fmt.Println(styleHint.Render("\nEvery listed issue already has a task."))
			return nil
		}
		switch {
		case importAll:
			numbers = importable
		case !term.IsTerminal(int(os.Stdin.Fd())):
			fmt.Println(styleHint.Render("\nNot importing: pass issue numbers, or --all to import every listed issue."))
			return nil
		default:
			fmt.Print("\nImport which? (numbers like 412,415-420, 'all', or Enter for none): ")
			answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			numbers, err = parseIssueSelection(answer, importable)
			if err != nil {
				return err
			}
			if len(numbers) == 0 {
				fmt.Println(styleHint.Render("Nothing imported."))
				return nil
			}
		}
	}

	status := "draft"
	if importReady {
		status = "ready"
	}
	resp, err := client.ImportGitHubIssues(ctx, &pb.ImportGitHubIssuesRequest{
		ProjectId:       project.ProjectID,
		Repo:            importRepo,
		Numbers:         numbers,
		Status:          status,
		IncludeComments: importComments,
		Finish:          importFinish,
	})
	if resp != nil && len(resp.Tasks) > 0 {
		plural := "s"
		if len(resp.Tasks) == 1 {
			plural = ""
		}
		fmt.Println()
		fmt.Println(styleSuccess.Render(fmt.Sprintf("Imported %d issue%s from %s as %s task%s:", len(resp.Tasks), plural, resp.Repo, status, plural)))
		for _, t := range resp.Tasks {
			fmt.Printf("  %s  %s  %s\n", styleHint.Render(fmt.Sprintf("#%04d", t.TaskNumber)),
				styleHint.Render(fmt.Sprintf("issue #%d", t.GetSource().GetNumber())), t.Title)
		}
	}
	if resp != nil && len(resp.Skipped) > 0 {
		fmt.Println(styleHint.Render(fmt.Sprintf("Skipped (already imported): %s", joinIssueNumbers(resp.Skipped))))
	}
	if err != nil {
		return fmt.Errorf("import stopped: %w", rpcErr(err))
	}
	if resp != nil && len(resp.Tasks) > 0 && status == "draft" {
		fmt.Println(styleHint.Render("\nReview the drafts, mark them ready, then run 'watchfire run all' (add --parallel N to work on several at once)."))
	}
	return nil
}

// parseIssueNumbers accepts "412", "#412" and full issue URLs.
func parseIssueNumbers(args []string) ([]int32, error) {
	out := make([]int32, 0, len(args))
	for _, a := range args {
		raw := strings.TrimSpace(a)
		if i := strings.LastIndex(raw, "/issues/"); i >= 0 {
			raw = raw[i+len("/issues/"):]
		}
		raw = strings.TrimPrefix(raw, "#")
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid issue number: %s", a)
		}
		out = append(out, int32(n))
	}
	return out, nil
}

// parseIssueSelection reads an interactive answer: "all", "none"/empty, or a
// comma/space separated list of numbers and ranges. Only numbers that were
// offered are accepted.
func parseIssueSelection(answer string, offered []int32) ([]int32, error) {
	answer = strings.ToLower(strings.TrimSpace(answer))
	switch answer {
	case "", "none", "n":
		return nil, nil
	case "all", "a":
		return append([]int32(nil), offered...), nil
	}
	allowed := map[int32]bool{}
	for _, n := range offered {
		allowed[n] = true
	}
	seen := map[int32]bool{}
	var out []int32
	add := func(n int32, strict bool) error {
		if !allowed[n] {
			if strict {
				return fmt.Errorf("#%d is not one of the listed, not-yet-imported issues", n)
			}
			return nil
		}
		if !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
		return nil
	}
	for _, part := range strings.FieldsFunc(answer, func(r rune) bool { return r == ',' || r == ' ' }) {
		part = strings.TrimPrefix(part, "#")
		if lo, hi, isRange := strings.Cut(part, "-"); isRange {
			a, errA := strconv.Atoi(strings.TrimPrefix(lo, "#"))
			b, errB := strconv.Atoi(strings.TrimPrefix(hi, "#"))
			if errA != nil || errB != nil || a <= 0 || b < a {
				return nil, fmt.Errorf("invalid range: %s", part)
			}
			// A range picks whatever was offered inside it.
			for n := a; n <= b; n++ {
				_ = add(int32(n), false)
			}
			continue
		}
		n, err := strconv.Atoi(part)
		if err != nil || n <= 0 {
			return nil, fmt.Errorf("invalid issue number: %s", part)
		}
		if err := add(int32(n), true); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func importableNumbers(issues []*pb.GitHubIssue) []int32 {
	var out []int32
	for _, is := range issues {
		if is.ImportedTaskNumber == 0 {
			out = append(out, is.Number)
		}
	}
	return out
}

// formatIssueRows renders the issue list as plain text.
func formatIssueRows(issues []*pb.GitHubIssue) []string {
	rows := make([]string, 0, len(issues))
	for _, is := range issues {
		row := fmt.Sprintf("  #%-6d %s", is.Number, is.Title)
		if len(is.Labels) > 0 {
			row += "  [" + strings.Join(is.Labels, ", ") + "]"
		}
		if is.ImportedTaskNumber > 0 {
			row += fmt.Sprintf("  (already task #%04d)", is.ImportedTaskNumber)
		}
		rows = append(rows, row)
	}
	return rows
}

func joinIssueNumbers(nums []int32) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(parts, ", ")
}
