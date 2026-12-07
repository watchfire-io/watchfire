package tui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/watchfire-io/watchfire/internal/config"
	pb "github.com/watchfire-io/watchfire/proto"
)

func connectDaemonCmd() tea.Cmd {
	return func() tea.Msg {
		info, err := config.LoadDaemonInfo()
		if err != nil || info == nil {
			return ErrorMsg{Err: fmt.Errorf("daemon not running")}
		}

		addr := fmt.Sprintf("%s:%d", info.Host, info.Port)
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to connect to daemon: %w", err)}
		}

		return DaemonConnectedMsg{Conn: conn}
	}
}

func loadProjectCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		project, err := client.GetProject(ctx, &pb.ProjectId{ProjectId: projectID})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to load project: %w", err)}
		}
		return ProjectLoadedMsg{Project: project}
	}
}

func loadTasksCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		// IncludeDeleted=true so the v6 trash filter mode can render
		// soft-deleted tasks without a second round trip. Active mode
		// drops them in TaskList.rebuild.
		resp, err := client.ListTasks(ctx, &pb.ListTasksRequest{
			ProjectId:      projectID,
			IncludeDeleted: true,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to load tasks: %w", err)}
		}

		// Best-effort: also fetch task files that failed to parse so the
		// status bar can warn about them. A failure here must not block the
		// task list, so the error is swallowed.
		var malformed []*pb.MalformedTask
		if mresp, merr := client.ListMalformedTasks(ctx, &pb.ListMalformedTasksRequest{
			ProjectId: projectID,
		}); merr == nil {
			malformed = mresp.Tasks
		}

		return TasksLoadedMsg{Tasks: resp.Tasks, Malformed: malformed}
	}
}

func getAgentStatusCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		resp, err := client.GetAgentStatus(ctx, &pb.ProjectId{ProjectId: projectID})
		if err != nil {
			if isConnectionLost(err) {
				return DaemonDisconnectedMsg{}
			}
			return AgentStatusMsg{Status: nil}
		}
		return AgentStatusMsg{Status: resp}
	}
}

func startAgentCmd(conn *grpc.ClientConn, projectID, mode string, taskNumber int32, rows, cols int) tea.Cmd {
	return startAgentRequestCmd(conn, buildStartAgentRequest(projectID, mode, taskNumber, rows, cols, false))
}

// buildStartAgentRequest assembles a StartAgent request. newSession (v11)
// asks the daemon to run a task alongside whatever is already running, in
// an additional session, instead of replacing the primary agent; false is
// the exact v10 request.
func buildStartAgentRequest(projectID, mode string, taskNumber int32, rows, cols int, newSession bool) *pb.StartAgentRequest {
	return &pb.StartAgentRequest{
		ProjectId:  projectID,
		Mode:       mode,
		TaskNumber: taskNumber,
		Rows:       int32(rows),
		Cols:       int32(cols),
		NewSession: newSession,
	}
}

func startAgentRequestCmd(conn *grpc.ClientConn, req *pb.StartAgentRequest) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		status, err := client.StartAgent(ctx, req)
		if err != nil {
			return AgentStartFailedMsg{Err: fmt.Errorf("failed to start agent: %w", err)}
		}
		return AgentStartedMsg{Status: status}
	}
}

func resumeAgentCmd(conn *grpc.ClientConn, projectID, sessionID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		status, err := client.ResumeAgent(ctx, &pb.ProjectId{ProjectId: projectID, SessionId: sessionID})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to resume agent: %w", err)}
		}
		return AgentStatusMsg{Status: status}
	}
}

