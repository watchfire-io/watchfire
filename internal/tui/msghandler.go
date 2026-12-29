package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	grpcstatus "google.golang.org/grpc/status"

	pb "github.com/watchfire-io/watchfire/proto"
)

// grpcErrText strips the "rpc error: code = … desc = …" wrapper off a
// gRPC error so overlay status lines show only the human message.
func grpcErrText(err error) string {
	if err == nil {
		return ""
	}
	if st, ok := grpcstatus.FromError(err); ok {
		return st.Message()
	}
	return err.Error()
}

// sameActiveTaskSet reports whether the two task slices contain the same
// active (non-deleted) task numbers, ignoring order. Used by the
// TasksLoadedMsg handler to decide whether to honour the in-flight
// reorder's optimistic ordering or accept the incoming list — when a
// concurrent create/delete shifted the set, the optimistic order is
// already stale and the server wins.
func sameActiveTaskSet(a, b []*pb.Task) bool {
	count := func(tasks []*pb.Task) map[int32]struct{} {
		m := make(map[int32]struct{}, len(tasks))
		for _, t := range tasks {
			if t != nil && t.GetDeletedAt() == nil {
				m[t.TaskNumber] = struct{}{}
			}
		}
		return m
	}
	ca, cb := count(a), count(b)
	if len(ca) != len(cb) {
		return false
	}
	for n := range ca {
		if _, ok := cb[n]; !ok {
			return false
		}
	}
	return true
}

