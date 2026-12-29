package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// minSessionAPILevel is the daemon feature level sessions need.
const minSessionAPILevel = 11

// detachKey is the byte that detaches `session attach` from a session
// without stopping it (Ctrl+]). Everything else, Ctrl+C included, goes to
// the agent.
const detachKey = 0x1d

var sessionCmd = &cobra.Command{
	Use:     "session",
	Aliases: []string{"sessions"},
	Short:   "Run and manage several agent sessions side by side",
	Long: `Sessions are agents working side by side in their own git worktrees.

A session is started by hand with a prompt (or with none, to drive it
yourself), runs next to whatever else the project is doing, and waits for
you to decide what happens to its branch when you are done: open a PR, push,
merge locally, keep the branch, keep the worktree, or discard.

  watchfire session new "fix the flaky login test"
  watchfire session list
  watchfire session attach 2
  watchfire session finish 7 --pr

Tasks from the queue that finish with the "ask" finish action show up in
the same list and are finished the same way.`,
}

var (
	sessionNewTitle  string
	sessionNewAgent  string
	sessionNewFinish string
	sessionNewDetach bool
	sessionNewMain   bool
	sessionNewFrom   string
	sessionNewResume string
	sessionListAll   bool
	sessionYes       bool
	sessionAction    string
	sessionFinishPR, sessionFinishPush, sessionFinishMerge,
	sessionFinishKeepBranch, sessionFinishKeepWorktree, sessionFinishDiscard bool
)

var sessionNewCmd = &cobra.Command{
	Use:   "new [prompt]",
	Short: "Start a session in its own worktree (or, with --main, in the project checkout)",
	Long: `Start a session in its own worktree and attach to it.

With --main the session works in the project's own checkout instead: no
branch, no worktree, nothing to finish — its edits are simply there.

The prompt is the first message the agent gets; leave it out to start an
idle agent and type to it yourself. The session runs alongside anything else
in the project — it never replaces a running agent.

Detach with Ctrl+] to leave it running; "watchfire session attach" comes back.`,
	RunE: runSessionNew,
}

var sessionListCmd = &cobra.Command{
	Use:     "list",
	Aliases: []string{"ls"},
	Short:   "List running sessions and work waiting for a finish action",
	RunE:    runSessionList,
}

var sessionAttachCmd = &cobra.Command{
	Use:   "attach <slot|session-id|task-number>",
	Short: "Attach the terminal to a running session",
	Long: `Attach the terminal to a running session.

The session is named by its slot (the small number in "session list"), its
session id, or the task number behind it. Ctrl+] detaches without stopping
the session; everything else you type goes to the agent.`,
	Args: cobra.ExactArgs(1),
	RunE: runSessionAttach,
}

var sessionStopCmd = &cobra.Command{
	Use:   "stop <slot|session-id|task-number>",
	Short: "Stop a session's agent, keeping its worktree and branch",
	Args:  cobra.ExactArgs(1),
	RunE:  runSessionStop,
}

var sessionResumeCmd = &cobra.Command{
	Use:   "resume <task-number>",
	Short: "Restart the agent of a stopped session in the same worktree",
	Args:  cobra.ExactArgs(1),
	RunE:  runSessionResume,
}

var sessionFinishCmd = &cobra.Command{
	Use:   "finish <task-number>",
	Short: "Decide what happens to a session's work",
	Long: `Decide what happens to a session's (or a finished task's) branch and worktree.

Pick exactly one:
  --pr             commit, push the branch, open a pull request
  --push           commit and push the branch
  --merge          merge into the branch checked out in the project
  --keep-branch    commit, remove the worktree, keep the branch
  --keep-worktree  commit and leave branch and worktree in place
  --discard        delete the branch and the worktree

A session that is still running is stopped first. If the action cannot be
carried out (for example the PR cannot be opened) nothing is lost: the work
stays where it is and you can choose again.`,
	Args: cobra.ExactArgs(1),
	RunE: runSessionFinish,
}