// subscribeRawOutputCmd opens the daemon's SubscribeRawOutput stream
// and forwards each chunk to the TUI as a RawOutputMsg. Replaces the
// older subscribeScreen path — the TUI now drives its own vt10x so
// PgUp / Shift+arrows / wheel-up have scrollback to scroll into.
//
// sessionID (v11) selects which of the project's agents to follow; "" is
// the primary agent. gen is the model's stream generation at subscribe
// time and rides on every message so output from a stream the user has
// since switched away from is dropped instead of painted into the pane.
func subscribeRawOutputCmd(ctx context.Context, conn *grpc.ClientConn, projectID, sessionID string, gen, rows, cols int, program *programRef) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)

		// Resize the daemon PTY to match the TUI's viewport before
		// subscribing so the first bytes arrive at the right size and
		// the agent re-renders on SIGWINCH.
		if rows > 0 && cols > 0 {
			resizeCtx, resizeCancel := context.WithTimeout(ctx, 2*time.Second)
			_, _ = client.Resize(resizeCtx, &pb.ResizeRequest{
				ProjectId: projectID,
				Rows:      int32(rows),
				Cols:      int32(cols),
				SessionId: sessionID,
			})
			resizeCancel()
			time.Sleep(150 * time.Millisecond)
		}

		stream, err := client.SubscribeRawOutput(ctx, &pb.SubscribeRawOutputRequest{
			ProjectId: projectID,
			SessionId: sessionID,
		})
		if err != nil {
			if ctx.Err() != nil {
				return nil // The user switched sessions before the stream opened.
			}
			return ErrorMsg{Err: fmt.Errorf("failed to subscribe to raw output: %w", err)}
		}

		go func() {
			for {
				chunk, err := stream.Recv()
				if err != nil {
					// A stream this client canceled on purpose (session
					// switch, reconnect, quit) also ends with Canceled —
					// that is not a lost daemon.
					if ctx.Err() != nil {
						return
					}
					if isConnectionLost(err) {
						program.Send(DaemonDisconnectedMsg{})
					} else {
						program.Send(ScreenEndedMsg{Gen: gen})
					}
					return
				}
				program.Send(RawOutputMsg{Data: chunk.Data, Gen: gen})
			}
		}()

		return nil
	}
}

func subscribeAgentIssuesCmd(ctx context.Context, conn *grpc.ClientConn, projectID, sessionID string, gen int, program *programRef) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		stream, err := client.SubscribeAgentIssues(ctx, &pb.SubscribeAgentIssuesRequest{
			ProjectId: projectID,
			SessionId: sessionID,
		})
		if err != nil {
			return nil // Non-critical
		}

		go func() {
			for {
				issue, err := stream.Recv()
				if err != nil {
					return
				}
				program.Send(AgentIssueMsg{Issue: issue, Gen: gen})
			}
		}()

		return nil
	}
}

func stopAgentCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := client.StopAgent(ctx, &pb.ProjectId{ProjectId: projectID})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to stop agent: %w", err)}
		}
		return AgentStoppedMsg{}
	}
}

func sendInputCmd(conn *grpc.ClientConn, projectID, sessionID string, data []byte) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		_, _ = client.SendInput(ctx, &pb.SendInputRequest{
			ProjectId: projectID,
			Data:      data,
			SessionId: sessionID,
		})
		return nil
	}
}

// forwardEmulatorResponse pushes a chunk of bytes generated by the
// TUI-side terminal emulator (DA1/DSR/focus/mouse query responses)
// directly to the daemon's PTY. Called from the vtBuffer drain
// goroutine, so it does its own gRPC call rather than going through
// the tea.Cmd machinery.
func forwardEmulatorResponse(conn *grpc.ClientConn, projectID, sessionID string, data []byte) {
	if conn == nil || projectID == "" || len(data) == 0 {
		return
	}
	client := pb.NewAgentServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = client.SendInput(ctx, &pb.SendInputRequest{
		ProjectId: projectID,
		Data:      data,
		SessionId: sessionID,
	})
}

func resizeAgentCmd(conn *grpc.ClientConn, projectID, sessionID string, rows, cols int) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewAgentServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		_, _ = client.Resize(ctx, &pb.ResizeRequest{
			ProjectId: projectID,
			Rows:      int32(rows),
			Cols:      int32(cols),
			SessionId: sessionID,
		})
		return nil
	}
}

// buildCreateTaskRequest assembles a CreateTask request. Optional fields
// are only set when non-empty, so a task created without a finish override
// (v11) sends exactly the v10 request.
func buildCreateTaskRequest(projectID, title, prompt, criteria, status, agent, finish string) *pb.CreateTaskRequest {
	req := &pb.CreateTaskRequest{
		ProjectId: projectID,
		Title:     title,
		Prompt:    prompt,
		Status:    status,
	}
	if criteria != "" {
		req.AcceptanceCriteria = &criteria
	}
	if agent != "" {
		req.Agent = &agent
	}
	if finish != "" {
		req.Finish = &finish
	}
	return req
}

