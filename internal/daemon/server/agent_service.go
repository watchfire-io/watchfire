package server

import (
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/posthog/posthog-go"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/watchfire-io/watchfire/internal/analytics"
	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/prompts"
	"github.com/watchfire-io/watchfire/internal/daemon/project"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/daemon/watcher"
	"github.com/watchfire-io/watchfire/internal/models"
	pb "github.com/watchfire-io/watchfire/proto"
)

type agentService struct {
	pb.UnimplementedAgentServiceServer
	manager *agent.Manager
	watcher *watcher.Watcher
}

func (s *agentService) StartAgent(_ context.Context, req *pb.StartAgentRequest) (*pb.AgentStatus, error) {
	// Resolve project path from ID
	index, err := config.LoadProjectsIndex()
	if err != nil {
		return nil, err
	}
	entry := index.FindProject(req.ProjectId)
	if entry == nil {
		return nil, fmt.Errorf("project not found: %s", req.ProjectId)
	}

	// Load project for name
	proj, err := config.LoadProject(entry.Path)
	if err != nil {
		return nil, fmt.Errorf("failed to load project: %w", err)
	}

	mode := agent.Mode(req.Mode)
	if mode == "" {
		mode = agent.ModeChat
	}

	analytics.Track("agent_started", posthog.NewProperties().
		Set("origin", req.GetMeta().GetOrigin()).
		Set("mode", string(mode)))

	// Task/Wildfire mode: look up task details and compose prompts
	var taskTitle, taskPrompt, taskSystemPrompt string
	var taskNumber int32

	switch mode {
	case agent.ModeTask:
		taskNumber, taskTitle, taskPrompt, taskSystemPrompt, err = s.setupTaskMode(entry.Path, proj, req.TaskNumber)
		if err != nil {
			return nil, err
		}
	case agent.ModeStartAll:
		taskNumber, taskTitle, taskPrompt, taskSystemPrompt, err = s.setupStartAllMode(entry.Path, proj)
		if err != nil {
			return nil, err
		}
	case agent.ModeWildfire:
		return s.startWildfireMode(req, entry.Path, proj)
	case agent.ModeGenerateDefinition:
		return s.startGenerateMode(req, entry.Path, proj, agent.ModeGenerateDefinition)
	case agent.ModeGenerateTasks:
		return s.startGenerateMode(req, entry.Path, proj, agent.ModeGenerateTasks)
	case agent.ModeRetrofitDefinition:
		return s.startRetrofitMode(req, entry.Path, proj)
	default:
		taskNumber = req.TaskNumber
	}

	// v11 — run in an additional session instead of the primary slot. Only
	// task-scoped modes may: chat, wildfire and the generate modes work in
	// the project root and stay single.
	sessionID := req.SessionId
	if req.NewSession && sessionID == "" {
		sessionID = agent.NewSessionID()
	}
	if sessionID != "" && mode != agent.ModeTask && mode != agent.ModeStartAll {
		return nil, fmt.Errorf("mode %q cannot run as an additional session", mode)
	}

	running, err := s.manager.StartAgent(agent.StartOptions{
		SessionID:        sessionID,
		ProjectID:        req.ProjectId,
		ProjectName:      proj.Name,
		ProjectPath:      entry.Path,
		ProjectColor:     proj.Color,
		Mode:             mode,
		TaskNumber:       int(taskNumber),
		TaskTitle:        taskTitle,
		TaskPrompt:       taskPrompt,
		TaskSystemPrompt: taskSystemPrompt,
		Rows:             int(req.Rows),
		Cols:             int(req.Cols),
		Sandbox:          resolveSandbox(req.Sandbox, proj),
	})
	if err != nil {
		return nil, err
	}

	// Watch project for task file changes
	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, entry.Path)
	}

	// v11 — parallel run-all: open extra lanes, each picking the next ready
	// task nobody is working on. Lanes chain independently and stop when the
	// queue is empty. Failing to open a lane never fails the run.
	if mode == agent.ModeStartAll && sessionID == "" {
		s.startRunLanes(req, entry.Path, proj, running)
	}

	return buildAgentStatus(running), nil
}