func init() {
	sessionNewCmd.Flags().StringVar(&sessionNewTitle, "title", "", "Session title (default: first line of the prompt)")
	sessionNewCmd.Flags().StringVar(&sessionNewAgent, "agent", "", "Agent backend for this session (default: the project's)")
	sessionNewCmd.Flags().StringVar(&sessionNewFinish, "finish", "", "Finish action to apply when the session ends: "+strings.Join(models.FinishActions(), ", ")+" (default: ask)")
	sessionNewCmd.Flags().BoolVar(&sessionNewDetach, "detach", false, "Start the session without attaching the terminal")
	sessionNewCmd.Flags().StringVar(&sessionNewFrom, "from", "", "Branch (or any ref) the session's new branch starts from (default: the project's base ref, else the current HEAD)")
	sessionNewCmd.Flags().StringVar(&sessionNewResume, "resume", "", "Continue the conversation of a past session, by log ID (see `watchfire logs`); it runs where that session ran")
	sessionNewCmd.Flags().BoolVar(&sessionNewMain, "main", false, "Work in the project's own checkout instead of a new worktree (no branch, nothing to finish)")
	sessionNewCmd.Flags().StringVar(&sandboxOverride, "sandbox", "", "Sandbox backend: auto, seatbelt, landlock, bwrap, none")
	sessionNewCmd.Flags().BoolVar(&noSandbox, "no-sandbox", false, "Disable sandboxing for this session")

	sessionListCmd.Flags().BoolVar(&sessionListAll, "all", false, "List sessions of every project, not just this one")

	sessionResumeCmd.Flags().BoolVar(&sessionNewDetach, "detach", false, "Resume without attaching the terminal")

	f := sessionFinishCmd.Flags()
	f.BoolVar(&sessionFinishPR, "pr", false, "Commit, push and open a pull request")
	f.BoolVar(&sessionFinishPush, "push", false, "Commit and push the branch")
	f.BoolVar(&sessionFinishMerge, "merge", false, "Merge into the checked-out branch")
	f.BoolVar(&sessionFinishKeepBranch, "keep-branch", false, "Remove the worktree, keep the branch")
	f.BoolVar(&sessionFinishKeepWorktree, "keep-worktree", false, "Leave branch and worktree in place")
	f.BoolVar(&sessionFinishDiscard, "discard", false, "Delete the branch and the worktree")
	f.StringVar(&sessionAction, "action", "", "Finish action by name (alternative to the flags above)")
	f.BoolVar(&sessionYes, "yes", false, "Do not ask for confirmation before --discard")

	// A failure talking to the daemon or to git is not a usage mistake; do
	// not print the flag help after it.
	for _, c := range []*cobra.Command{sessionNewCmd, sessionListCmd, sessionAttachCmd, sessionStopCmd, sessionResumeCmd, sessionFinishCmd} {
		c.SilenceUsage = true
	}
	sessionCmd.AddCommand(sessionNewCmd, sessionListCmd, sessionAttachCmd, sessionStopCmd, sessionResumeCmd, sessionFinishCmd)
	rootCmd.AddCommand(sessionCmd)
}

// sessionEnv is what every session command needs: a daemon connection new
// enough to serve sessions, and the current project.
type sessionEnv struct {
	conn      *grpc.ClientConn
	projectID string
	sessions  pb.SessionServiceClient
	agents    pb.AgentServiceClient
}

func openSessionEnv(needProject bool) (*sessionEnv, error) {
	var projectID string
	if needProject {
		projectPath, err := getProjectPath()
		if err != nil {
			return nil, err
		}
		project, err := config.LoadProject(projectPath)
		if err != nil || project == nil {
			return nil, fmt.Errorf("failed to load project configuration")
		}
		projectID = project.ProjectID
	}
	if err := EnsureDaemon(); err != nil {
		return nil, err
	}
	conn, err := ConnectDaemon()
	if err != nil {
		return nil, err
	}
	if err := requireAPILevel(conn, minSessionAPILevel); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &sessionEnv{
		conn:      conn,
		projectID: projectID,
		sessions:  pb.NewSessionServiceClient(conn),
		agents:    pb.NewAgentServiceClient(conn),
	}, nil
}

