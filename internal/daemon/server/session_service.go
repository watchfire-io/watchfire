package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/posthog/posthog-go"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/watchfire-io/watchfire/internal/analytics"
	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/daemon/watcher"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

// Session states reported by SessionService.
const (
	SessionStateRunning       = "running"
	SessionStateNeedsInput    = "needs_input"
	SessionStateReadyToFinish = "ready_to_finish"
)

// Where a session works.
const (
	SessionWorkspaceMain     = "main"     // the project's own checkout
	SessionWorkspaceWorktree = "worktree" // its own branch and worktree
)

// sessionInteractive reports whether a person chats with an agent in this
// mode (chat, a hand-started session) as opposed to an automated run (a
// task, run-all, wildfire, the generate modes).
func sessionInteractive(mode agent.Mode) bool {
	return mode == agent.ModeChat || mode == agent.ModeSession
}

// MaxSessionsPerProject bounds how many agents one project may run at once
// (primary agent, run-all lanes and hand-started sessions together). It is
// a guard against runaway automation, not a tuning knob.
const MaxSessionsPerProject = 16

// sessionService implements the v11 SessionService: listing every unit of
// work in progress, starting sessions by hand, and choosing what happens
// to finished work.
type sessionService struct {
	pb.UnimplementedSessionServiceServer
	manager *agent.Manager
	tasks   *task.Manager
	watcher *watcher.Watcher
	bus     *notify.Bus
}

// ListSessions returns, for one project or all of them, every running
// agent plus every piece of finished work still waiting for a finish
// action. Order: sessions that need the user first, then running, then
// ready-to-finish.
func (s *sessionService) ListSessions(_ context.Context, req *pb.ListSessionsRequest) (*pb.SessionList, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}
	out := &pb.SessionList{}
	for _, entry := range index.Projects {
		if req.ProjectId != "" && entry.ProjectID != req.ProjectId {
			continue
		}
		out.Sessions = append(out.Sessions, s.projectSessions(entry.ProjectID, entry.Path)...)
	}
	if req.ProjectId != "" && index.FindProject(req.ProjectId) == nil {
		return nil, fmt.Errorf("project not found: %s", req.ProjectId)
	}
	rank := map[string]int{SessionStateNeedsInput: 0, SessionStateRunning: 1, SessionStateReadyToFinish: 2}
	sort.SliceStable(out.Sessions, func(i, j int) bool {
		return rank[out.Sessions[i].State] < rank[out.Sessions[j].State]
	})
	return out, nil
}

func (s *sessionService) projectSessions(projectID, projectPath string) []*pb.Session {
	proj, _ := config.LoadProject(projectPath)
	var name, color string
	if proj != nil {
		name, color = proj.Name, proj.Color
	}

	var sessions []*pb.Session //nolint:prealloc // nil for a project with nothing running
	busy := map[int]bool{}
	for _, ra := range s.manager.ListProjectAgents(projectID) {
		var t *models.Task
		if ra.TaskNumber > 0 {
			busy[ra.TaskNumber] = true
			t, _ = config.LoadTask(projectPath, ra.TaskNumber)
		}
		sessions = append(sessions, runningSession(ra, proj, projectPath, t))
	}

	tasks, err := config.LoadActiveTasks(projectPath)
	if err != nil {
		return sessions
	}
	var waiting []*pb.Session //nolint:prealloc // few tasks are waiting for a finish choice
	for _, t := range tasks {
		if busy[t.TaskNumber] || !awaitingFinish(t) {
			continue
		}
		ws := config.WorkspaceOf(projectPath, t)
		waiting = append(waiting, &pb.Session{
			ProjectId:    projectID,
			ProjectName:  name,
			ProjectColor: color,
			TaskNumber:   int32(t.TaskNumber),
			Title:        t.Title,
			Kind:         t.Kind,
			State:        SessionStateReadyToFinish,
			Workspace:    SessionWorkspaceWorktree,
			Interactive:  t.IsSession(),
			Branch:       ws.Branch,
			WorktreePath: ws.Path,
			Agent:        t.Agent,
			FinishAction: models.ResolveFinishAction(proj, t),
			FinishError:  t.FinishError,
		})
	}
	sort.SliceStable(waiting, func(i, j int) bool { return waiting[i].TaskNumber < waiting[j].TaskNumber })
	return append(sessions, waiting...)
}