// resolveLanes returns how many run-all lanes to run: the request's value,
// else the project's max_parallel, clamped to 1..MaxParallelLimit.
func resolveLanes(requested int32, proj *models.Project) int {
	n := int(requested)
	if n <= 0 && proj != nil {
		n = proj.MaxParallel
	}
	if n < 1 {
		n = 1
	}
	if n > project.MaxParallelLimit {
		n = project.MaxParallelLimit
	}
	return n
}

// startRunLanes starts lanes 2..N of a parallel run-all.
func (s *agentService) startRunLanes(req *pb.StartAgentRequest, projectPath string, proj *models.Project, first *agent.RunningAgent) {
	lanes := resolveLanes(req.Parallel, proj)
	taskMgr := task.NewManager()
	for i := 1; i < lanes; i++ {
		t := nextReadyTask(taskMgr, projectPath, s.manager.BusyTasks(req.ProjectId))
		if t == nil {
			return
		}
		userPrompt, systemPrompt := agent.ComposeTaskPrompts(projectPath, proj, t)
		_, err := s.manager.StartAgent(agent.StartOptions{
			SessionID:        agent.NewSessionID(),
			ProjectID:        req.ProjectId,
			ProjectName:      proj.Name,
			ProjectPath:      projectPath,
			ProjectColor:     proj.Color,
			Mode:             agent.ModeStartAll,
			TaskNumber:       t.TaskNumber,
			TaskTitle:        t.Title,
			TaskPrompt:       userPrompt,
			TaskSystemPrompt: systemPrompt,
			Rows:             int(req.Rows),
			Cols:             int(req.Cols),
			Sandbox:          resolveSandbox(req.Sandbox, proj),
			RunStartedAt:     first.RunStartedAt,
		})
		if err != nil {
			config.ProjectLogf(req.ProjectId, "[agent] Could not open run-all lane %d: %v", i+1, err)
			return
		}
	}
}

// nextReadyTask returns the first ready queue task that no session is
// working on, or nil. Sessions started by hand are never queue work.
func nextReadyTask(taskMgr *task.Manager, projectPath string, busy map[int]bool) *models.Task {
	readyStatus := string(models.TaskStatusReady)
	tasks, err := taskMgr.ListTasks(projectPath, task.ListOptions{Status: &readyStatus, QueueOnly: true})
	if err != nil {
		return nil
	}
	for _, t := range tasks {
		// A dependency that still has a session is not done, whatever its
		// file says: its agent is stopping, or its work is being merged.
		waits := slices.ContainsFunc(t.DependsOn, func(n int) bool { return busy[n] })
		if busy[t.TaskNumber] || waits || len(task.Blockers(projectPath, t)) > 0 {
			continue
		}
		return t
	}
	return nil
}

// noReadyTask explains why a run cannot start: there is nothing ready, or
// what is ready waits for other tasks.
func noReadyTask(projectPath string) error {
	ready := string(models.TaskStatusReady)
	tasks, _ := task.NewManager().ListTasks(projectPath, task.ListOptions{Status: &ready, QueueOnly: true})
	for _, t := range tasks {
		if b := task.Blockers(projectPath, t); len(b) > 0 {
			return fmt.Errorf("no ready tasks found for start-all mode: task #%04d waits for task #%04d", t.TaskNumber, b[0])
		}
	}
	return fmt.Errorf("no ready tasks found for start-all mode")
}

func (s *agentService) setupTaskMode(projectPath string, proj *models.Project, reqTaskNumber int32) (taskNumber int32, taskTitle, taskPrompt, taskSystemPrompt string, err error) {
	taskMgr := task.NewManager()
	t, err := taskMgr.GetTask(projectPath, int(reqTaskNumber))
	if err != nil {
		return 0, "", "", "", fmt.Errorf("failed to load task: %w", err)
	}
	if t.Status == models.TaskStatusDone {
		return 0, "", "", "", fmt.Errorf("task #%04d is already done", reqTaskNumber)
	}
	if t.IsSession() {
		return 0, "", "", "", fmt.Errorf("task #%04d is a session — resume it with `watchfire session resume %d`", reqTaskNumber, reqTaskNumber)
	}
	userPrompt, systemPrompt := agent.ComposeTaskPrompts(projectPath, proj, t)
	return reqTaskNumber, t.Title, userPrompt, systemPrompt, nil
}