// requireAPILevel refuses to go on against a daemon older than the feature
// needs. A daemon from before v11 reports level 0; the CLI may have been
// upgraded while that daemon kept running in the background.
func requireAPILevel(conn *grpc.ClientConn, want int32) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	st, err := pb.NewDaemonServiceClient(conn).GetStatus(ctx, &emptypb.Empty{})
	if err != nil {
		return fmt.Errorf("failed to query the daemon: %w", err)
	}
	return checkAPILevel(st.GetApiLevel(), st.GetVersion(), want)
}

func checkAPILevel(have int32, daemonVersion string, want int32) error {
	if have >= want {
		return nil
	}
	which := "an older version"
	if daemonVersion != "" {
		which = "version " + daemonVersion
	}
	return fmt.Errorf("the running Watchfire daemon is %s and does not support this command.\n"+
		"Restart it to pick up the installed version:  watchfire daemon stop && watchfire daemon start", which)
}

// rpcErr unwraps a gRPC error to the daemon's message, dropping the
// "rpc error: code = Unknown desc =" transport prefix.
func rpcErr(err error) error {
	if err == nil {
		return nil
	}
	if st, ok := status.FromError(err); ok && st.Message() != "" {
		return errors.New(st.Message())
	}
	return err
}

func sessionSandbox() string {
	if noSandbox {
		return "none"
	}
	return sandboxOverride
}

