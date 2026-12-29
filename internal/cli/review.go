package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/review"
	pb "github.com/watchfire-io/watchfire/proto"
)

// minReviewAPILevel is the daemon that serves the Inbox and reviews.
const minReviewAPILevel = 12

var inboxHere bool

var inboxCmd = &cobra.Command{
	Use:   "inbox",
	Short: "Show what waits for you, in every project",
	Long: `Show what waits for you: agents that ask something, work that did not pass
its checks or could not be merged, and results you have not looked at yet.

Open one with "watchfire review <task>" in its project.`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, _ []string) error {
		env, err := openReviewEnv(inboxHere)
		if err != nil {
			return err
		}
		defer func() { _ = env.conn.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := pb.NewReviewServiceClient(env.conn).ListInbox(ctx, &pb.ListInboxRequest{ProjectId: env.projectID})
		if err != nil {
			return rpcErr(err)
		}
		fmt.Print(describeInbox(resp))
		return nil
	},
}

var reviewDiff, reviewAll bool

var reviewCmd = &cobra.Command{
	Use:   "review <task>",
	Short: "Look at a task's work and decide what happens to it",
	Long: `Look at a task's work and decide what happens to it.

  watchfire review 12                     where it stands and how its checks did
  watchfire review 12 --diff              and what it changed
  watchfire review done 12 13             you have seen these
  watchfire review done --all             you have seen every result of this project
  watchfire review changes 12 "Use cents" send it back to an agent
  watchfire review undo 12                take its merge back out
  watchfire review run 12                 start the app on its work

In the terminal interface, "v" opens the Inbox of all projects, and a review
takes comments on single lines.`,
	Args:         cobra.ExactArgs(1),
	SilenceUsage: true,
	RunE: func(_ *cobra.Command, args []string) error {
		return withReview(args[0], func(ctx context.Context, env *sessionEnv, id *pb.TaskId) error {
			r, err := pb.NewReviewServiceClient(env.conn).GetReview(ctx, id)
			if err != nil {
				return rpcErr(err)
			}
			d, diffErr := pb.NewInsightsServiceClient(env.conn).GetTaskDiff(ctx, &pb.GetTaskDiffRequest{ProjectId: id.ProjectId, TaskNumber: id.TaskNumber})
			fmt.Print(describeReview(r, d, reviewDiff))
			if diffErr != nil {
				return fmt.Errorf("could not load the changes: %w", rpcErr(diffErr))
			}
			return nil
		})
	},
}

var reviewDoneCmd = &cobra.Command{
	Use:   "done [task...]",
	Short: "Mark results as reviewed",
	RunE: func(_ *cobra.Command, args []string) error {
		if reviewAll == (len(args) > 0) {
			return errors.New("say which tasks, or --all")
		}
		env, err := openReviewEnv(true)
		if err != nil {
			return err
		}
		defer func() { _ = env.conn.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		client := pb.NewReviewServiceClient(env.conn)
		var numbers []int32
		for _, a := range args {
			n, stepErr := parseTaskNumber(a)
			if stepErr != nil {
				return stepErr
			}
			numbers = append(numbers, n)
		}
		if reviewAll {
			resp, stepErr := client.ListInbox(ctx, &pb.ListInboxRequest{ProjectId: env.projectID})
			if stepErr != nil {
				return rpcErr(stepErr)
			}
			for _, it := range resp.Items {
				if it.Kind == "review" {
					numbers = append(numbers, it.Task.TaskNumber)
				}
			}
			if len(numbers) == 0 {
				fmt.Println("Nothing to review.")
				return nil
			}
		}
		resp, err := client.SetReviewed(ctx, &pb.SetReviewedRequest{ProjectId: env.projectID, TaskNumbers: numbers, Reviewed: true})
		if err != nil {
			return rpcErr(err)
		}
		for _, t := range resp.Tasks {
			fmt.Printf("#%04d reviewed\n", t.TaskNumber)
		}
		return nil
	},
}

var reviewUndoCmd = &cobra.Command{
	Use:   "undo <task>",
	Short: "Undo a task's merge with a new commit",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return withReview(args[0], func(ctx context.Context, env *sessionEnv, id *pb.TaskId) error {
			if _, err := pb.NewReviewServiceClient(env.conn).UndoMerge(ctx, id); err != nil {
				return rpcErr(err)
			}
			fmt.Println(styleSuccess.Render(fmt.Sprintf("The merge of #%04d was undone.", id.TaskNumber)))
			return nil
		})
	},
}

