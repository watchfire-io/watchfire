package cli

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/watchfire-io/watchfire/internal/daemon/task"
	pb "github.com/watchfire-io/watchfire/proto"
)

var runCmd = &cobra.Command{
	Use:   "run [task-number|all]",
	Short: "Start an agent session",
	Long: `Start an agent session in the current project.

Without arguments, starts in chat mode.
With a task number, runs the agent on that specific task.
With "all", runs all ready tasks in sequence.

  --parallel N   with "all": work through the queue in N sessions at once,
                 each in its own worktree (default: the project's
                 max_parallel setting, else 1). The terminal follows the
                 first lane; "watchfire session list" shows them all.
  --alongside    with a task number: run the task in a new session next to
                 whatever is already running instead of replacing it.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runRun,
}

var (
	runParallel  int
	runAlongside bool
)

func init() {
	runCmd.Flags().IntVar(&runParallel, "parallel", 0, "With \"all\": number of sessions working through the queue at once")
	runCmd.Flags().BoolVar(&runAlongside, "alongside", false, "With a task number: run in a new session next to the running agent")
}

func runRun(cmd *cobra.Command, args []string) error {
	projectPath, err := getProjectPath()
	if err != nil {
		return err
	}

	// Determine mode
	mode := "chat"
	var taskNumber int32
	if len(args) > 0 {
		if args[0] == "all" {
			mode = "start-all"
		} else {
			mode = "task"
			n, err := strconv.Atoi(args[0])
			if err != nil {
				return fmt.Errorf("invalid task number: %s", args[0])
			}
			taskNumber = int32(n)

			// Validate task exists
			mgr := task.NewManager()
			_, err = mgr.GetTask(projectPath, n)
			if err != nil {
				return err
			}
			fmt.Println(styleSuccess.Render(fmt.Sprintf("Task #%04d validated.", n)))
		}
	}

	if runParallel < 0 || runParallel > 16 {
		return fmt.Errorf("--parallel must be between 1 and 16")
	}
	if runParallel > 0 && mode != "start-all" {
		return fmt.Errorf("--parallel only applies to 'watchfire run all'")
	}
	if runAlongside && mode != "task" {
		return fmt.Errorf("--alongside needs a task number")
	}
	if runAlongside {
		return runTaskAlongside(projectPath, taskNumber)
	}

	return runAgentAttach(projectPath, mode, taskNumber)
}

// runTaskAlongside starts a queue task in a new session next to whatever
// the project is already running, and attaches to it.
func runTaskAlongside(projectPath string, taskNumber int32) error {
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	status, err := env.agents.StartAgent(ctx, &pb.StartAgentRequest{
		ProjectId:  env.projectID,
		Mode:       "task",
		TaskNumber: taskNumber,
		NewSession: true,
		Sandbox:    sessionSandbox(),
	})
	if err != nil {
		return fmt.Errorf("failed to start agent: %w", rpcErr(err))
	}
	fmt.Printf("Agent started for %s (task #%04d, session slot %d)\n", status.ProjectName, taskNumber, status.Slot)
	return attachSession(env, &pb.Session{
		ProjectId:  env.projectID,
		SessionId:  status.SessionId,
		TaskNumber: 0, // a queue task finishes itself; no "finish it with…" hint
		Slot:       status.Slot,
	})
}