// handleMessages processes non-key, non-mouse messages in the Update loop.
// Returns the updated model and commands, and a bool indicating if the message was handled.
func (m *Model) handleMessage(msg tea.Msg) (bool, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {

	// ── Daemon connection ──────────────────────────────────────────
	case DaemonConnectedMsg:
		m.conn = msg.Conn
		m.connected = true
		m.reconnectAttempts = 0
		m.streamCancel()
		m.streamCtx, m.streamCancel = context.WithCancel(context.Background())
		// Forward terminal-query responses (DA1, DSR, focus, mouse, …)
		// from the TUI's emulator back to the daemon's PTY so the agent
		// gets answers it's waiting for. Without this, claude blocks on
		// startup after emitting \x1b[c.
		//
		// v11 — a fresh connection always starts on the primary agent
		// (session ids do not survive a daemon restart), and the daemon's
		// api level is unknown until GetStatus answers, so every v11
		// surface stays hidden until then.
		m.streamGen++
		if m.attachedSessionID != "" {
			m.attachedSessionID = ""
			m.taskList.SetAttachedSession("", false)
			m.sessList().SetAttachedSession("", true)
			m.terminal.Clear()
			m.terminal.SetIssue(nil)
			m.terminal.SetAgentStatus(nil)
			m.currentIssue = nil
		}
		m.daemonStatusKnown = false
		m.daemonAPILevel = 0
		m.settingsForm.SetWorkflowEnabled(false)
		m.sessions = nil
		m.taskList.SetSessions(nil)
		m.sessList().SetSessions(nil)
		m.installInputForwarder()
		cmds = append(cmds,
			loadProjectCmd(m.conn, m.projectID),
			loadTasksCmd(m.conn, m.projectID),
			getAgentStatusCmd(m.conn, m.projectID),
			checkDaemonUpdateCmd(m.conn),
			fetchGitInfoCmd(m.conn, m.projectID),
		)
		return true, tea.Batch(cmds...)

	case UpdateAvailableMsg:
		m.updateVersion = msg.Version
		return true, nil

	case DaemonStatusMsg:
		return true, m.applyDaemonStatus(msg.Status)

	// ── v11 sessions / finish / issue import ───────────────────────
	case SessionsLoadedMsg:
		return true, m.applySessions(msg)

	case SessionStartedMsg:
		return true, m.handleSessionStarted(msg)

	case SessionStoppedMsg:
		if msg.Err != nil {
			m.err = fmt.Errorf("failed to stop session: %s", grpcErrText(msg.Err))
			cmds = append(cmds, clearErrorAfter(clearErrorTimeout))
		}
		cmds = append(cmds, m.refreshSessionsCmd())
		if m.conn != nil {
			cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
		}
		return true, tea.Batch(cmds...)

	case SessionFinishedMsg:
		return true, m.handleSessionFinished(msg)

	case PullRequestsRefreshedMsg:
		return true, m.handlePullRequestsRefreshed(msg)

	case GitHubIssuesLoadedMsg:
		m.handleIssuesLoaded(msg)
		return true, nil

	case GitHubIssuesImportedMsg:
		return true, m.handleIssuesImported(msg)

	case DaemonDisconnectedMsg:
		m.connected = false
		m.subscribed = false
		m.agentPolling = false
		m.spinnerRunning = false
		m.agentStatus = nil
		m.reconnectAttempts++
		if m.conn != nil {
			_ = m.conn.Close()
			m.conn = nil
		}
		return true, reconnectTick()

	case ReconnectMsg:
		if !m.connected {
			cmds = append(cmds, connectDaemonCmd())
		}
		return true, tea.Batch(cmds...)

	// ── Project data ───────────────────────────────────────────────
	case GitInfoMsg:
		m.gitInfo = msg.Info
		return true, nil

	case ProjectLoadedMsg:
		m.project = msg.Project
		m.definitionView.SetContent(msg.Project.Definition)
		m.settingsForm.SetWorkflowEnabled(m.v11())
		m.settingsForm.LoadFromProject(msg.Project)
		m.taskList.SetProjectDefaultAgent(msg.Project.DefaultAgent)
		return true, nil

	case ProjectSavedMsg:
		m.project = msg.Project
		m.definitionView.SetContent(msg.Project.Definition)
		m.settingsForm.LoadFromProject(msg.Project)
		m.taskList.SetProjectDefaultAgent(msg.Project.DefaultAgent)
		m.showSaved = true
		cmds = append(cmds, clearSavedAfter(clearSavedTimeout))
		return true, tea.Batch(cmds...)

	// ── Task data ──────────────────────────────────────────────────
	case TasksLoadedMsg:
		// While a Shift+↑/↓ reorder is in flight, a poll-driven refresh
		// whose task-number set matches the optimistic order is dropped:
		// accepting it would snap the moved row back to the server's
		// pre-RPC slot before the RPC response lands. If the sets
		// diverge (a task was created / deleted concurrently) the
		// server view wins — the optimistic order is already invalid.
		if m.inFlightReorder && sameActiveTaskSet(m.tasks, msg.Tasks) {
			return true, nil
		}
		m.tasks = msg.Tasks
		m.malformedTasks = msg.Malformed
		m.taskList.SetTasks(msg.Tasks)
		m.taskList.SetAgentStatus(m.agentStatus)
		m.sessList().SetTasks(msg.Tasks)
		return true, nil

	case TaskSavedMsg:
		m.activeOverlay = overlayNone
		m.taskForm = nil
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
		return true, tea.Batch(cmds...)

	case TasksBatchCreatedMsg:
		m.activeOverlay = overlayNone
		m.quickAddForm = nil
		numbers := make([]string, 0, len(msg.Tasks))
		for _, t := range msg.Tasks {
			numbers = append(numbers, fmt.Sprintf("#%04d", t.TaskNumber))
		}
		m.statusMessage = fmt.Sprintf("Created %d task%s: %s",
			len(msg.Tasks), plural(len(msg.Tasks)), strings.Join(numbers, " "))
		m.showSaved = true
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID), clearSavedAfter(clearSavedTimeout))
		return true, tea.Batch(cmds...)

	case TaskDeletedMsg:
		m.confirmMode = confirmNone
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
		return true, tea.Batch(cmds...)

	case TaskRestoredMsg:
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
		return true, tea.Batch(cmds...)

	case TaskPermanentDeletedMsg:
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID))
		return true, tea.Batch(cmds...)

	// ── Agent status ───────────────────────────────────────────────
	case AgentStatusMsg:
		return true, m.handleAgentStatus(msg)

	case AgentStartedMsg:
		// v11 — a task started alongside the running agent (new_session)
		// comes back as an additional session. It is not the primary
		// agent: m.agentStatus stays untouched and the terminal attaches
		// to the new session instead.
		if msg.Status != nil && msg.Status.SessionId != "" {
			m.upsertSession(sessionFromStatus(msg.Status))
			cmds = append(cmds,
				m.ensurePolling(),
				m.ensureSpinner(),
				m.switchTerminal(msg.Status.SessionId),
				loadTasksCmd(m.conn, m.projectID),
			)
			return true, tea.Batch(cmds...)
		}
		m.agentStatus = msg.Status
		m.taskList.SetAgentStatus(msg.Status)
		// While another session is attached the pane keeps following it;
		// only the primary view is reset for the freshly started agent.
		if m.attachedSessionID == "" {
			m.terminal.SetAgentStatus(msg.Status)
			m.terminal.Clear()
			m.subscribed = false
		}
		cmds = append(cmds, getAgentStatusCmd(m.conn, m.projectID), m.refreshSessionsCmd())
		return true, tea.Batch(cmds...)

	case AgentStoppedMsg:
		m.agentStatus = nil
		m.agentPolling = false
		m.autoStartDone = false // allow chat to auto-start again after wildfire/task ends
		m.taskList.SetAgentStatus(nil)
		if m.attachedSessionID == "" {
			m.subscribed = false
			m.terminal.SetAgentStatus(nil)
		}
		// v11 — additional sessions keep the poll and spinner loops alive;
		// with none running this is the v10 reset.
		if m.anySessionRunning() {
			m.agentPolling = true
		} else {
			m.spinnerRunning = false
		}
		cmds = append(cmds, loadTasksCmd(m.conn, m.projectID), m.refreshSessionsCmd())
		return true, tea.Batch(cmds...)

	// ── Terminal output ────────────────────────────────────────────
	case RawOutputMsg:
		if msg.Gen != m.streamGen {
			return true, nil // from a stream the terminal has switched away from
		}
		m.terminal.WriteRaw(msg.Data)
		return true, nil

	case ScreenEndedMsg:
		if msg.Gen != m.streamGen {
			return true, nil
		}
		m.subscribed = false
		m.endedRun = m.streamRun
		cmds = append(cmds, getAgentStatusCmd(m.conn, m.projectID), m.refreshSessionsCmd())
		return true, tea.Batch(cmds...)

	// ── Agent issues ───────────────────────────────────────────────
	case AgentIssueMsg:
		if msg.Gen != m.streamGen {
			return true, nil
		}
		if msg.Issue.IssueType == "" {
			m.currentIssue = nil
			m.terminal.SetIssue(nil)
		} else {
			m.currentIssue = msg.Issue
			m.terminal.SetIssue(msg.Issue)
		}
		return true, nil

	// ── Spinner tick ──────────────────────────────────────────────
	case spinnerTickMsg:
		if (m.agentStatus != nil && m.agentStatus.IsRunning) || m.anySessionRunning() {
			m.taskList.Tick()
			m.sessList().Tick()
			cmds = append(cmds, spinnerTick())
		} else {
			m.spinnerRunning = false
		}
		return true, tea.Batch(cmds...)

	// ── Polling tick ───────────────────────────────────────────────
	case TickMsg:
		m.pollTickPending = false
		if m.connected && m.agentPolling {
			m.pollTickPending = true
			cmds = append(cmds,
				getAgentStatusCmd(m.conn, m.projectID),
				loadTasksCmd(m.conn, m.projectID),
				pollAgentStatusTick(),
				// v11 — the session list rides the same cadence (nil
				// against an older daemon).
				m.refreshSessionsCmd(),
			)
		}
		return true, tea.Batch(cmds...)

	case AgentStartFailedMsg:
		m.err = msg.Err
		cmds = append(cmds, clearErrorAfter(5*time.Second))
		// Refresh status: a preflight refusal (e.g. sandbox_denied) is
		// recorded daemon-side and rides AgentStatus.issue, giving a
		// persistent banner beyond the transient status-bar error.
		if m.connected {
			cmds = append(cmds, getAgentStatusCmd(m.conn, m.projectID))
		}
		return true, tea.Batch(cmds...)

	// ── Error handling ─────────────────────────────────────────────
	case ErrorMsg:
		if !m.connected && m.reconnectAttempts > 0 {
			m.reconnectAttempts++
			return true, reconnectTick()
		}
		m.err = msg.Err
		cmds = append(cmds, clearErrorAfter(5*time.Second))
		return true, tea.Batch(cmds...)

	case ClearErrorMsg:
		m.err = nil
		return true, nil

	case ClearSavedMsg:
		m.showSaved = false
		m.statusMessage = ""
		return true, nil

	case StatusMsg:
		m.statusMessage = msg.Text
		m.showSaved = true
		cmds = append(cmds, clearSavedAfter(clearSavedTimeout))
		return true, tea.Batch(cmds...)

	// ── Definition retrofit (v10 Torch) ───────────────────────────
	case RetrofitCandidatesMsg:
		if msg.Count > 0 && m.confirmMode == confirmNone {
			m.retrofitArchiveCount = msg.Count
			m.confirmMode = confirmRetrofitArchive
		}
		return true, nil

	case RetrofitArchivedMsg:
		m.statusMessage = fmt.Sprintf("Archived %d folded task(s) to Trash", msg.Count)
		m.showSaved = true
		cmds = append(cmds,
			clearSavedAfter(clearSavedTimeout),
			loadTasksCmd(m.conn, m.projectID),
		)
		return true, tea.Batch(cmds...)

	// ── Export (v6.0 Ember) ───────────────────────────────────────
	case ExportCompletedMsg:
		m.statusMessage = "Exported " + msg.Filename
		m.showSaved = true
		cmds = append(cmds, clearSavedAfter(clearSavedTimeout))
		return true, tea.Batch(cmds...)

	case ExportFailedMsg:
		m.err = fmt.Errorf("export failed: %w", msg.Err)
		cmds = append(cmds, clearErrorAfter(5*time.Second))
		return true, tea.Batch(cmds...)

	// ── Fleet insights overlay (v6.0 Ember) ───────────────────────
	case FleetInsightsLoadedMsg:
		// Drop late responses for stale windows — the user may have
		// already cycled to a different preset before the RPC returned.
		if msg.Insights.Window == m.fleetInsightsWindow {
			m.fleetInsights = msg.Insights
		}
		return true, nil

	// ── Per-project insights overlay (v6.0 Ember) ─────────────────
	case ProjectInsightsLoadedMsg:
		if msg.Insights.Window == m.projectInsightsWindow {
			m.projectInsights = msg.Insights
		}
		return true, nil

	// ── Inline diff viewer overlay (v6.0 Ember) ───────────────────
	case InboxLoadedMsg:
		if msg.Err != nil {
			m.inbox.Err = msg.Err
		} else {
			m.inbox.set(msg.Items)
			m.inbox.Projects = msg.Projects
		}
		return true, nil

	case InboxTickedMsg:
		m.inbox.Note = fmt.Sprintf("%d reviewed", msg.Count)
		if msg.Err != nil {
			m.inbox.Note = grpcErrText(msg.Err)
		}
		return true, loadInboxCmd(m.conn)

	case inboxPollMsg:
		return true, tea.Batch(loadInboxCmd(m.conn), inboxPollTick())

	case ReviewLoadedMsg, ReviewDiffMsg, ReviewActionMsg, reviewPollMsg:
		return true, m.handleReviewMsg(msg)

	// ── Log viewer ────────────────────────────────────────────────
	case LogsLoadedMsg:
		m.logViewer.SetLogs(msg.Logs)
		m.historyLogs = msg.Logs
		m.applyHistory()
		return true, nil

	case LogContentMsg:
		m.logViewer.SetLogContent(msg.Entry, msg.Content)
		// A past session opened from History takes the right panel; the
		// arrow keys then scroll it and Esc returns to the terminal.
		m.rightTab = rightTranscript
		m.focusedPanel = 1
		return true, nil

	case LogDeletedMsg:
		m.logViewer.ClearDeleting()
		if msg.Err != nil {
			m.err = fmt.Errorf("failed to delete log: %w", msg.Err)
			cmds = append(cmds, clearErrorAfter(5*time.Second))
			return true, tea.Batch(cmds...)
		}
		m.logViewer.RemoveLog(msg.LogID)
		return true, nil

	// ── Global settings ────────────────────────────────────────────
	case SettingsLoadedMsg:
		m.globalSettingsForm.Load(msg.Settings)
		return true, nil

	case SettingsSavedMsg:
		m.globalSettingsForm.Load(msg.Settings)
		m.showSaved = true
		cmds = append(cmds, clearSavedAfter(clearSavedTimeout))
		return true, tea.Batch(cmds...)

	// ── v9.0 Firestorm MCP onboarding ─────────────────────────────
	case McpClientStatusLoadedMsg:
		m.settingsForm.SetMcpStatus(msg.List, msg.Err)
		return true, nil

	case McpClientInstalledMsg:
		m.settingsForm.SetMcpInstalled(msg.Client, msg.Status, msg.Err)
		if msg.Err == nil && msg.Status.GetConfigured() {
			m.statusMessage = msg.Status.GetDisplayName() + " configured for MCP"
			m.showSaved = true
			cmds = append(cmds, clearSavedAfter(clearSavedTimeout))
		}
		return true, tea.Batch(cmds...)

	case mcpSpinnerTickMsg:
		if m.settingsForm.McpBusy() {
			m.settingsForm.TickMcpSpinner()
			cmds = append(cmds, mcpSpinnerTick())
		}
		return true, tea.Batch(cmds...)

	// ── v7.0 Relay integrations ───────────────────────────────────
	case IntegrationsLoadedMsg:
		if m.integrationsForm != nil {
			m.integrationsForm.Load(msg.Config)
		}
		return true, nil

	case IntegrationTestedMsg:
		if m.integrationsForm != nil {
			if msg.OK {
				m.integrationsForm.SetStatus("Test ✓ " + msg.Message)
			} else {
				m.integrationsForm.SetStatus("Test ✗ " + msg.Message)
			}
		}
		return true, nil

	// ── v6 Branches overlay ────────────────────────────────────────
	case BranchesLoadedMsg:
		if msg.Err != nil {
			m.branches.Loading = false
			m.branches.Err = msg.Err
			return true, nil
		}
		m.branches.SetBranches(msg.Branches)
		return true, nil

	case BranchActionDoneMsg:
		m.branches.PendingBranch = ""
		m.branches.PendingAction = ""
		if msg.Err != nil {
			m.branches.Err = fmt.Errorf("%s %s: %w", msg.Action, msg.Branch, msg.Err)
		}
		// Refetch the list so the row reflects post-action state
		// (status flip / row removed) regardless of success.
		if m.conn != nil {
			cmds = append(cmds, listBranchesCmd(m.conn, m.projectID))
		}
		return true, tea.Batch(cmds...)

	// ── v10.0 Torch — Telegram pairing ─────────────────────────────
	case TelegramPairingBeganMsg:
		if m.integrationsForm != nil {
			if msg.Err != nil {
				m.integrationsForm.SetStatus("Pair ✗ " + grpcErrText(msg.Err))
				return true, nil
			}
			m.integrationsForm.StartPairing(msg.Resp)
			m.integrationsForm.SetStatus("")
			return true, telegramPairingPollTick()
		}
		return true, nil

	case telegramPairingPollTickMsg:
		// Re-armed only while the overlay is open and a code is pending;
		// otherwise the poll loop dies here.
		if m.activeOverlay == overlayIntegrations && m.integrationsForm != nil &&
			m.integrationsForm.PairingActive() && m.conn != nil {
			return true, getTelegramPairingStatusCmd(m.conn)
		}
		return true, nil

	case TelegramPairingStatusMsg:
		if m.integrationsForm == nil {
			return true, nil
		}
		m.integrationsForm.LoadPairingStatus(msg.Status)
		switch msg.Status.GetState() {
		case pb.TelegramPairingState_TELEGRAM_PAIRING_PAIRED:
			// Refresh the rows so the new chat appears immediately.
			if m.conn != nil {
				return true, listIntegrationsCmd(m.conn)
			}
		case pb.TelegramPairingState_TELEGRAM_PAIRING_PENDING:
			if m.activeOverlay == overlayIntegrations {
				return true, telegramPairingPollTick()
			}
		}
		return true, nil

	// ── v8.0 Echo inbound status ────────────────────────────────────
	case InboundStatusLoadedMsg:
		if m.integrationsForm != nil {
			m.integrationsForm.LoadInbound(msg.Status)
			m.integrationsForm.SetStatus("")
		}
		return true, nil

	// ── Reorder (v7 Shift+↑/↓) ────────────────────────────────────
	case ReorderCompletedMsg:
		m.inFlightReorder = false
		m.preReorderTasks = nil
		m.tasks = msg.Tasks
		m.taskList.SetTasks(msg.Tasks)
		m.taskList.SetAgentStatus(m.agentStatus)
		m.sessList().SetTasks(msg.Tasks)
		if msg.Focused != 0 {
			m.taskList.SelectTaskByNumber(msg.Focused)
		}
		return true, nil

	case ReorderFailedMsg:
		m.inFlightReorder = false
		if m.preReorderTasks != nil {
			m.tasks = m.preReorderTasks
			m.taskList.SetTasks(m.preReorderTasks)
			m.taskList.SetAgentStatus(m.agentStatus)
			if msg.Focused != 0 {
				m.taskList.SelectTaskByNumber(msg.Focused)
			}
			m.preReorderTasks = nil
		}
		m.err = fmt.Errorf("Reorder failed — reverted")
		cmds = append(cmds, clearErrorAfter(3*time.Second))
		return true, tea.Batch(cmds...)

	// ── Editor finished ────────────────────────────────────────────
	case EditorFinishedMsg:
		if msg.Err != nil {
			m.err = msg.Err
			cmds = append(cmds, clearErrorAfter(5*time.Second))
		} else if m.project != nil && msg.Content != m.project.Definition {
			cmds = append(cmds, updateProjectCmd(m.conn, m.projectID, map[string]interface{}{
				"definition": msg.Content,
			}))
		}
		return true, tea.Batch(cmds...)
	}

	return false, nil
}