func runSessionNew(cmd *cobra.Command, args []string) error {
	if err := models.ValidateFinishAction(sessionNewFinish, true); err != nil {
		return err
	}
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	req := &pb.StartSessionRequest{
		ProjectId: env.projectID,
		Prompt:    strings.TrimSpace(strings.Join(args, " ")),
		Title:     sessionNewTitle,
		Agent:     sessionNewAgent,
		Finish:    sessionNewFinish,
		Sandbox:   sessionSandbox(),

		BaseRef:     strings.TrimSpace(sessionNewFrom),
		ResumeLogId: strings.TrimSpace(sessionNewResume),
	}
	if sessionNewMain {
		if req.BaseRef != "" {
			return errors.New("--main and --from cannot be combined: a session in the main checkout works on the branch checked out there")
		}
		if sessionNewFinish != "" {
			return errors.New("--main and --finish cannot be combined: a session in the main checkout has no branch to finish")
		}
		req.Workspace = "main"
	}
	if cols, rows, sizeErr := term.GetSize(int(os.Stdin.Fd())); sizeErr == nil {
		req.Rows, req.Cols = int32(rows), int32(cols)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	sess, err := env.sessions.StartSession(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to start session: %w", rpcErr(err))
	}
	printSessionStarted(sess)
	if sessionNewDetach {
		return nil
	}
	return attachSession(env, sess)
}

func printSessionStarted(sess *pb.Session) {
	if sess.Workspace == "main" {
		// No task, branch or worktree: it works in the project checkout.
		fmt.Println(styleSuccess.Render("Session started: " + sess.Title))
		fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-9s", "Slot")), styleValue.Render(strconv.Itoa(int(sess.Slot))))
		fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-9s", "Workspace")), styleValue.Render("main checkout"))
		return
	}
	fmt.Println(styleSuccess.Render(fmt.Sprintf("Session #%04d started: %s", sess.TaskNumber, sess.Title)))
	fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-9s", "Slot")), styleValue.Render(strconv.Itoa(int(sess.Slot))))
	fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-9s", "Branch")), styleValue.Render(sess.Branch))
	fmt.Printf("  %s %s\n", styleLabel.Render(fmt.Sprintf("%-9s", "Worktree")), styleValue.Render(sess.WorktreePath))
}

func runSessionList(cmd *cobra.Command, args []string) error {
	env, err := openSessionEnv(!sessionListAll)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := env.sessions.ListSessions(ctx, &pb.ListSessionsRequest{ProjectId: env.projectID})
	if err != nil {
		return err
	}
	if len(list.Sessions) == 0 {
		fmt.Println(styleHint.Render("No sessions. Start one with 'watchfire session new \"<prompt>\"'."))
		return nil
	}
	for _, line := range formatSessionRows(list.Sessions, sessionListAll) {
		fmt.Println(line)
	}
	return nil
}

// formatSessionRows renders the session table. Plain text (no styling) so
// it can be asserted in tests and piped.
func formatSessionRows(sessions []*pb.Session, showProject bool) []string {
	rows := make([]string, 0, len(sessions)+1)
	header := fmt.Sprintf("%-4s  %-15s  %-6s  %-12s  %s", "SLOT", "STATE", "TASK", "AGENT", "TITLE")
	if showProject {
		header = fmt.Sprintf("%-18s  %s", "PROJECT", header)
	}
	rows = append(rows, header)
	for _, s := range sessions {
		slot := "-"
		if s.IsRunning {
			slot = strconv.Itoa(int(s.Slot))
		}
		taskCol := "-"
		if s.TaskNumber > 0 {
			taskCol = fmt.Sprintf("#%04d", s.TaskNumber)
		}
		title := s.Title
		var notes []string
		switch {
		case s.State == "needs_input" && s.Issue != nil && s.Issue.IssueType != "":
			notes = append(notes, s.Issue.IssueType)
		case s.State == "ready_to_finish" && s.FinishError != "":
			notes = append(notes, "last attempt: "+s.FinishError)
		}
		if s.SessionId == "" && s.IsRunning {
			notes = append(notes, "main agent, "+s.Mode)
		}
		if s.Branch != "" {
			notes = append(notes, s.Branch)
		}
		if len(notes) > 0 {
			title += "  (" + strings.Join(notes, "; ") + ")"
		}
		row := fmt.Sprintf("%-4s  %-15s  %-6s  %-12s  %s", slot, sessionStateLabel(s), taskCol, dashIfEmpty(s.Agent), title)
		if showProject {
			row = fmt.Sprintf("%-18s  %s", truncateRunes(s.ProjectName, 18), row)
		}
		rows = append(rows, row)
	}
	return rows
}

func sessionStateLabel(s *pb.Session) string {
	switch s.State {
	case "running":
		switch s.Activity {
		case "waiting":
			return "your turn"
		case "working":
			return "working"
		}
		return "running"
	case "needs_input":
		return "needs you"
	case "ready_to_finish":
		return "ready to finish"
	}
	return s.State
}

func dashIfEmpty(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// resolveSession finds a session by slot, session id or task number.
// wantRunning restricts the match to sessions with a live agent.
func resolveSession(sessions []*pb.Session, ref string, wantRunning bool) (*pb.Session, error) {
	ref = strings.TrimSpace(strings.TrimPrefix(ref, "#"))
	var matches []*pb.Session
	n, numErr := strconv.Atoi(ref)
	for _, s := range sessions {
		if wantRunning && !s.IsRunning {
			continue
		}
		switch {
		case s.SessionId != "" && s.SessionId == ref:
			return s, nil
		case numErr == nil && s.IsRunning && int(s.Slot) == n:
			matches = append(matches, s)
		case numErr == nil && s.TaskNumber > 0 && int(s.TaskNumber) == n:
			matches = append(matches, s)
		}
	}
	switch len(matches) {
	case 0:
		if wantRunning {
			return nil, fmt.Errorf("no running session matches %q (see 'watchfire session list')", ref)
		}
		return nil, fmt.Errorf("no session matches %q (see 'watchfire session list')", ref)
	case 1:
		return matches[0], nil
	}
	// A number can be both one session's slot and another's task number.
	// Prefer the slot — it is what the list shows first — but say so.
	for _, s := range matches {
		if s.IsRunning && int(s.Slot) == n {
			return s, nil
		}
	}
	return nil, fmt.Errorf("%q is ambiguous; use the session id", ref)
}

func (env *sessionEnv) list() ([]*pb.Session, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	list, err := env.sessions.ListSessions(ctx, &pb.ListSessionsRequest{ProjectId: env.projectID})
	if err != nil {
		return nil, err
	}
	return list.Sessions, nil
}

func runSessionAttach(cmd *cobra.Command, args []string) error {
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()
	sessions, err := env.list()
	if err != nil {
		return err
	}
	sess, err := resolveSession(sessions, args[0], true)
	if err != nil {
		return err
	}
	return attachSession(env, sess)
}

func runSessionStop(cmd *cobra.Command, args []string) error {
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()
	sessions, err := env.list()
	if err != nil {
		return err
	}
	sess, err := resolveSession(sessions, args[0], true)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := env.sessions.StopSession(ctx, &pb.SessionRef{ProjectId: env.projectID, SessionId: sess.SessionId}); err != nil {
		return rpcErr(err)
	}
	fmt.Println(styleSuccess.Render(fmt.Sprintf("Stopped %s.", describeSession(sess))))
	if sess.TaskNumber > 0 && sess.Kind == models.TaskKindSession {
		fmt.Println(styleHint.Render(fmt.Sprintf(
			"  Its worktree and branch are kept. Resume with 'watchfire session resume %d' or finish with 'watchfire session finish %d --pr'.",
			sess.TaskNumber, sess.TaskNumber)))
	}
	return nil
}

func describeSession(s *pb.Session) string {
	if s.TaskNumber > 0 {
		return fmt.Sprintf("session #%04d (%s)", s.TaskNumber, s.Title)
	}
	return "the main agent"
}

func runSessionResume(cmd *cobra.Command, args []string) error {
	n, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
	if err != nil || n <= 0 {
		return fmt.Errorf("invalid task number: %s", args[0])
	}
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	req := &pb.StartSessionRequest{ProjectId: env.projectID, TaskNumber: int32(n), Sandbox: sessionSandbox()}
	if cols, rows, sizeErr := term.GetSize(int(os.Stdin.Fd())); sizeErr == nil {
		req.Rows, req.Cols = int32(rows), int32(cols)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	sess, err := env.sessions.StartSession(ctx, req)
	if err != nil {
		return fmt.Errorf("failed to resume session: %w", rpcErr(err))
	}
	printSessionStarted(sess)
	if sessionNewDetach {
		return nil
	}
	return attachSession(env, sess)
}

// chosenFinishAction turns the finish flags into one action name.
func chosenFinishAction() (string, error) {
	picked := []string{}
	for _, c := range []struct {
		set    bool
		action string
	}{
		{sessionFinishPR, models.FinishPR},
		{sessionFinishPush, models.FinishPush},
		{sessionFinishMerge, models.FinishMerge},
		{sessionFinishKeepBranch, models.FinishKeepBranch},
		{sessionFinishKeepWorktree, models.FinishKeepWorktree},
		{sessionFinishDiscard, models.FinishDiscard},
	} {
		if c.set {
			picked = append(picked, c.action)
		}
	}
	if sessionAction != "" {
		picked = append(picked, strings.ReplaceAll(sessionAction, "-", "_"))
	}
	if len(picked) == 0 {
		return "", errors.New("choose a finish action: --pr, --push, --merge, --keep-branch, --keep-worktree or --discard")
	}
	if len(picked) > 1 {
		return "", fmt.Errorf("choose exactly one finish action (got %s)", strings.Join(picked, ", "))
	}
	if err := models.ValidateExplicitFinishAction(picked[0]); err != nil {
		return "", err
	}
	return picked[0], nil
}

func runSessionFinish(cmd *cobra.Command, args []string) error {
	action, err := chosenFinishAction()
	if err != nil {
		return err
	}
	env, err := openSessionEnv(true)
	if err != nil {
		return err
	}
	defer func() { _ = env.conn.Close() }()

	sessions, err := env.list()
	if err != nil {
		return err
	}
	sess, err := resolveSession(sessions, args[0], false)
	if err != nil {
		return err
	}
	if sess.TaskNumber <= 0 {
		return fmt.Errorf("the main agent has no branch to finish; stop it with 'watchfire session stop %s'", args[0])
	}

	if action == models.FinishDiscard && !sessionYes {
		fmt.Printf("Discard %s? This deletes branch %s and its worktree. [y/N]: ", describeSession(sess), sess.Branch)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println(styleHint.Render("Nothing discarded."))
			return nil
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	task, err := env.sessions.FinishSession(ctx, &pb.FinishSessionRequest{
		ProjectId: env.projectID, TaskNumber: sess.TaskNumber, Action: action,
	})
	if err != nil {
		return fmt.Errorf("%s was not carried out — the work is still where it was: %w", action, rpcErr(err))
	}
	fmt.Println(styleSuccess.Render(finishSummary(task, action)))
	return nil
}

// finishSummary is the one-line result of a finish action.
func finishSummary(t *pb.Task, action string) string {
	id := fmt.Sprintf("#%04d", t.TaskNumber)
	switch action {
	case models.FinishPR:
		if t.PrUrl != "" {
			return fmt.Sprintf("%s: pull request opened — %s", id, t.PrUrl)
		}
		if t.FinishError != "" {
			return fmt.Sprintf("%s: %s", id, t.FinishError)
		}
		return fmt.Sprintf("%s: pull request opened", id)
	case models.FinishPush:
		if t.FinishError != "" {
			return fmt.Sprintf("%s: %s", id, t.FinishError)
		}
		return fmt.Sprintf("%s: pushed branch %s", id, t.Branch)
	case models.FinishMerge:
		return fmt.Sprintf("%s: merged into the checked-out branch", id)
	case models.FinishKeepBranch:
		return fmt.Sprintf("%s: worktree removed, branch %s kept", id, t.Branch)
	case models.FinishKeepWorktree:
		return fmt.Sprintf("%s: kept as is — %s", id, t.WorktreePath)
	case models.FinishDiscard:
		return fmt.Sprintf("%s: branch and worktree discarded", id)
	}
	return fmt.Sprintf("%s: finished (%s)", id, action)
}

// attachSession connects the terminal to one session's PTY until the
// session ends or the user detaches with Ctrl+].
func attachSession(env *sessionEnv, sess *pb.Session) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return fmt.Errorf("cannot attach: standard input is not a terminal (use --detach to start without attaching)")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	projectID, sessionID := sess.ProjectId, sess.SessionId
	if cols, rows, err := term.GetSize(int(os.Stdin.Fd())); err == nil {
		_, _ = env.agents.Resize(ctx, &pb.ResizeRequest{
			ProjectId: projectID, SessionId: sessionID, Rows: int32(rows), Cols: int32(cols),
		})
	}
	stream, err := env.agents.SubscribeRawOutput(ctx, &pb.SubscribeRawOutputRequest{ProjectId: projectID, SessionId: sessionID})
	if err != nil {
		return fmt.Errorf("failed to subscribe to output: %w", err)
	}

	fmt.Println(styleHint.Render("Attached. Ctrl+] detaches and leaves the session running."))
	oldState, err := setupRawTerminal()
	if err != nil {
		return err
	}
	restore := func() { _ = term.Restore(int(os.Stdin.Fd()), oldState) }
	defer restore()

	go watchSessionResize(ctx, env.agents, projectID, sessionID)

	detached := make(chan struct{})
	go func() {
		buf := make([]byte, 1024)
		for {
			n, readErr := os.Stdin.Read(buf)
			if n > 0 {
				data := append([]byte(nil), buf[:n]...)
				if i := indexByte(data, detachKey); i >= 0 {
					if i > 0 {
						_, _ = env.agents.SendInput(ctx, &pb.SendInputRequest{ProjectId: projectID, SessionId: sessionID, Data: data[:i]})
					}
					close(detached)
					return
				}
				if _, sendErr := env.agents.SendInput(ctx, &pb.SendInputRequest{ProjectId: projectID, SessionId: sessionID, Data: data}); sendErr != nil {
					return
				}
			}
			if readErr != nil {
				return
			}
		}
	}()

	ended := make(chan error, 1)
	go func() {
		for {
			chunk, recvErr := stream.Recv()
			if recvErr != nil {
				if recvErr == io.EOF || ctx.Err() != nil {
					ended <- nil
				} else {
					ended <- recvErr
				}
				return
			}
			_, _ = os.Stdout.Write(chunk.Data)
		}
	}()

	select {
	case <-detached:
		cancel()
		restore()
		fmt.Printf("\r\n%s\r\n", styleHint.Render(fmt.Sprintf(
			"Detached — the session keeps running. Reattach with 'watchfire session attach %d'.", sess.Slot)))
		return nil
	case <-ended:
		restore()
		if sess.TaskNumber > 0 {
			fmt.Printf("\r\n%s\r\n", styleHint.Render(fmt.Sprintf(
				"Session ended. Its work is kept — finish it with 'watchfire session finish %d --pr' (or --merge, --keep-branch, --discard).",
				sess.TaskNumber)))
		}
		return nil
	}
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}