// awaitingFinish reports whether a task has work kept for a finish choice:
// a completed task whose finish is pending, or a hand-started session that
// has not been finished yet.
func awaitingFinish(t *models.Task) bool {
	if t.FinishState == models.FinishStateFinished {
		return false
	}
	if t.FinishState == models.FinishStatePending {
		return true
	}
	return t.IsSession() && t.Status != models.TaskStatusDone
}

func runningSession(ra *agent.RunningAgent, proj *models.Project, projectPath string, t *models.Task) *pb.Session {
	sess := &pb.Session{
		SessionId:     ra.SessionID,
		ProjectId:     ra.ProjectID,
		ProjectName:   ra.ProjectName,
		ProjectColor:  ra.ProjectColor,
		TaskNumber:    int32(ra.TaskNumber),
		Title:         ra.TaskTitle,
		Mode:          string(ra.Mode),
		State:         SessionStateRunning,
		Slot:          int32(ra.Slot),
		WorktreePath:  ra.WorktreePath,
		Agent:         ra.BackendName,
		WildfirePhase: string(ra.WildfirePhase),
		IsRunning:     true,
		Workspace:     SessionWorkspaceMain,
		Interactive:   sessionInteractive(ra.Mode),

		ConversationId: ra.ConversationID,
	}
	if ra.WorktreePath != "" {
		sess.Workspace = SessionWorkspaceWorktree
	}
	if !ra.StartedAt.IsZero() {
		sess.StartedAt = timestamppb.New(ra.StartedAt)
	}
	if ra.Process != nil {
		activity, _ := ra.Process.Activity()
		sess.Activity = string(activity)
	}
	if sess.Title == "" {
		sess.Title = modeTitle(ra.Mode)
	}
	if t != nil {
		ws := config.WorkspaceOf(projectPath, t)
		sess.Kind = t.Kind
		sess.FinishAction = models.ResolveFinishAction(proj, t)
		if ra.WorktreePath != "" {
			sess.Branch = ws.Branch
		}
	}
	if issue := ra.Process.GetIssue(); issue != nil {
		sess.Issue = issueToProto(issue)
		sess.State = SessionStateNeedsInput
	}
	return sess
}

func modeTitle(m agent.Mode) string {
	switch m {
	case agent.ModeChat:
		return "Chat"
	case agent.ModeWildfire:
		return "Wildfire"
	case agent.ModeGenerateDefinition:
		return "Generate definition"
	case agent.ModeGenerateTasks:
		return "Generate tasks"
	case agent.ModeRetrofitDefinition:
		return "Retrofit definition"
	}
	return string(m)
}