func (s *agentService) setupStartAllMode(projectPath string, proj *models.Project) (taskNumber int32, taskTitle, taskPrompt, taskSystemPrompt string, err error) {
	t := nextReadyTask(task.NewManager(), projectPath, s.manager.BusyTasks(proj.ProjectID))
	if t == nil {
		return 0, "", "", "", noReadyTask(projectPath)
	}
	userPrompt, systemPrompt := agent.ComposeTaskPrompts(projectPath, proj, t)
	return int32(t.TaskNumber), t.Title, userPrompt, systemPrompt, nil
}

func (s *agentService) startWildfireMode(req *pb.StartAgentRequest, projectPath string, proj *models.Project) (*pb.AgentStatus, error) {
	taskMgr := task.NewManager()
	var wildfirePhase agent.WildfirePhase
	var taskTitle, taskPrompt, taskSystemPrompt string
	var taskNumber int32

	// 1. Check for ready tasks → Execute phase
	if t := nextReadyTask(taskMgr, projectPath, s.manager.BusyTasks(req.ProjectId)); t != nil {
		wildfirePhase = agent.WildfirePhaseExecute
		taskTitle = t.Title
		taskPrompt, taskSystemPrompt = agent.ComposeTaskPrompts(projectPath, proj, t)
		taskNumber = int32(t.TaskNumber)
	} else {
		// 2. Check for draft tasks → Refine phase
		draftStatus := string(models.TaskStatusDraft)
		draftTasks, draftErr := taskMgr.ListTasks(projectPath, task.ListOptions{Status: &draftStatus, QueueOnly: true})
		if draftErr != nil {
			return nil, fmt.Errorf("failed to list draft tasks: %w", draftErr)
		}
		if len(draftTasks) > 0 {
			t := draftTasks[0]
			wildfirePhase = agent.WildfirePhaseRefine
			taskTitle = t.Title
			taskNumber = int32(t.TaskNumber)
			taskSystemPrompt = prompts.ComposeWildfireRefineSystemPrompt(proj, t.TaskNumber, t.Title, t.Prompt, t.AcceptanceCriteria)
			taskPrompt = prompts.ComposeWildfireRefineUserPrompt(t.TaskNumber, t.Title)
		} else {
			// 3. No tasks at all → Generate phase
			wildfirePhase = agent.WildfirePhaseGenerate
			taskSystemPrompt = prompts.ComposeWildfireGenerateSystemPrompt(proj)
			taskPrompt = prompts.ComposeWildfireGenerateUserPrompt()
		}
	}

	running, err := s.manager.StartAgent(agent.StartOptions{
		ProjectID:        req.ProjectId,
		ProjectName:      proj.Name,
		ProjectPath:      projectPath,
		ProjectColor:     proj.Color,
		Mode:             agent.ModeWildfire,
		WildfirePhase:    wildfirePhase,
		TaskNumber:       int(taskNumber),
		TaskTitle:        taskTitle,
		TaskPrompt:       taskPrompt,
		TaskSystemPrompt: taskSystemPrompt,
		Rows:             int(req.Rows),
		Cols:             int(req.Cols),
		Sandbox:          resolveSandbox(req.Sandbox, proj),
	})
	if err != nil {
		return nil, err
	}

	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, projectPath)
	}

	return buildAgentStatus(running), nil
}