func createTaskCmd(conn *grpc.ClientConn, projectID, title, prompt, criteria, status, agent, finish string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		req := buildCreateTaskRequest(projectID, title, prompt, criteria, status, agent, finish)

		task, err := client.CreateTask(ctx, req)
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to create task: %w", err)}
		}
		return TaskSavedMsg{Task: task}
	}
}

// createTasksBatchCmd sends the quick-add text blob to the daemon, which
// parses it (each top-level bullet becomes one task) and creates every task
// through the validated TaskService path (v10 Torch).
func createTasksBatchCmd(conn *grpc.ClientConn, projectID, text, status string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		list, err := client.CreateTasksBatch(ctx, &pb.CreateTasksBatchRequest{
			ProjectId: projectID,
			Text:      text,
			Status:    status,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to create tasks: %w", err)}
		}
		return TasksBatchCreatedMsg{Tasks: list.Tasks}
	}
}

// buildUpdateTaskRequest maps the loose updates map onto an UpdateTask
// request. A key that is absent leaves the field untouched on the daemon;
// "finish" (v11) present with "" clears the per-task finish override.
func buildUpdateTaskRequest(projectID string, taskNumber int32, updates map[string]interface{}) *pb.UpdateTaskRequest {
	req := &pb.UpdateTaskRequest{
		ProjectId:  projectID,
		TaskNumber: taskNumber,
	}

	if v, ok := updates["title"].(string); ok {
		req.Title = &v
	}
	if v, ok := updates["prompt"].(string); ok {
		req.Prompt = &v
	}
	if v, ok := updates["criteria"].(string); ok {
		req.AcceptanceCriteria = &v
	}
	if v, ok := updates["status"].(string); ok {
		req.Status = &v
	}
	if v, ok := updates["success"].(bool); ok {
		req.Success = &v
	}
	if v, ok := updates["agent"].(string); ok {
		req.Agent = &v
	}
	if v, ok := updates["finish"].(string); ok {
		req.Finish = &v
	}
	return req
}

func updateTaskCmd(conn *grpc.ClientConn, projectID string, taskNumber int32, updates map[string]interface{}) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		req := buildUpdateTaskRequest(projectID, taskNumber, updates)

		task, err := client.UpdateTask(ctx, req)
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to update task: %w", err)}
		}
		return TaskSavedMsg{Task: task}
	}
}

func restoreTaskCmd(conn *grpc.ClientConn, projectID string, taskNumber int32) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_, err := client.RestoreTask(ctx, &pb.TaskId{
			ProjectId:  projectID,
			TaskNumber: taskNumber,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to restore task: %w", err)}
		}
		return TaskRestoredMsg{}
	}
}

func permanentDeleteTaskCmd(conn *grpc.ClientConn, projectID string, taskNumber int32) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_, err := client.PermanentDeleteTask(ctx, &pb.TaskId{
			ProjectId:  projectID,
			TaskNumber: taskNumber,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to permanently delete task: %w", err)}
		}
		return TaskPermanentDeletedMsg{}
	}
}

func deleteTaskCmd(conn *grpc.ClientConn, projectID string, taskNumber int32) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_, err := client.DeleteTask(ctx, &pb.TaskId{
			ProjectId:  projectID,
			TaskNumber: taskNumber,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to delete task: %w", err)}
		}
		return TaskDeletedMsg{}
	}
}

// retrofitCandidatesCmd fetches the folded-task archive candidates after a
// retrofit-definition session (dry run — nothing is archived). The count
// drives the confirm-gated "Archive N folded tasks" prompt.
func retrofitCandidatesCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		list, err := client.ArchiveRetrofitTasks(ctx, &pb.ArchiveRetrofitRequest{
			ProjectId: projectID,
			DryRun:    true,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to list folded tasks: %w", err)}
		}
		return RetrofitCandidatesMsg{Count: len(list.Tasks)}
	}
}

// archiveRetrofitTasksCmd archives the folded done tasks to Trash. Only
// dispatched after the user confirmed the confirmRetrofitArchive prompt.
func archiveRetrofitTasksCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		list, err := client.ArchiveRetrofitTasks(ctx, &pb.ArchiveRetrofitRequest{
			ProjectId: projectID,
			DryRun:    false,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to archive folded tasks: %w", err)}
		}
		return RetrofitArchivedMsg{Count: len(list.Tasks)}
	}
}