// sessionTitle derives a title from the first line of a prompt.
func sessionTitle(prompt string) string {
	line := strings.TrimSpace(prompt)
	if i := strings.IndexAny(line, "\r\n"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	if line == "" {
		return "Session " + time.Now().Format("2006-01-02 15:04")
	}
	const maxRunes = 70
	if utf8.RuneCountInString(line) > maxRunes {
		r := []rune(line)[:maxRunes]
		cut := string(r)
		if i := strings.LastIndexByte(cut, ' '); i > maxRunes/2 {
			cut = cut[:i]
		}
		line = strings.TrimRight(cut, " ,.;:") + "…"
	}
	return line
}

// StartSession starts an agent alongside whatever else the project is
// running. By default it works in its own worktree: with task_number it
// resumes the stopped session behind that task, otherwise it records a new
// session task. With workspace "main" it works in the project's own
// checkout instead — no task, no branch, nothing to finish.
//
// base_ref picks the branch a new worktree session starts from.
// resume_log_id continues the conversation of a past session: it runs where
// that session ran — the main checkout, or the worktree of a session that
// is still waiting — and the agent picks its own transcript back up.
func (s *sessionService) StartSession(_ context.Context, req *pb.StartSessionRequest) (*pb.Session, error) {
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}
	entry := index.FindProject(req.ProjectId)
	if entry == nil {
		return nil, fmt.Errorf("project not found: %s", req.ProjectId)
	}
	proj, err := config.LoadProject(entry.Path)
	if err != nil || proj == nil {
		return nil, fmt.Errorf("failed to load project: %v", err)
	}
	if stepErr := models.ValidateFinishAction(req.Finish, true); stepErr != nil {
		return nil, stepErr
	}
	if n := len(s.manager.ListProjectAgents(req.ProjectId)); n >= MaxSessionsPerProject {
		return nil, fmt.Errorf("project already has %d sessions running (limit %d)", n, MaxSessionsPerProject)
	}

	prompt := strings.TrimSpace(req.Prompt)
	baseRef := strings.TrimSpace(req.BaseRef)

	// Continue a past conversation: where it ran decides where this runs.
	var resume *sessionResume
	taskNumber := int(req.TaskNumber)
	if req.ResumeLogId != "" {
		if baseRef != "" {
			return nil, fmt.Errorf("a resumed session continues where it ran — it cannot start from another branch")
		}
		resume, err = resolveResume(req.ProjectId, req.ResumeLogId)
		if err != nil {
			return nil, err
		}
		// One live session per conversation: two agents resuming the same
		// one would write over each other's transcript.
		for _, ra := range s.manager.ListProjectAgents(req.ProjectId) {
			if resume.Conversation != "" && ra.ConversationID == resume.Conversation ||
				ra.ResumeSessionID == resume.SessionID {
				return nil, fmt.Errorf("that conversation is already live in a running session")
			}
		}
		if samePath(resume.WorkDir, entry.Path) {
			if req.Finish != "" {
				return nil, fmt.Errorf("this session ran in the main checkout, which has no branch to finish — leave the finish action empty")
			}
			if stepErr := resume.prepare(); stepErr != nil {
				return nil, stepErr
			}
			return s.startMainSession(req, entry.Path, proj, prompt, resume)
		}
		owner := taskForWorktree(entry.Path, resume.WorkDir)
		switch {
		case owner == nil:
			return nil, fmt.Errorf("the worktree this session ran in is gone (%s), so its conversation cannot be continued", resume.WorkDir)
		case !owner.IsSession():
			return nil, fmt.Errorf("this was an automated run of task #%04d — its conversation cannot be continued, only read", owner.TaskNumber)
		case taskNumber > 0 && taskNumber != owner.TaskNumber:
			return nil, fmt.Errorf("that conversation belongs to session #%04d, not #%04d", owner.TaskNumber, taskNumber)
		}
		taskNumber = owner.TaskNumber
	}

	switch req.Workspace {
	case "", SessionWorkspaceWorktree:
	case SessionWorkspaceMain:
		if resume != nil {
			return nil, fmt.Errorf("that session ran in a worktree, not in the main checkout")
		}
		if req.TaskNumber > 0 {
			return nil, fmt.Errorf("a session in the main checkout has no task to resume")
		}
		if req.Finish != "" {
			return nil, fmt.Errorf("a session in the main checkout has no branch to finish — leave the finish action empty")
		}
		if baseRef != "" {
			return nil, fmt.Errorf("a session in the main checkout works on the branch that is checked out — it cannot start from another one")
		}
		return s.startMainSession(req, entry.Path, proj, prompt, nil)
	default:
		return nil, fmt.Errorf("unknown workspace %q (want %q or %q)", req.Workspace, SessionWorkspaceMain, SessionWorkspaceWorktree)
	}

	var t *models.Task
	if taskNumber > 0 {
		if baseRef != "" {
			return nil, fmt.Errorf("session #%04d already has its branch — it cannot start from another one", taskNumber)
		}
		t, err = s.tasks.GetTask(entry.Path, taskNumber)
		if err != nil {
			return nil, err
		}
		if !t.IsSession() {
			return nil, fmt.Errorf("task #%04d is a queue task, not a session — run it with `watchfire run %d`", t.TaskNumber, t.TaskNumber)
		}
		if t.Status == models.TaskStatusDone {
			return nil, fmt.Errorf("session #%04d is already finished", t.TaskNumber)
		}
		if _, running := s.manager.FindAgentForTask(req.ProjectId, t.TaskNumber); running {
			return nil, fmt.Errorf("session #%04d is already running", t.TaskNumber)
		}
		// Resuming a stopped session picks its last conversation back up
		// when there is one to find; otherwise the agent starts fresh in
		// the same worktree, as before.
		if resume == nil {
			resume = latestResumeForTask(req.ProjectId, t)
		}
		// A conversation can only be continued by the agent that had it.
		if resume != nil {
			if runs := sessionBackendName(proj, t); runs != resume.Agent {
				if req.ResumeLogId != "" {
					return nil, fmt.Errorf("that conversation was with %s, but session #%04d now runs %s — it cannot be continued", resume.Agent, t.TaskNumber, runs)
				}
				resume = nil
			}
		}
		if resume != nil {
			if prepErr := resume.prepare(); prepErr != nil {
				if req.ResumeLogId != "" {
					return nil, prepErr
				}
				resume = nil
			}
		}
	} else {
		if baseRef != "" {
			if refErr := agent.CheckBaseRef(entry.Path, baseRef); refErr != nil {
				return nil, refErr
			}
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = sessionTitle(prompt)
		}
		t, err = s.tasks.CreateTask(entry.Path, task.CreateOptions{
			Title:   title,
			Prompt:  prompt,
			Agent:   req.Agent,
			Status:  string(models.TaskStatusReady),
			Kind:    models.TaskKindSession,
			Finish:  req.Finish,
			BaseRef: baseRef,
		})
		if err != nil {
			return nil, err
		}
	}

	analytics.Track("session_started", posthog.NewProperties().Set("origin", req.GetMeta().GetOrigin()))

	running, err := s.manager.StartAgent(agent.StartOptions{
		SessionID:    agent.NewSessionID(),
		ProjectID:    req.ProjectId,
		ProjectName:  proj.Name,
		ProjectPath:  entry.Path,
		ProjectColor: proj.Color,
		Mode:         agent.ModeSession,
		TaskNumber:   t.TaskNumber,
		TaskTitle:    t.Title,
		TaskPrompt:   prompt,
		Rows:         int(req.Rows),
		Cols:         int(req.Cols),
		Sandbox:      resolveSandbox(req.Sandbox, proj),

		ResumeSessionID:  resume.sessionID(),
		ResumeTranscript: resume.transcript(),
		ConversationID:   resume.conversationID(),
	})
	if err != nil {
		// A session that never started must not leave its task behind as
		// a ready session with no agent — each retry would add another.
		// Moved to the trash rather than removed: nothing is lost if a
		// worktree did get made.
		if taskNumber == 0 {
			_, _ = s.tasks.DeleteTask(entry.Path, t.TaskNumber)
		}
		return nil, err
	}
	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, entry.Path)
	}
	// Re-read: StartAgent recorded the branch and worktree on the task.
	if fresh, _ := config.LoadTask(entry.Path, t.TaskNumber); fresh != nil {
		t = fresh
	}
	return runningSession(running, proj, entry.Path, t), nil
}

