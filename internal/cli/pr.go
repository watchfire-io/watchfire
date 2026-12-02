package cli

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	pb "github.com/watchfire-io/watchfire/proto"
)

var prCmd = &cobra.Command{
	Use:   "pr",
	Short: "Follow the pull requests Watchfire opened and fix what they need",
	Long: `Follow the pull requests Watchfire opened for this project.

Watchfire keeps an eye on each open pull request — its state, its checks
and its reviews — through the gh CLI, read-only, every few minutes.

  watchfire pr list          re-read them now and show where each stands
  watchfire pr fix 7         open a session on task 7's PR branch with the
                             failing checks and review comments as its prompt

A follow-up session works on the pull request's own branch. Nothing is
pushed until you finish it:  watchfire session finish <n> --push`,
}

var (
	prListCached bool
	prFixAgent   string
	prFixDetach  bool
)

var prListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls", "status"},
	Short:   "Show the state, checks and reviews of this project's pull requests",
	RunE:    runPRList,
}

var prFixCmd = &cobra.Command{
	Use:     "fix <task-number> [instruction]",
	Aliases: []string{"follow-up"},
	Short:   "Open a session on a pull request's branch to address checks and reviews",
	Long: `Open a session on the branch of a task's open pull request.

The session's prompt is built from the pull request's failing checks and
review comments; anything you add after the task number is put first as
your own instruction. Finish it with "watchfire session finish <n> --push"
to update the pull request.`,
	Args: cobra.MinimumNArgs(1),
	RunE: runPRFix,
}

func init() {
	prListCmd.Flags().BoolVar(&prListCached, "cached", false, "Show the last known status without asking GitHub")
	prFixCmd.Flags().StringVar(&prFixAgent, "agent", "", "Agent backend for the follow-up (default: the original task's)")
	prFixCmd.Flags().BoolVar(&prFixDetach, "detach", false, "Start the follow-up without attaching the terminal")
	prFixCmd.Flags().StringVar(&sandboxOverride, "sandbox", "", "Sandbox backend: auto, seatbelt, landlock, bwrap, none")
	prFixCmd.Flags().BoolVar(&noSandbox, "no-sandbox", false, "Disable sandboxing for this session")
	for _, c := range []*cobra.Command{prListCmd, prFixCmd} {
		c.SilenceUsage = true
	}
	prCmd.AddCommand(prListCmd, prFixCmd)
	rootCmd.AddCommand(prCmd)
}

func runPRList(cmd *cobra.Command, args []string) error {
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	var tasks []*pb.Task
	if prListCached {
		list, listErr := pb.NewTaskServiceClient(env.conn).ListTasks(ctx, &pb.ListTasksRequest{ProjectId: env.projectID})
		if listErr != nil {
			return rpcErr(listErr)
		}
		for _, t := range list.Tasks {
			if t.PrUrl != "" {
				tasks = append(tasks, t)
			}
		}
	} else {
		list, refreshErr := env.sessions.RefreshPullRequests(ctx, &pb.ProjectId{ProjectId: env.projectID})
		if refreshErr != nil {
			return fmt.Errorf("%w\n(use --cached to see the last known status)", rpcErr(refreshErr))
		}
		tasks = list.Tasks
	}
	if len(tasks) == 0 {
		fmt.Println(styleHint.Render("No pull requests yet. Finish a task with the \"pr\" action to open one."))
		return nil
	}
	for _, line := range formatPRRows(tasks) {
		fmt.Println(line)
	}
	return nil
}

// formatPRRows renders the pull request table as plain text, the ones that
// need the user first.
func formatPRRows(tasks []*pb.Task) []string {
	sorted := append([]*pb.Task(nil), tasks...)
	rank := func(t *pb.Task) int {
		switch {
		case t.PrNeedsAttention:
			return 0
		case t.PrState == "open" || t.PrState == "draft" || t.PrState == "":
			return 1
		}
		return 2
	}
	for i := 1; i < len(sorted); i++ { // small, stable insertion sort
		for j := i; j > 0 && rank(sorted[j]) < rank(sorted[j-1]); j-- {
			sorted[j], sorted[j-1] = sorted[j-1], sorted[j]
		}
	}
	rows := []string{fmt.Sprintf("%-6s  %-7s  %-7s  %-9s  %-17s  %s", "TASK", "PR", "STATE", "CHECKS", "REVIEW", "TITLE")}
	for _, t := range sorted {
		pr := "-"
		if t.PrNumber > 0 {
			pr = "#" + strconv.Itoa(int(t.PrNumber))
		}
		rows = append(rows, fmt.Sprintf("#%04d   %-7s  %-7s  %-9s  %-17s  %s",
			t.TaskNumber, pr, dashIfEmpty(t.PrState), dashIfEmpty(t.PrChecks),
			dashIfEmpty(strings.ReplaceAll(t.PrReview, "_", " ")), t.Title))
		rows = append(rows, "        "+t.PrUrl)
	}
	return rows
}

func runPRFix(cmd *cobra.Command, args []string) error {
	n, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
	if err != nil || n <= 0 {
		return fmt.Errorf("invalid task number: %s", args[0])
	}
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	req := &pb.StartFollowUpRequest{
		ProjectId:  env.projectID,
		TaskNumber: int32(n),
		Prompt:     strings.TrimSpace(strings.Join(args[1:], " ")),
		Agent:      prFixAgent,
		Sandbox:    sessionSandbox(),
	}
	if cols, rows, sizeErr := term.GetSize(int(os.Stdin.Fd())); sizeErr == nil {
		req.Rows, req.Cols = int32(rows), int32(cols)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	sess, err := env.sessions.StartFollowUp(ctx, req)
	if err != nil {
		return fmt.Errorf("could not start the follow-up: %w", rpcErr(err))
	}
	printSessionStarted(sess)
	fmt.Println(styleHint.Render(fmt.Sprintf(
		"  When it is done:  watchfire session finish %d --push   (updates the pull request)", sess.TaskNumber)))
	if prFixDetach {
		return nil
	}
	return attachSession(env, sess)
}