var reviewChangesCmd = &cobra.Command{
	Use:   "changes <task> <what should change>",
	Short: "Send a task's work back to an agent",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(_ *cobra.Command, args []string) error {
		return withReview(args[0], func(ctx context.Context, env *sessionEnv, id *pb.TaskId) error {
			resp, err := pb.NewReviewServiceClient(env.conn).RequestChanges(ctx, &pb.RequestChangesRequest{
				Meta: &pb.RequestMeta{Origin: "cli"}, ProjectId: id.ProjectId, TaskNumber: id.TaskNumber, Message: strings.Join(args[1:], " "),
			})
			if err != nil {
				return rpcErr(err)
			}
			fmt.Println(styleSuccess.Render(review.SentText(resp) + "."))
			return nil
		})
	},
}

var reviewRunCmd = &cobra.Command{
	Use:   "run <task>",
	Short: "Start the app on a task's work; Ctrl+C stops it",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		return withReview(args[0], func(ctx context.Context, env *sessionEnv, id *pb.TaskId) error {
			client := pb.NewReviewServiceClient(env.conn)
			app, err := client.StartApp(ctx, id)
			if err != nil {
				return rpcErr(err)
			}
			stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
			defer cancel()
			fmt.Println(app.Command)
			url := ""
			for {
				if app.State != "running" {
					fmt.Println(strings.TrimRight(ansi.Strip(app.Output), "\n"))
					return fmt.Errorf("the app ended with code %d", app.ExitCode)
				}
				if app.Url != url {
					url = app.Url
					fmt.Printf("Running at %s. Ctrl+C stops it.\n", url)
				}
				select {
				case <-stop.Done():
					end, cancelEnd := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancelEnd()
					_, stepErr := client.StopApp(end, id)
					fmt.Println("\nStopped.")
					return rpcErr(stepErr)
				case <-time.After(time.Second):
				}
				poll, cancelPoll := context.WithTimeout(context.Background(), 10*time.Second)
				app, err = client.GetApp(poll, id)
				cancelPoll()
				if err != nil {
					return rpcErr(err)
				}
			}
		})
	},
}

func openReviewEnv(needProject bool) (*sessionEnv, error) {
	env, err := openSessionEnv(needProject)
	if err != nil {
		return nil, err
	}
	if err := requireAPILevel(env.conn, minReviewAPILevel); err != nil {
		_ = env.conn.Close()
		return nil, err
	}
	return env, nil
}

func parseTaskNumber(s string) (int32, error) {
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "#"), 10, 32)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("invalid task number: %s", s)
	}
	return int32(n), nil
}

func withReview(task string, do func(context.Context, *sessionEnv, *pb.TaskId) error) error {
	n, err := parseTaskNumber(task)
	if err != nil {
		return err
	}
	env, err := openReviewEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return do(ctx, env, &pb.TaskId{ProjectId: env.projectID, TaskNumber: n})
}

func describeInbox(inbox *pb.Inbox) string {
	var b strings.Builder
	items := inbox.GetItems()
	if len(items) == 0 {
		b.WriteString("Nothing is waiting for you.\n")
	}
	group := ""
	for _, it := range items {
		title := "To review"
		if it.NeedsYou {
			title = "Needs you"
		}
		if title != group {
			if group != "" {
				b.WriteString("\n")
			}
			group = title
			b.WriteString(styleLabel.Render(title) + "\n")
		}
		where := it.ProjectName
		if n := it.GetTask().GetTaskNumber(); n > 0 {
			where += fmt.Sprintf(" #%04d", n)
		}
		fmt.Fprintf(&b, "  %-22s %s\n  %-22s %s\n", where, ansi.Strip(review.OneLine(it.Title)), "",
			styleHint.Render(ansi.Truncate(ansi.Strip(review.ItemText(it)), 100, "…")))
	}
	describeProjects(&b, inbox.GetProjects())
	return b.String()
}

// describeProjects says what goes on besides, and what to do next.
func describeProjects(b *strings.Builder, projects []*pb.InboxProject) {
	if len(projects) == 0 {
		b.WriteString("Add a project first: run `watchfire init` in its folder.\n")
		return
	}
	b.WriteString("\n" + styleLabel.Render("Projects") + "\n")
	canRun, empty, unchecked := false, false, false
	for _, p := range projects {
		fmt.Fprintf(b, "  %-22s %s\n", ansi.Strip(p.Name), review.ProjectLine(p))
		for _, r := range p.Running {
			what := "Working on"
			if r.Checking {
				what = "Checking"
			}
			fmt.Fprintf(b, "  %-22s %s\n", "", styleHint.Render(ansi.Truncate(what+" "+ansi.Strip(review.OneLine(r.Title)), 100, "…")))
		}
		canRun = canRun || (len(p.Running) == 0 && p.Ready > p.Blocked)
		empty = empty || p.Tasks == 0
		unchecked = unchecked || !p.HasChecks
	}
	var next []string
	if empty {
		next = append(next, `watchfire task quick                write tasks, one per line`)
	}
	if canRun {
		next = append(next, `watchfire run all                   run a project's ready tasks`)
	}
	if unchecked {
		next = append(next, `watchfire checks suggest --apply    test work before it is merged`)
	}
	if len(next) > 0 {
		b.WriteString("\n" + styleLabel.Render("Next, in a project's folder") + "\n  " + strings.Join(next, "\n  ") + "\n")
	}
}