func (s *agentService) startGenerateMode(req *pb.StartAgentRequest, projectPath string, proj *models.Project, mode agent.Mode) (*pb.AgentStatus, error) {
	var taskSystemPrompt, taskPrompt string
	switch mode {
	case agent.ModeGenerateDefinition:
		taskSystemPrompt = prompts.ComposeGenerateDefinitionSystemPrompt(proj)
		taskPrompt = prompts.ComposeGenerateDefinitionUserPrompt()
	case agent.ModeGenerateTasks:
		taskSystemPrompt = prompts.ComposeGenerateTasksSystemPrompt(proj)
		taskPrompt = prompts.ComposeGenerateTasksUserPrompt()
	}

	running, err := s.manager.StartAgent(agent.StartOptions{
		ProjectID:        req.ProjectId,
		ProjectName:      proj.Name,
		ProjectPath:      projectPath,
		ProjectColor:     proj.Color,
		Mode:             mode,
		TaskPrompt:       taskPrompt,
		TaskSystemPrompt: taskSystemPrompt,
		Rows:             int(req.Rows),
		Cols:             int(req.Cols),
		Sandbox:          resolveSandbox(req.Sandbox, proj),
	})
	if err != nil {
		return nil, err
	}

	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, projectPath)
	}

	return buildAgentStatus(running), nil
}

// startRetrofitMode launches a retrofit-definition session (v10 Torch):
// the agent folds the done tasks completed since the last retrofit into an
// updated project definition. Runs chat-scoped at the project root, exactly
// like the generate modes — visible and interruptible.
func (s *agentService) startRetrofitMode(req *pb.StartAgentRequest, projectPath string, proj *models.Project) (*pb.AgentStatus, error) {
	taskMgr := task.NewManager()
	window, err := taskMgr.RetrofitFoldWindow(projectPath)
	if err != nil {
		return nil, fmt.Errorf("failed to compute retrofit window: %w", err)
	}
	if len(window) == 0 {
		return nil, fmt.Errorf("no completed tasks to fold since the last retrofit")
	}

	retrofitTasks := make([]prompts.RetrofitTask, 0, len(window))
	for _, t := range window {
		retrofitTasks = append(retrofitTasks, prompts.NewRetrofitTask(t.TaskNumber, t.Title, t.Prompt, t.Success, t.FailureReason))
	}

	running, err := s.manager.StartAgent(agent.StartOptions{
		ProjectID:        req.ProjectId,
		ProjectName:      proj.Name,
		ProjectPath:      projectPath,
		ProjectColor:     proj.Color,
		Mode:             agent.ModeRetrofitDefinition,
		TaskPrompt:       prompts.ComposeRetrofitDefinitionUserPrompt(),
		TaskSystemPrompt: prompts.ComposeRetrofitDefinitionSystemPrompt(proj, retrofitTasks),
		Rows:             int(req.Rows),
		Cols:             int(req.Cols),
		Sandbox:          resolveSandbox(req.Sandbox, proj),
	})
	if err != nil {
		return nil, err
	}

	if s.watcher != nil {
		_ = s.watcher.WatchProject(req.ProjectId, projectPath)
	}

	return buildAgentStatus(running), nil
}

func (s *agentService) StopAgent(_ context.Context, req *pb.ProjectId) (*emptypb.Empty, error) {
	// v11 — a named session stops just that session; no session named stops
	// the project's run: the primary agent and any parallel run-all lanes.
	var err error
	if req.SessionId != "" {
		err = s.manager.StopAgentByUser(req.SessionId)
	} else {
		err = s.manager.StopRunByUser(req.ProjectId)
	}
	if err != nil {
		return nil, err
	}
	analytics.Track("agent_stopped", posthog.NewProperties().Set("origin", req.GetMeta().GetOrigin()))
	return &emptypb.Empty{}, nil
}

func (s *agentService) GetAgentStatus(_ context.Context, req *pb.ProjectId) (*pb.AgentStatus, error) {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		status := &pb.AgentStatus{
			ProjectId: req.ProjectId,
			SessionId: req.SessionId,
			IsRunning: false,
		}
		// Preflight refusals (e.g. sandbox_denied, #17) have no Process to
		// stream them — ride the status so clients render the issue banner
		// instead of a generic "unexpected error".
		if issue := s.manager.PreflightIssue(req.ProjectId); issue != nil {
			status.Issue = issueToProto(issue)
		}
		return status, nil
	}
	return buildAgentStatus(running), nil
}