// reorderTasksCmd dispatches TaskService.ReorderTasks with the full new
// ordered list of active task numbers. On success the dispatcher accepts
// the response as authoritative; on failure the dispatcher reverts the
// optimistic local swap and surfaces a toast.
func reorderTasksCmd(conn *grpc.ClientConn, projectID string, taskNumbers []int32, focused int32) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		resp, err := client.ReorderTasks(ctx, &pb.ReorderTasksRequest{
			ProjectId:   projectID,
			TaskNumbers: taskNumbers,
		})
		if err != nil {
			return ReorderFailedMsg{Err: err, Focused: focused}
		}
		return ReorderCompletedMsg{Tasks: resp.Tasks, Focused: focused}
	}
}

// buildUpdateProjectRequest maps the loose updates map onto an
// UpdateProject request. "workflow" (v11) carries a whole ProjectWorkflow
// block: the daemon replaces the stored block with it, so callers must
// pass the complete current block with their change applied (see
// SettingsForm.CurrentWorkflowConfig), never a partial one.
func buildUpdateProjectRequest(projectID string, updates map[string]interface{}) *pb.UpdateProjectRequest {
	req := &pb.UpdateProjectRequest{
		ProjectId: projectID,
	}

	if v, ok := updates["name"].(string); ok {
		req.Name = &v
	}
	if v, ok := updates["color"].(string); ok {
		req.Color = &v
	}
	if v, ok := updates["default_agent"].(string); ok {
		req.DefaultAgent = &v
	}
	if v, ok := updates["definition"].(string); ok {
		req.Definition = &v
	}
	if v, ok := updates["auto_merge"].(bool); ok {
		req.AutoMerge = &v
	}
	if v, ok := updates["auto_delete_branch"].(bool); ok {
		req.AutoDeleteBranch = &v
	}
	if v, ok := updates["auto_start_tasks"].(bool); ok {
		req.AutoStartTasks = &v
	}
	if v, ok := updates["notifications_muted"].(bool); ok {
		req.NotificationsMuted = &v
	}
	if v, ok := updates["sandbox"].(string); ok {
		req.Sandbox = &v
	}
	if v, ok := updates["status"].(string); ok {
		req.Status = &v
	}
	if v, ok := updates["notifications"].(*pb.ProjectNotifications); ok {
		req.Notifications = v
	}
	if v, ok := updates["workflow"].(*pb.ProjectWorkflow); ok && v != nil {
		req.Workflow = v
	}
	return req
}

func updateProjectCmd(conn *grpc.ClientConn, projectID string, updates map[string]interface{}) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		req := buildUpdateProjectRequest(projectID, updates)

		project, err := client.UpdateProject(ctx, req)
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to update project: %w", err)}
		}
		return ProjectSavedMsg{Project: project}
	}
}

// regenerateProjectIDCmd dispatches the danger-zone "regenerate ID" RPC.
// On success the daemon emits a ProjectChanged event; the response carries
// the freshly-minted project so the TUI updates without a re-fetch.
func regenerateProjectIDCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		project, err := client.RegenerateProjectId(ctx, &pb.ProjectId{ProjectId: projectID})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to regenerate project id: %w", err)}
		}
		return ProjectSavedMsg{Project: project}
	}
}

// resetTaskNumberingCmd dispatches the danger-zone "reset numbering" RPC.
func resetTaskNumberingCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		project, err := client.ResetTaskNumbering(ctx, &pb.ProjectId{ProjectId: projectID})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to reset task numbering: %w", err)}
		}
		return ProjectSavedMsg{Project: project}
	}
}

// unregisterProjectCmd drops the project from the global index.
func unregisterProjectCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := client.UnregisterProject(ctx, &pb.ProjectId{ProjectId: projectID}); err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to unregister project: %w", err)}
		}
		return StatusMsg{Text: "Project unregistered. Local files preserved."}
	}
}

// setGitHubAutoPRScopeCmd toggles the project's membership in the global
// `integrations.yaml` → `github.project_scopes` list.
func setGitHubAutoPRScopeCmd(conn *grpc.ClientConn, projectID string, enabled bool) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := client.SetGitHubAutoPRScope(ctx, &pb.SetGitHubAutoPRScopeRequest{
			ProjectId: projectID,
			Enabled:   enabled,
		}); err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to update GitHub auto-PR scope: %w", err)}
		}
		if enabled {
			return StatusMsg{Text: "GitHub auto-PR enabled for this project."}
		}
		return StatusMsg{Text: "GitHub auto-PR disabled for this project."}
	}
}

