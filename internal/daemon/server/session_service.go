package server

import (
	"context"
	"fmt"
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

	var sessions []*pb.Session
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
	var waiting []*pb.Session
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
	}
	if !ra.StartedAt.IsZero() {
		sess.StartedAt = timestamppb.New(ra.StartedAt)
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

// StartSession starts an agent in its own worktree, alongside whatever
// else the project is running. With task_number it resumes the stopped
// session behind that task; otherwise it records a new session task.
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
	if err := models.ValidateFinishAction(req.Finish, true); err != nil {
		return nil, err
	}
	if n := len(s.manager.ListProjectAgents(req.ProjectId)); n >= MaxSessionsPerProject {
		return nil, fmt.Errorf("project already has %d sessions running (limit %d)", n, MaxSessionsPerProject)
	}

	var t *models.Task
	prompt := strings.TrimSpace(req.Prompt)
	if req.TaskNumber > 0 {
		t, err = s.tasks.GetTask(entry.Path, int(req.TaskNumber))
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
	} else {
		title := strings.TrimSpace(req.Title)
		if title == "" {
			title = sessionTitle(prompt)
		}
		t, err = s.tasks.CreateTask(entry.Path, task.CreateOptions{
			Title:  title,
			Prompt: prompt,
			Agent:  req.Agent,
			Status: string(models.TaskStatusReady),
			Kind:   models.TaskKindSession,
			Finish: req.Finish,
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
	})
	if err != nil {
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