// agentKey maps a (project, session) pair from a request onto the agent
// manager's slot key. An empty session ID addresses the project's primary
// agent — which is what every pre-v11 client sends.
func agentKey(projectID, sessionID string) string {
	if sessionID != "" {
		return sessionID
	}
	return projectID
}

func noAgentError(projectID, sessionID string) error {
	if sessionID != "" {
		return fmt.Errorf("no session running: %s", sessionID)
	}
	return fmt.Errorf("no agent running for project: %s", projectID)
}

// buildAgentStatus creates an AgentStatus proto from a RunningAgent.
func buildAgentStatus(running *agent.RunningAgent) *pb.AgentStatus {
	status := &pb.AgentStatus{
		ProjectId:     running.ProjectID,
		ProjectName:   running.ProjectName,
		Mode:          string(running.Mode),
		TaskNumber:    int32(running.TaskNumber),
		TaskTitle:     running.TaskTitle,
		IsRunning:     true,
		WildfirePhase: string(running.WildfirePhase),
		SessionId:     running.SessionID,
		Slot:          int32(running.Slot),
		Agent:         running.BackendName,
	}

	if !running.StartedAt.IsZero() {
		status.StartedAt = timestamppb.New(running.StartedAt)
	}

	if issue := running.Process.GetIssue(); issue != nil {
		status.Issue = issueToProto(issue)
	}
	activity, _ := running.Process.Activity()
	status.Activity = string(activity)

	return status
}

// issueToProto converts an agent.AgentIssue to a proto AgentIssue.
func issueToProto(issue *agent.AgentIssue) *pb.AgentIssue {
	if issue == nil {
		return nil
	}
	pbIssue := &pb.AgentIssue{
		IssueType:  string(issue.Type),
		DetectedAt: timestamppb.New(issue.DetectedAt),
		Message:    issue.Message,
	}
	if issue.ResetAt != nil {
		pbIssue.ResetAt = timestamppb.New(*issue.ResetAt)
	}
	if issue.CooldownUntil != nil {
		pbIssue.CooldownUntil = timestamppb.New(*issue.CooldownUntil)
	}
	if len(issue.Options) > 0 {
		pbIssue.Options = append([]string(nil), issue.Options...)
	}
	return pbIssue
}