// setProjectIntegrationBindingsCmd persists the per-project Slack channel
// + Discord guild bindings on the project YAML.
func setProjectIntegrationBindingsCmd(conn *grpc.ClientConn, projectID, slackChannel, discordGuildID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		project, err := client.SetProjectIntegrationBindings(ctx, &pb.SetProjectIntegrationBindingsRequest{
			ProjectId:      projectID,
			SlackChannel:   slackChannel,
			DiscordGuildId: discordGuildID,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to update project integration bindings: %w", err)}
		}
		return ProjectSavedMsg{Project: project}
	}
}

func listLogsCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewLogServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		resp, err := client.ListLogs(ctx, &pb.ListLogsRequest{
			ProjectId: projectID,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to list logs: %w", err)}
		}
		return LogsLoadedMsg{Logs: resp.Logs}
	}
}

func getLogCmd(conn *grpc.ClientConn, projectID, logID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewLogServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		resp, err := client.GetLog(ctx, &pb.GetLogRequest{
			ProjectId: projectID,
			LogId:     logID,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to get log: %w", err)}
		}
		return LogContentMsg{Entry: resp.Entry, Content: resp.Content}
	}
}

func deleteLogCmd(conn *grpc.ClientConn, projectID, logID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewLogServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		_, err := client.DeleteLog(ctx, &pb.DeleteLogRequest{
			ProjectId: projectID,
			LogId:     logID,
		})
		return LogDeletedMsg{LogID: logID, Err: err}
	}
}

func spinnerTick() tea.Cmd {
	return tea.Tick(80*time.Millisecond, func(_ time.Time) tea.Msg {
		return spinnerTickMsg{}
	})
}

func pollAgentStatusTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(_ time.Time) tea.Msg {
		return TickMsg{}
	})
}

func clearErrorAfter(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(_ time.Time) tea.Msg {
		return ClearErrorMsg{}
	})
}

func clearSavedAfter(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(_ time.Time) tea.Msg {
		return ClearSavedMsg{}
	})
}

func reconnectTick() tea.Cmd {
	return tea.Tick(3*time.Second, func(_ time.Time) tea.Msg {
		return ReconnectMsg{}
	})
}

func getSettingsCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSettingsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		settings, err := client.GetSettings(ctx, &emptypb.Empty{})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to load settings: %w", err)}
		}
		return SettingsLoadedMsg{Settings: settings}
	}
}

// updateGlobalSettingsCmd sends an UpdateSettings RPC. defaultAgent is a
// pointer so callers can omit it; when non-nil (including empty) the defaults
// block is sent. agents carries a merge of agent path edits; nil means no
// change. notifications, when non-nil, replaces the notifications block in
// defaults; the daemon validates it before persisting and rolls back on
// malformed quiet-hours values. terminalShell, when non-nil, sets the GUI
// in-app terminal's shell path (issue #32) — empty string clears it back to
// $SHELL autodetection, non-empty must be an executable file. Any of these
// nil → no change for that field.
func updateGlobalSettingsCmd(conn *grpc.ClientConn, defaultAgent *string, agents map[string]string, notifications *pb.NotificationsConfig, terminalShell *string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSettingsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		req := &pb.UpdateSettingsRequest{}
		if defaultAgent != nil || notifications != nil || terminalShell != nil {
			// Load current defaults so we don't zero out the other fields.
			cur, err := client.GetSettings(ctx, &emptypb.Empty{})
			if err != nil {
				return ErrorMsg{Err: fmt.Errorf("failed to load settings: %w", err)}
			}
			d := cur.Defaults
			if d == nil {
				d = &pb.DefaultsConfig{}
			}
			if defaultAgent != nil {
				d.DefaultAgent = *defaultAgent
			}
			if notifications != nil {
				d.Notifications = notifications
			}
			if terminalShell != nil {
				d.TerminalShell = *terminalShell
			}
			req.Defaults = d
		}
		if agents != nil {
			req.Agents = make(map[string]*pb.AgentConfig, len(agents))
			for name, path := range agents {
				req.Agents[name] = &pb.AgentConfig{Path: path}
			}
		}

		settings, err := client.UpdateSettings(ctx, req)
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to save settings: %w", err)}
		}
		return SettingsSavedMsg{Settings: settings}
	}
}