// startMainSession starts a hand-started session in the project's own
// checkout: an additional agent with the chat context, working on whatever
// branch is checked out. Nothing is recorded — like chat, it is gone once
// stopped, and its edits are simply in the checkout.
func (s *sessionService) startMainSession(req *pb.StartSessionRequest, projectPath string, proj *models.Project, prompt string, resume *sessionResume) (*pb.Session, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = sessionTitle(prompt)
	}
	agentName := req.Agent
	if resume != nil {
		// A conversation can only be continued by the agent that had it.
		agentName = resume.Agent
		if strings.TrimSpace(req.Title) == "" && prompt == "" {
			// Named after what it continues: "Chat (resumed)".
			title = "Session (resumed)"
			if resume.Mode == string(agent.ModeChat) {
				title = "Chat (resumed)"
			}
		}
	}
	analytics.Track("session_started", posthog.NewProperties().
		Set("origin", req.GetMeta().GetOrigin()).
		Set("workspace", SessionWorkspaceMain))

	running, err := s.manager.StartAgent(agent.StartOptions{
		SessionID:    agent.NewSessionID(),
		ProjectID:    req.ProjectId,
		ProjectName:  proj.Name,
		ProjectPath:  projectPath,
		ProjectColor: proj.Color,
		Mode:         agent.ModeSession,
		TaskTitle:    title,
		TaskPrompt:   prompt,
		Agent:        agentName,
		Rows:         int(req.Rows),
		Cols:         int(req.Cols),
		Sandbox:      resolveSandbox(req.Sandbox, proj),

		ResumeSessionID:  resume.sessionID(),
		ResumeTranscript: resume.transcript(),
		ConversationID:   resume.conversationID(),
	})
	if err != nil {
		return nil, err
	}
	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, projectPath)
	}
	return runningSession(running, proj, projectPath, nil), nil
}