// handleAgentStatus processes agent status messages.
func (m *Model) handleAgentStatus(msg AgentStatusMsg) tea.Cmd {
	var cmds []tea.Cmd

	// Retrofit-definition session just ended (v10 Torch): fetch the folded
	// archive candidates so the confirm-gated "Archive N folded tasks"
	// prompt can be offered. Only the natural-completion transition lands
	// here — an explicit user stop clears agentStatus via AgentStoppedMsg
	// before any poll, so an interrupted retrofit never offers the archive.
	//
	// v11 — this handler is fed the PRIMARY agent's status only. A status
	// that names an additional session (e.g. ResumeAgent on an attached
	// session) must never become m.agentStatus: the auto-start-chat check
	// below would then act on a session ending instead of the primary agent.
	if msg.Status != nil && msg.Status.SessionId != "" {
		return m.refreshSessionsCmd()
	}

	prev := m.agentStatus
	if prev != nil && prev.IsRunning && prev.Mode == "retrofit-definition" &&
		(msg.Status == nil || !msg.Status.IsRunning) && m.conn != nil {
		cmds = append(cmds, retrofitCandidatesCmd(m.conn, m.projectID))
	}

	m.agentStatus = msg.Status
	m.taskList.SetAgentStatus(msg.Status)
	// The terminal pane mirrors the primary agent unless a session is
	// attached (v11) — then it keeps showing that session.
	if msg.Status != nil && m.attachedSessionID == "" {
		m.terminal.SetAgentStatus(msg.Status)
		if msg.Status.Issue != nil && msg.Status.Issue.IssueType != "" {
			m.currentIssue = msg.Status.Issue
			m.terminal.SetIssue(msg.Status.Issue)
		}
	}

	// Subscribe to streams if the terminal's target is running and not yet
	// subscribed. With nothing attached the target is this primary agent.
	if cmd := m.ensureSubscribed(); cmd != nil {
		cmds = append(cmds, cmd)
	}

	// Auto-start chat if no agent running and we haven't done it yet
	if msg.Status != nil && !msg.Status.IsRunning && !m.autoStartDone && m.connected {
		m.autoStartDone = true
		rows, cols := m.ptyDimensions()
		cmds = append(cmds, startAgentCmd(m.conn, m.projectID, "chat", 0, rows, cols))
	}

	// Start polling if agent running
	if msg.Status != nil && msg.Status.IsRunning && !m.agentPolling {
		if cmd := m.ensurePolling(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	// Start spinner if agent running
	if msg.Status != nil && msg.Status.IsRunning && !m.spinnerRunning {
		m.spinnerRunning = true
		cmds = append(cmds, spinnerTick())
	}

	return tea.Batch(cmds...)
}