// reviewOffers says how each action is done from the command line.
var reviewOffers = map[review.Action]string{
	review.Reviewed:    "watchfire review done %d",
	review.Dismiss:     "watchfire review done %d",
	review.Changes:     `watchfire review changes %d "<what should change>"`,
	review.Undo:        "watchfire review undo %d",
	review.Merge:       "watchfire session finish %d --merge",
	review.MergeAnyway: "watchfire session finish %d --merge   (although it did not pass)",
	review.Discard:     "watchfire session finish %d --discard",
}

func describeReview(r *pb.Review, d *pb.FileDiffSet, withDiff bool) string {
	var b strings.Builder
	t, st := r.Task, review.StateOf(r)
	fmt.Fprintf(&b, "#%04d %s\n%s\n", t.TaskNumber, t.Title, st.Headline)
	if st.Problem != "" {
		b.WriteString(indent(strings.TrimSpace(ansi.Strip(st.Problem))) + "\n")
	}
	if t.PrUrl != "" {
		b.WriteString(t.PrUrl + "\n")
	}
	if v := r.Verify; v != nil && (len(v.Checks) > 0 || v.Review != nil) {
		b.WriteString("\n" + styleLabel.Render("Checks") + "\n")
		for _, c := range v.Checks {
			fmt.Fprintf(&b, "  %-9s %s  %s\n", strings.ReplaceAll(c.Status, "_", " "), c.Name, shortDuration(c.DurationMs))
		}
		if rv := v.Review; rv != nil {
			fmt.Fprintf(&b, "  %-9s review by %s\n", rv.Status, rv.Agent)
		}
		if v.Status == "failed" {
			b.WriteString(styleHint.Render(fmt.Sprintf("  Output: watchfire checks result %d", t.TaskNumber)) + "\n")
		}
	}
	if d != nil {
		fmt.Fprintf(&b, "\n%s  +%d -%d\n", styleLabel.Render("Changes"), d.TotalAdditions, d.TotalDeletions)
		for _, f := range d.Files {
			b.WriteString("  " + f.Path + "\n")
			if withDiff {
				writeDiff(&b, f)
			}
		}
		if len(d.Files) == 0 {
			b.WriteString("  No files were changed.\n")
		}
	}
	var offers []string
	for _, a := range st.Actions {
		if a == review.Undo && r.UndoBlocked != "" {
			continue
		}
		if o := reviewOffers[a]; o != "" {
			offers = append(offers, fmt.Sprintf("  "+o, t.TaskNumber))
		}
	}
	if r.RunCommand != "" && r.RunBlocked == "" {
		offers = append(offers, fmt.Sprintf("  watchfire review run %d", t.TaskNumber))
	}
	if len(offers) > 0 {
		b.WriteString("\n" + strings.Join(offers, "\n") + "\n")
	}
	return b.String()
}

func writeDiff(b *strings.Builder, f *pb.FileDiff) {
	for _, h := range f.Hunks {
		fmt.Fprintf(b, "    @@ line %d %s\n", h.NewStart, h.Header)
		for _, l := range h.Lines {
			sign, text := " ", ansi.Strip(l.Text)
			switch l.Kind {
			case pb.DiffLine_ADD:
				b.WriteString("    " + styleSuccess.Render("+"+text) + "\n")
				continue
			case pb.DiffLine_DEL:
				b.WriteString("    " + styleError.Render("-"+text) + "\n")
				continue
			}
			b.WriteString("    " + sign + text + "\n")
		}
	}
	b.WriteString("\n")
}

func init() {
	inboxCmd.Flags().BoolVar(&inboxHere, "here", false, "Only this project")
	reviewCmd.Flags().BoolVar(&reviewDiff, "diff", false, "Show the changes themselves")
	reviewDoneCmd.Flags().BoolVar(&reviewAll, "all", false, "Every result of this project that is waiting to be reviewed")
	reviewCmd.AddCommand(reviewDoneCmd, reviewUndoCmd, reviewChangesCmd, reviewRunCmd)
	for _, c := range reviewCmd.Commands() {
		c.SilenceUsage = true
	}
	rootCmd.AddCommand(inboxCmd, reviewCmd)
}