// StopSession stops one session's agent. Its worktree and branch are kept;
// the session then waits for a finish action (or a resume).
func (s *sessionService) StopSession(_ context.Context, req *pb.SessionRef) (*emptypb.Empty, error) {
	if req.SessionId == "" {
		if err := s.manager.StopRunByUser(req.ProjectId); err != nil {
			return nil, err
		}
		return &emptypb.Empty{}, nil
	}
	ra, ok := s.manager.GetAgent(req.SessionId)
	if !ok || (req.ProjectId != "" && ra.ProjectID != req.ProjectId) {
		return nil, fmt.Errorf("no session running: %s", req.SessionId)
	}
	if err := s.manager.StopAgentByUser(req.SessionId); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// FinishSession applies a finish action to work that is waiting for one.
// A still-running agent on the task is stopped first.
func (s *sessionService) FinishSession(_ context.Context, req *pb.FinishSessionRequest) (*pb.Task, error) {
	projectPath, err := getProjectPath(req.ProjectId)
	if err != nil {
		return nil, err
	}
	if err := models.ValidateExplicitFinishAction(req.Action); err != nil {
		return nil, err
	}
	if req.TaskNumber <= 0 {
		return nil, fmt.Errorf("task_number is required")
	}

	if ra, running := s.manager.FindAgentForTask(req.ProjectId, int(req.TaskNumber)); running {
		if stopErr := s.manager.StopAgentByUser(ra.Key()); stopErr != nil {
			return nil, stopErr
		}
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if _, still := s.manager.FindAgentForTask(req.ProjectId, int(req.TaskNumber)); !still {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if _, still := s.manager.FindAgentForTask(req.ProjectId, int(req.TaskNumber)); still {
			return nil, fmt.Errorf("timed out waiting for the agent on task #%04d to stop", req.TaskNumber)
		}
	}

	analytics.Track("session_finished", posthog.NewProperties().
		Set("origin", req.GetMeta().GetOrigin()).
		Set("action", req.Action))

	agent.StopApp(projectPath, int(req.TaskNumber)) // the worktree it runs in may go

	// v12 — work that has not been checked yet is checked first; the finish
	// follows by itself when it passes.
	agent.StopVerification(projectPath, int(req.TaskNumber))
	if agent.NeedsVerification(projectPath, int(req.TaskNumber), req.Action) {
		t, err := s.manager.VerifyThenFinish(projectPath, int(req.TaskNumber), req.Action, s.bus)
		if err != nil {
			return nil, err
		}
		pt := modelToProtoTask(t, req.ProjectId)
		stampResolvedFinish(projectPath, pt)
		return pt, nil
	}

	t, finishErr := agent.FinishTask(projectPath, int(req.TaskNumber), req.Action, s.bus)
	if finishErr != nil {
		return nil, finishErr
	}
	// A follow-up that pushed has changed its pull request: re-read the PR
	// shortly so the original task stops showing the old failing checks.
	if t.FollowUpOf > 0 && (req.Action == models.FinishPush || req.Action == models.FinishPR) {
		go func() {
			time.Sleep(prRefreshAfterPush)
			_, _ = refreshProjectPRs(context.Background(), req.ProjectId, projectPath, s.manager, s.bus)
		}()
	}
	pt := modelToProtoTask(t, req.ProjectId)
	stampResolvedFinish(projectPath, pt)
	return pt, nil
}

// prRefreshAfterPush gives GitHub a moment to register a push before the
// pull request is re-read.
var prRefreshAfterPush = 10 * time.Second

// sessionResume is a past conversation an agent can pick back up: the
// agent's own session ID, where it ran, and the transcript Watchfire kept.
type sessionResume struct {
	SessionID  string
	WorkDir    string
	Agent      string
	Transcript string
	// Conversation is the conversation the resumed log belongs to; the new
	// run joins it. Mode is the mode of the session being continued.
	Conversation string
	Mode         string
	resumer      backend.Resumer
}

// conversationID is nil-safe: no resume means a new conversation.
func (r *sessionResume) conversationID() string {
	if r == nil {
		return ""
	}
	return r.Conversation
}

// sessionID is nil-safe: no resume means a fresh conversation.
func (r *sessionResume) sessionID() string {
	if r == nil {
		return ""
	}
	return r.SessionID
}

// transcript is nil-safe, like sessionID.
func (r *sessionResume) transcript() string {
	if r == nil {
		return ""
	}
	return r.Transcript
}

// prepare makes sure the agent can still find the conversation, restoring
// the stored transcript when the agent has pruned its own copy.
func (r *sessionResume) prepare() error {
	if err := r.resumer.EnsureResumable(r.WorkDir, r.SessionID, r.Transcript); err != nil {
		return fmt.Errorf("could not restore the conversation for the agent: %w", err)
	}
	return nil
}

// resolveResume reads what is needed to continue the session behind a log.
func resolveResume(projectID, logID string) (*sessionResume, error) {
	if logID != filepath.Base(logID) || strings.HasPrefix(logID, ".") {
		return nil, fmt.Errorf("invalid log id %q", logID)
	}
	entry, _, err := config.ReadLog(projectID, logID)
	if err != nil {
		return nil, err
	}
	agentName := entry.Agent
	if agentName == "" {
		agentName = backend.ClaudeBackendName
	}
	be, ok := backend.Get(agentName)
	if !ok {
		return nil, fmt.Errorf("agent %q is not available, so its session cannot be resumed", agentName)
	}
	resumer, ok := be.(backend.Resumer)
	if !ok {
		return nil, fmt.Errorf("%s sessions cannot be resumed yet — the transcript is read-only", be.DisplayName())
	}
	transcript, err := config.LogTranscriptPath(projectID, logID)
	if err != nil {
		return nil, err
	}
	if _, statErr := os.Stat(transcript); statErr != nil {
		return nil, fmt.Errorf("this session left no transcript, so there is no conversation to continue")
	}
	sessionID, workDir, err := resumer.ResumeInfo(transcript)
	if err != nil {
		return nil, fmt.Errorf("this session cannot be resumed: %w", err)
	}
	if info, statErr := os.Stat(workDir); statErr != nil || !info.IsDir() {
		return nil, fmt.Errorf("the folder this session ran in is gone (%s), so its conversation cannot be continued", workDir)
	}
	conversation, _ := config.LogConversationID(projectID, logID)
	return &sessionResume{
		Conversation: conversation,
		Mode:         entry.Mode,
		SessionID:    sessionID,
		WorkDir:      workDir,
		Agent:        agentName,
		Transcript:   transcript,
		resumer:      resumer,
	}, nil
}

// latestResumeForTask finds the most recent conversation a stopped session
// had in its worktree. Nil when there is none to continue — the caller then
// starts the agent fresh.
func latestResumeForTask(projectID string, t *models.Task) *sessionResume {
	if t == nil || t.WorktreePath == "" {
		return nil
	}
	logs, err := config.ListLogs(projectID)
	if err != nil {
		return nil
	}
	var newest *models.LogEntry
	for _, l := range logs {
		if l == nil || l.TaskNumber != t.TaskNumber || !l.HasTranscript {
			continue
		}
		if newest == nil || l.StartedAt > newest.StartedAt {
			newest = l
		}
	}
	if newest == nil {
		return nil
	}
	r, err := resolveResume(projectID, newest.LogID)
	if err != nil || !samePath(r.WorkDir, t.WorktreePath) {
		return nil
	}
	return r
}

// sessionBackendName is the backend a session task will run with: the
// task's own agent, else the project's, else the built-in default.
func sessionBackendName(proj *models.Project, t *models.Task) string {
	if t != nil && strings.TrimSpace(t.Agent) != "" {
		return strings.TrimSpace(t.Agent)
	}
	if proj != nil && strings.TrimSpace(proj.DefaultAgent) != "" {
		return strings.TrimSpace(proj.DefaultAgent)
	}
	return backend.ClaudeBackendName
}

// taskForWorktree returns the task whose worktree is dir, or nil.
func taskForWorktree(projectPath, dir string) *models.Task {
	tasks, err := config.LoadAllTasks(projectPath)
	if err != nil {
		return nil
	}
	for _, t := range tasks {
		if t != nil && t.WorktreePath != "" && samePath(t.WorktreePath, dir) {
			return t
		}
	}
	return nil
}

// samePath compares two directories, seeing through symlinks (macOS reports
// /var/… and /private/var/… for the same folder).
func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}