// updateGlobalSandboxCmd sets the global sandbox default (v11.1): "auto"
// (sandboxed) or "none". The other defaults are re-sent unchanged.
func updateGlobalSandboxCmd(conn *grpc.ClientConn, value string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSettingsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cur, err := client.GetSettings(ctx, &emptypb.Empty{})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to load settings: %w", err)}
		}
		d := cur.Defaults
		if d == nil {
			d = &pb.DefaultsConfig{}
		}
		d.DefaultSandbox = value
		settings, err := client.UpdateSettings(ctx, &pb.UpdateSettingsRequest{Defaults: d})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("failed to save settings: %w", err)}
		}
		return SettingsSavedMsg{Settings: settings}
	}
}

// getMcpClientStatusCmd fetches the MCP onboarding state of every known coding
// agent harness plus the generic Custom snippet (v9.0 Firestorm). Errors are
// carried on the message rather than routed through ErrorMsg so the MCP section
// can render them inline without stealing the status bar.
func getMcpClientStatusCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSettingsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		list, err := client.GetMcpClientStatus(ctx, &emptypb.Empty{})
		if err != nil {
			return McpClientStatusLoadedMsg{Err: fmt.Errorf("failed to load MCP client status: %w", err)}
		}
		return McpClientStatusLoadedMsg{List: list}
	}
}

// installMcpClientCmd registers `watchfire mcp serve` with one harness. The
// daemon writes the config (it runs as the same user), and reports install
// problems as a normal response with configured=false plus manual
// instructions — only an unknown client key is a gRPC error.
func installMcpClientCmd(conn *grpc.ClientConn, mcpClient string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSettingsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		st, err := client.InstallMcpClient(ctx, &pb.InstallMcpClientRequest{
			Meta:   &pb.RequestMeta{Origin: "tui"},
			Client: mcpClient,
		})
		if err != nil {
			return McpClientInstalledMsg{Client: mcpClient, Err: fmt.Errorf("failed to install MCP client: %w", err)}
		}
		return McpClientInstalledMsg{Client: mcpClient, Status: st}
	}
}

// mcpSpinnerTick drives the MCP section's install spinner.
func mcpSpinnerTick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(_ time.Time) tea.Msg {
		return mcpSpinnerTickMsg{}
	})
}

func fetchGitInfoCmd(conn *grpc.ClientConn, projectID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewProjectServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		info, err := client.GetGitInfo(ctx, &pb.ProjectId{ProjectId: projectID})
		if err != nil {
			return nil // Non-critical
		}
		return GitInfoMsg{Info: info}
	}
}

func checkDaemonUpdateCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewDaemonServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		resp, err := client.GetStatus(ctx, &emptypb.Empty{})
		if err != nil {
			return nil
		}
		// DaemonStatusMsg carries both the update notice and the v11
		// api_level the TUI gates its newer features on.
		return DaemonStatusMsg{Status: resp}
	}
}

// ── v11 sessions ─────────────────────────────────────────────────

// listSessionsCmd fetches the project's sessions: running agents plus
// finished work waiting for a finish action. seq orders responses so a
// slow, older one can never overwrite a newer view. Errors are swallowed
// like the agent-status poll — the next tick retries.
func listSessionsCmd(conn *grpc.ClientConn, projectID string, seq int) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSessionServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		resp, err := client.ListSessions(ctx, &pb.ListSessionsRequest{ProjectId: projectID})
		if err != nil {
			return nil
		}
		return SessionsLoadedMsg{Sessions: resp.Sessions, Seq: seq}
	}
}

// startSessionCmd starts a hand-started session (taskNumber == 0) or
// resumes the stopped session behind taskNumber.
func startSessionCmd(conn *grpc.ClientConn, req *pb.StartSessionRequest) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSessionServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()

		sess, err := client.StartSession(ctx, req)
		return SessionStartedMsg{Session: sess, Err: err}
	}
}

func stopSessionCmd(conn *grpc.ClientConn, projectID, sessionID string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSessionServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		_, err := client.StopSession(ctx, &pb.SessionRef{ProjectId: projectID, SessionId: sessionID})
		return SessionStoppedMsg{SessionID: sessionID, Err: err}
	}
}