func (s *agentService) SubscribeRawOutput(req *pb.SubscribeRawOutputRequest, stream grpc.ServerStreamingServer[pb.RawOutputChunk]) error {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return noAgentError(req.ProjectId, req.SessionId)
	}

	subID := uuid.New().String()
	// Atomic subscribe-and-snapshot. The previous "subscribe then
	// GetRawBuffer" pattern raced broadcastRaw — bytes broadcast in
	// between would arrive on both the snapshot and the live channel,
	// leaving a client-side vt10x replaying double-applied state.
	//
	// bytes_received (#0100) is the cursor — only bytes past this offset
	// are sent in the catch-up snapshot. 0 = send full buffer.
	snapshot, ch := running.Process.SubscribeRawFrom(subID, req.BytesReceived)
	defer running.Process.UnsubscribeRaw(subID)

	if len(snapshot) > 0 {
		if err := stream.Send(&pb.RawOutputChunk{
			ProjectId: req.ProjectId,
			Data:      snapshot,
		}); err != nil {
			return err
		}
	}

	for {
		select {
		case data, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(&pb.RawOutputChunk{
				ProjectId: req.ProjectId,
				Data:      data,
			}); err != nil {
				return err
			}
		case <-running.Process.Done():
			return nil
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

func (s *agentService) SubscribeScreen(req *pb.SubscribeScreenRequest, stream grpc.ServerStreamingServer[pb.ScreenBuffer]) error {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return noAgentError(req.ProjectId, req.SessionId)
	}

	subID := uuid.New().String()
	ch := running.Process.SubscribeScreen(subID)
	defer running.Process.UnsubscribeScreen(subID)

	// Send initial snapshot so the TUI sees the current screen when connecting
	if snapshot := running.Process.SnapshotScreen(); snapshot != nil {
		if err := stream.Send(&pb.ScreenBuffer{
			ProjectId:   snapshot.ProjectID,
			Lines:       snapshot.Lines,
			CursorRow:   int32(snapshot.CursorRow),
			CursorCol:   int32(snapshot.CursorCol),
			Rows:        int32(snapshot.Rows),
			Cols:        int32(snapshot.Cols),
			AnsiContent: snapshot.AnsiContent,
		}); err != nil {
			return err
		}
	}

	for {
		select {
		case update, ok := <-ch:
			if !ok {
				return nil
			}
			if err := stream.Send(&pb.ScreenBuffer{
				ProjectId:   update.ProjectID,
				Lines:       update.Lines,
				CursorRow:   int32(update.CursorRow),
				CursorCol:   int32(update.CursorCol),
				Rows:        int32(update.Rows),
				Cols:        int32(update.Cols),
				AnsiContent: update.AnsiContent,
			}); err != nil {
				return err
			}
		case <-running.Process.Done():
			return nil
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

func (s *agentService) SendInput(_ context.Context, req *pb.SendInputRequest) (*emptypb.Empty, error) {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return nil, noAgentError(req.ProjectId, req.SessionId)
	}

	if err := running.Process.SendInput(req.Data); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s *agentService) Resize(_ context.Context, req *pb.ResizeRequest) (*emptypb.Empty, error) {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return nil, noAgentError(req.ProjectId, req.SessionId)
	}

	if err := running.Process.Resize(int(req.Rows), int(req.Cols)); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s *agentService) GetScrollback(_ context.Context, req *pb.ScrollbackRequest) (*pb.ScrollbackLines, error) {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return nil, noAgentError(req.ProjectId, req.SessionId)
	}

	lines, total := running.Process.GetScrollback(int(req.Offset), int(req.Limit))
	return &pb.ScrollbackLines{
		Lines:      lines,
		TotalLines: int32(total),
	}, nil
}

func (s *agentService) SubscribeAgentIssues(req *pb.SubscribeAgentIssuesRequest, stream grpc.ServerStreamingServer[pb.AgentIssue]) error {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return noAgentError(req.ProjectId, req.SessionId)
	}

	subID := uuid.New().String()
	ch := running.Process.SubscribeIssues(subID)
	defer running.Process.UnsubscribeIssues(subID)

	// Send current issue immediately if any
	if issue := running.Process.GetIssue(); issue != nil {
		if err := stream.Send(issueToProto(issue)); err != nil {
			return err
		}
	}

	for {
		select {
		case issue, ok := <-ch:
			if !ok {
				return nil
			}
			pbIssue := issueToProto(issue)
			if pbIssue == nil {
				pbIssue = &pb.AgentIssue{IssueType: ""}
			}
			if err := stream.Send(pbIssue); err != nil {
				return err
			}
		case <-running.Process.Done():
			return nil
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

// resolveSandbox determines the sandbox backend to use.
// Priority: CLI override > project override > global default
// (see models.ResolveSandbox; a project set to "auto" follows the global).
func resolveSandbox(cliOverride string, proj *models.Project) string {
	projectValue := ""
	if proj != nil {
		projectValue = proj.Sandbox
	}
	global := ""
	if settings, err := config.LoadSettings(); err == nil && settings != nil {
		global = settings.Defaults.DefaultSandbox
	}
	return models.ResolveSandbox(cliOverride, projectValue, global)
}

func (s *agentService) ResumeAgent(_ context.Context, req *pb.ProjectId) (*pb.AgentStatus, error) {
	running, ok := s.manager.GetAgent(agentKey(req.ProjectId, req.SessionId))
	if !ok {
		return nil, noAgentError(req.ProjectId, req.SessionId)
	}
	running.Process.ClearIssue()
	return buildAgentStatus(running), nil
}