// finishSessionCmd applies a finish action. The daemon stops a still-running
// agent first (up to 20s) and a PR/push talks to the network, hence the
// generous timeout.
func finishSessionCmd(conn *grpc.ClientConn, projectID string, taskNumber int32, action string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewSessionServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		defer cancel()

		t, err := client.FinishSession(ctx, &pb.FinishSessionRequest{
			ProjectId:  projectID,
			TaskNumber: taskNumber,
			Action:     action,
		})
		return SessionFinishedMsg{TaskNumber: taskNumber, Action: action, Task: t, Err: err}
	}
}

// ── v11 GitHub issue import ──────────────────────────────────────

func listGitHubIssuesCmd(conn *grpc.ClientConn, projectID, query string, seq int) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		list, err := client.ListGitHubIssues(ctx, &pb.ListGitHubIssuesRequest{
			ProjectId: projectID,
			Query:     query,
		})
		return GitHubIssuesLoadedMsg{List: list, Seq: seq, Err: err}
	}
}

func importGitHubIssuesCmd(conn *grpc.ClientConn, req *pb.ImportGitHubIssuesRequest) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewTaskServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		resp, err := client.ImportGitHubIssues(ctx, req)
		return GitHubIssuesImportedMsg{Resp: resp, Err: err}
	}
}

// isConnectionLost checks if a gRPC error indicates the server is gone.
func isConnectionLost(err error) bool {
	code := status.Code(err)
	return code == codes.Unavailable || code == codes.Canceled
}

// listIntegrationsCmd loads the IntegrationsConfig for the overlay.
// v7.0 Relay.
func listIntegrationsCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cfg, err := client.ListIntegrations(ctx, &pb.ListIntegrationsRequest{})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("list integrations: %w", err)}
		}
		return IntegrationsLoadedMsg{Config: cfg}
	}
}

// saveIntegrationCmd dispatches a SaveIntegration RPC. The caller
// chooses the oneof body via the `payload` arg.
func saveIntegrationCmd(conn *grpc.ClientConn, payload interface{}) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		req := &pb.SaveIntegrationRequest{}
		switch p := payload.(type) {
		case *pb.WebhookIntegration:
			req.Payload = &pb.SaveIntegrationRequest_Webhook{Webhook: p}
		case *pb.SlackIntegration:
			req.Payload = &pb.SaveIntegrationRequest_Slack{Slack: p}
		case *pb.DiscordIntegration:
			req.Payload = &pb.SaveIntegrationRequest_Discord{Discord: p}
		case *pb.GitHubIntegration:
			req.Payload = &pb.SaveIntegrationRequest_Github{Github: p}
		case *pb.TelegramIntegration:
			req.Payload = &pb.SaveIntegrationRequest_Telegram{Telegram: p}
		default:
			return ErrorMsg{Err: fmt.Errorf("save: unknown payload type")}
		}
		cfg, err := client.SaveIntegration(ctx, req)
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("save integration: %w", err)}
		}
		return IntegrationsLoadedMsg{Config: cfg}
	}
}

// deleteIntegrationCmd dispatches a DeleteIntegration RPC.
func deleteIntegrationCmd(conn *grpc.ClientConn, kind pb.IntegrationKind, id string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cfg, err := client.DeleteIntegration(ctx, &pb.DeleteIntegrationRequest{Kind: kind, Id: id})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("delete integration: %w", err)}
		}
		return IntegrationsLoadedMsg{Config: cfg}
	}
}

// testIntegrationCmd dispatches a TestIntegration RPC.
func testIntegrationCmd(conn *grpc.ClientConn, kind pb.IntegrationKind, id string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		resp, err := client.TestIntegration(ctx, &pb.TestIntegrationRequest{Kind: kind, Id: id})
		if err != nil {
			return IntegrationTestedMsg{OK: false, Message: err.Error()}
		}
		return IntegrationTestedMsg{OK: resp.GetOk(), Message: resp.GetMessage(), StatusCode: resp.GetStatusCode()}
	}
}

// getInboundStatusCmd dispatches the v8.0 Echo GetInboundStatus RPC.
// Returns the status payload through InboundStatusLoadedMsg so the
// IntegrationsForm's Inbound tab can render the live "listening" pill +
// per-provider last-delivery timestamps.
func getInboundStatusCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := client.GetInboundStatus(ctx, &pb.GetInboundStatusRequest{})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("get inbound status: %w", err)}
		}
		return InboundStatusLoadedMsg{Status: st}
	}
}

// saveInboundConfigCmd persists the v8.0 Echo InboundConfig and triggers
// an Echo-server restart on the daemon side. Returns the post-restart
// status so the form refreshes its bind-state pill in the same hop.
func saveInboundConfigCmd(conn *grpc.ClientConn, cfg *pb.InboundConfig) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := client.SaveInboundConfig(ctx, &pb.SaveInboundConfigRequest{Config: cfg})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("save inbound config: %w", err)}
		}
		return InboundStatusLoadedMsg{Status: st}
	}
}

// beginTelegramPairingCmd mints a one-time Telegram pairing code
// (v10.0 Torch). RPC errors ride back inside the message — the common
// failure ("bridge not running — enable Telegram and store a token
// first") is a normal state the overlay reports inline.
func beginTelegramPairingCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		resp, err := client.BeginTelegramPairing(ctx, &pb.BeginTelegramPairingRequest{})
		if err != nil {
			return TelegramPairingBeganMsg{Err: err}
		}
		return TelegramPairingBeganMsg{Resp: resp}
	}
}

// getTelegramPairingStatusCmd polls the Telegram pairing lifecycle.
func getTelegramPairingStatusCmd(conn *grpc.ClientConn) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := client.GetTelegramPairingStatus(ctx, &pb.GetTelegramPairingStatusRequest{})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("get telegram pairing status: %w", err)}
		}
		return TelegramPairingStatusMsg{Status: st}
	}
}

// telegramPairingPollTick schedules the next pairing-status poll. The
// msg handler re-arms it only while the overlay is open and the code is
// still pending, so the loop dies naturally on pair / expiry / close.
func telegramPairingPollTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg {
		return telegramPairingPollTickMsg{}
	})
}

// revokeTelegramChatCmd removes one chat from the paired allowlist.
// Returns the refreshed IntegrationsConfig through the standard
// IntegrationsLoadedMsg so the rows rebuild.
func revokeTelegramChatCmd(conn *grpc.ClientConn, chatID int64) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		cfg, err := client.RevokeTelegramChat(ctx, &pb.RevokeTelegramChatRequest{ChatId: chatID})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("revoke telegram chat: %w", err)}
		}
		return IntegrationsLoadedMsg{Config: cfg}
	}
}

// beginOAuthCmd kicks off a v8.x OAuth bot-token install. Returns the
// authorize URL through OAuthBeganMsg so the TUI can surface a "open
// the URL in your browser" prompt; the daemon also fires a best-effort
// browser launch on its side.
func beginOAuthCmd(conn *grpc.ClientConn, provider pb.OAuthProvider, channel string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := client.BeginOAuth(ctx, &pb.BeginOAuthRequest{
			Provider:       provider,
			DefaultChannel: channel,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("begin oauth: %w", err)}
		}
		return OAuthBeganMsg{Provider: provider, AuthorizeURL: resp.GetAuthorizeUrl(), RedirectURI: resp.GetRedirectUri()}
	}
}

// getOAuthStatusCmd polls the per-provider OAuth state.
func getOAuthStatusCmd(conn *grpc.ClientConn, provider pb.OAuthProvider) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, err := client.GetOAuthStatus(ctx, &pb.GetOAuthStatusRequest{Provider: provider})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("get oauth status: %w", err)}
		}
		return OAuthStatusLoadedMsg{Status: st}
	}
}

// postOAuthHelloCmd posts a one-shot "hello" message through the
// captured bot token. Surfaces the result for confirmation.
func postOAuthHelloCmd(conn *grpc.ClientConn, provider pb.OAuthProvider, channel string) tea.Cmd {
	return func() tea.Msg {
		client := pb.NewIntegrationsServiceClient(conn)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp, err := client.PostOAuthHello(ctx, &pb.PostOAuthHelloRequest{
			Provider: provider,
			Channel:  channel,
		})
		if err != nil {
			return ErrorMsg{Err: fmt.Errorf("post oauth hello: %w", err)}
		}
		return OAuthHelloPostedMsg{Provider: provider, OK: resp.GetOk(), Message: resp.GetMessage()}
	}
}
