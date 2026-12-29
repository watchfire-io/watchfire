package tui

import (
	"fmt"
	"regexp"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"

	pb "github.com/watchfire-io/watchfire/proto"
)

// csiMouseResidueRe matches the trailing fragment of an SGR mouse event
// after Bubble Tea v1.3.10's input parser consumed the leading `\x1b[`
// as a separate Alt+rune. When stdin reads cut a wheel sequence
// mid-flight, the `<button;col;row M` tail leaks through as a KeyRunes
// message — without this filter it would be forwarded into the chat
// agent's stdin and submitted as part of the user's next message.
var csiMouseResidueRe = regexp.MustCompile(`^<[0-9;]+[Mm]$`)

// handleKey processes key events.
func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	// Disconnected state: only allow quit and retry
	if !m.connected && m.reconnectAttempts > 0 {
		switch msg.String() {
		case "q", "ctrl+q", "ctrl+c":
			return m.doQuit()
		case "r":
			m.reconnectAttempts = 1
			return connectDaemonCmd()
		}
		return nil
	}

	// Text-select toggle is dispatched ahead of every other handler —
	// confirm prompts, overlays, panel routing, terminal stdin forwarding —
	// so it works no matter what surface owns the keystroke and never
	// leaks into the agent's input stream.
	if key.Matches(msg, globalKeys.TextSelect) {
		return m.toggleTextSelectMode()
	}

	// Confirm mode captures everything
	if m.confirmMode != confirmNone {
		return m.handleConfirmKey(msg)
	}

	// Overlay captures everything except global shortcuts
	if m.activeOverlay != overlayNone {
		return m.handleOverlayKey(msg)
	}

	// Global shortcuts (always work)
	switch {
	case key.Matches(msg, globalKeys.Quit):
		if m.agentStatus != nil && m.agentStatus.IsRunning {
			m.confirmMode = confirmQuit
			return nil
		}
		return m.doQuit()

	case msg.Type == tea.KeyCtrlC:
		// Ctrl+C: quit when left panel focused or no agent running.
		// When right panel focused + agent running, fall through to terminal handler.
		// "Agent" here is whatever the terminal follows: the primary agent,
		// or the attached session (v11).
		if m.focusedPanel == 0 || !m.terminalTargetRunning() {
			if m.agentStatus != nil && m.agentStatus.IsRunning {
				m.confirmMode = confirmQuit
				return nil
			}
			return m.doQuit()
		}
		// Fall through — will be handled by handleRightPanelKey → handleTerminalKey

	case key.Matches(msg, globalKeys.Help):
		if m.activeOverlay == overlayHelp {
			m.activeOverlay = overlayNone
		} else {
			m.activeOverlay = overlayHelp
		}
		return nil

	case key.Matches(msg, globalKeys.Tab):
		m.focusedPanel = 1 - m.focusedPanel
		return nil

	case key.Matches(msg, globalKeys.GlobalSettings):
		m.activeOverlay = overlayGlobalSettings
		m.globalSettingsForm.Reset()
		if m.conn != nil {
			return getSettingsCmd(m.conn)
		}
		return nil

	case key.Matches(msg, globalKeys.Export):
		// Open the v6.0 Ember export picker, scoped to the current
		// project. The picker opens with Markdown highlighted; Enter
		// triggers the daemon RPC and writes the file to the project
		// root. Esc cancels.
		if m.project == nil || m.exportPicker == nil {
			return nil
		}
		m.exportPicker.OpenForProject(m.projectID, m.project.Path)
		m.activeOverlay = overlayExport
		return nil

	case key.Matches(msg, globalKeys.FleetInsights):
		// Open the v6.0 Ember fleet rollup overlay. The overlay starts
		// in a "loading" state and dispatches the gRPC fetch so the
		// box pops up immediately.
		return m.openFleetInsightsOverlay("30d")

	case key.Matches(msg, globalKeys.Integrations):
		m.activeOverlay = overlayIntegrations
		if m.integrationsForm != nil {
			m.integrationsForm.Reset()
		}
		if m.conn != nil {
			// Fetch both outbound endpoints and v8.0 Echo inbound status
			// so a Tab into the Inbound tab finds the data already loaded.
			return tea.Batch(listIntegrationsCmd(m.conn), getInboundStatusCmd(m.conn))
		}
		return nil

	case key.Matches(msg, globalKeys.Branches):
		return m.openBranchesOverlay()

	// v11 — quick switch between the primary agent and running sessions.
	// Only claimed on a v11 daemon; otherwise the keys fall through.
	case m.v11() && key.Matches(msg, sessionKeys.GlobalNext):
		return m.cycleSession(+1)
	case m.v11() && key.Matches(msg, sessionKeys.GlobalPrev):
		return m.cycleSession(-1)
	}

	// Tab switching (only when left panel focused and not in terminal)
	if m.focusedPanel == 0 {
		switch {
		case key.Matches(msg, tabSwitchKeys.Tab1):
			return m.selectLeftTab(leftTabOrder[0])
		case key.Matches(msg, tabSwitchKeys.Tab2):
			return m.selectLeftTab(leftTabOrder[1])
		case key.Matches(msg, tabSwitchKeys.Tab3):
			return m.selectLeftTab(leftTabOrder[2])
		case key.Matches(msg, tabSwitchKeys.Tab4):
			return m.selectLeftTab(leftTabOrder[3])
		}
	}

	// Route to focused panel
	if m.focusedPanel == 0 {
		return m.handleLeftPanelKey(msg)
	}
	return m.handleRightPanelKey(msg)
}

// toggleTextSelectMode flips the textSelectMode flag and returns the
// corresponding Bubble Tea command — DisableMouse releases the terminal
// so click-drag text selection works natively, EnableMouseCellMotion
// restores click/wheel/drag dispatch into the program. Exposed as a
// method so handleKey + tests share a single code path.
func (m *Model) toggleTextSelectMode() tea.Cmd {
	m.textSelectMode = !m.textSelectMode
	if m.textSelectMode {
		return tea.DisableMouse
	}
	return tea.EnableMouseCellMotion
}

func (m *Model) handleLeftPanelKey(msg tea.KeyMsg) tea.Cmd {
	switch m.leftTab {
	case tabSessions:
		return m.handleSessionListKey(msg)
	case tabTasks:
		return m.handleTaskListKey(msg)
	case tabDefinition:
		return m.handleDefinitionKey(msg)
	case tabSettings:
		return m.handleSettingsKey(msg)
	}
	return nil
}

func (m *Model) handleRightPanelKey(msg tea.KeyMsg) tea.Cmd {
	switch m.rightTab {
	case rightTerminal:
		return m.handleTerminalKey(msg)
	case rightTranscript:
		return m.handleLogKey(msg)
	}
	return nil
}

func (m *Model) handleTaskListKey(msg tea.KeyMsg) tea.Cmd {
	// Search mode: capture input
	if m.taskList.searchMode {
		switch msg.Type {
		case tea.KeyEscape:
			m.taskList.StopSearch()
			return nil
		case tea.KeyEnter:
			m.taskList.ConfirmSearch()
			return nil
		case tea.KeyBackspace:
			q := m.taskList.searchQuery
			if q != "" {
				m.taskList.UpdateSearch(q[:len(q)-1])
			}
			return nil
		case tea.KeyRunes:
			m.taskList.UpdateSearch(m.taskList.searchQuery + string(msg.Runes))
			return nil
		case tea.KeyUp:
			m.taskList.MoveUp()
			return nil
		case tea.KeyDown:
			m.taskList.MoveDown()
			return nil
		}
		return nil
	}

	agentRunning := m.agentStatus != nil && m.agentStatus.IsRunning

	// `D` flips the trash-mode filter regardless of which subset is
	// currently rendered. Caught ahead of the `/` and movement keys so
	// the toggle is always reachable.
	if key.Matches(msg, taskListKeys.TrashToggle) {
		m.taskList.SetTrashMode(!m.taskList.TrashMode())
		return nil
	}

	// Trash mode dispatches a different set of mutating keys: `u`
	// restores, `x` permanent-deletes (with confirm), `enter` reads the
	// task back as a regular detail view. The mutating keys that don't
	// make sense (`a`, `s`, `S`, `w`, `!`, `r`, `t`, `d`) are no-ops —
	// the status-bar banner reminds the user which mode they're in.
	if m.taskList.TrashMode() {
		switch {
		case key.Matches(msg, taskListKeys.Up):
			m.taskList.MoveUp()
			return nil
		case key.Matches(msg, taskListKeys.Down):
			m.taskList.MoveDown()
			return nil
		case key.Matches(msg, taskListKeys.Restore):
			return m.restoreSelectedTask()
		case key.Matches(msg, taskListKeys.Delete):
			return m.confirmPermanentDeleteTask()
		case key.Matches(msg, taskListKeys.Enter):
			m.openEditTaskForm()
			return nil
		}
		return nil
	}

	// "/" to start search
	if msg.Type == tea.KeyRunes && string(msg.Runes) == "/" {
		m.taskList.StartSearch()
		return nil
	}

	// v11 — session rows, finish menu, new session, issue import. Not
	// reachable against an older daemon.
	if m.v11() {
		if cmd, handled := m.handleSessionKey(msg); handled {
			return cmd
		}
	}

	switch {
	case key.Matches(msg, taskListKeys.MoveUp):
		return m.moveTaskUp()
	case key.Matches(msg, taskListKeys.MoveDown):
		return m.moveTaskDown()
	case key.Matches(msg, taskListKeys.Up):
		m.taskList.MoveUp()
	case key.Matches(msg, taskListKeys.Down):
		m.taskList.MoveDown()
	case key.Matches(msg, taskListKeys.Add):
		m.openAddTaskForm()
	case key.Matches(msg, taskListKeys.QuickAdd):
		m.openQuickAddForm()
	case key.Matches(msg, taskListKeys.Edit), key.Matches(msg, taskListKeys.Enter):
		m.openEditTaskForm()
	case key.Matches(msg, taskListKeys.Stop):
		if agentRunning && m.conn != nil {
			m.confirmMode = confirmStop
		}
		return nil
	case key.Matches(msg, taskListKeys.Wildfire):
		if m.conn != nil {
			rows, cols := m.ptyDimensions()
			return startAgentCmd(m.conn, m.projectID, "wildfire", 0, rows, cols)
		}
	case key.Matches(msg, taskListKeys.StartAll):
		if m.conn != nil {
			rows, cols := m.ptyDimensions()
			return startAgentCmd(m.conn, m.projectID, "start-all", 0, rows, cols)
		}
	case key.Matches(msg, taskListKeys.Start):
		return m.startSelectedTask()
	case key.Matches(msg, taskListKeys.Ready):
		return m.setSelectedTaskStatus("ready")
	case key.Matches(msg, taskListKeys.Draft):
		return m.setSelectedTaskStatus("draft")
	case key.Matches(msg, taskListKeys.Done):
		// On a completed task, `d` opens its review. Otherwise it sets the task to done as usual.
		if t := m.taskList.SelectedTask(); t != nil && t.Status == "done" {
			return m.openReview(m.projectID, t, false)
		}
		return m.setSelectedTaskDone()
	case key.Matches(msg, taskListKeys.Inbox):
		return m.openInbox()
	case key.Matches(msg, taskListKeys.Delete):
		return m.confirmDeleteTask()
	case key.Matches(msg, taskListKeys.Insights):
		return m.openProjectInsightsOverlay("30d")
	}
	return nil
}

func (m *Model) handleDefinitionKey(msg tea.KeyMsg) tea.Cmd {
	switch {
	case key.Matches(msg, definitionKeys.Edit):
		if m.project != nil {
			return launchEditorCmd(m.project.Definition)
		}
	case key.Matches(msg, definitionKeys.Retrofit):
		// Retrofit-definition session (v10 Torch): fold done tasks into
		// the definition. Runs like any chat-scoped agent — visible in
		// the terminal pane and interruptible. The confirm-gated archive
		// offer fires when the session ends (msghandler).
		if m.conn != nil {
			rows, cols := m.ptyDimensions()
			return startAgentCmd(m.conn, m.projectID, "retrofit-definition", 0, rows, cols)
		}
	case key.Matches(msg, definitionKeys.Up):
		m.definitionView.ScrollUp()
	case key.Matches(msg, definitionKeys.Down):
		m.definitionView.ScrollDown()
	}
	return nil
}

func (m *Model) handleSettingsKey(msg tea.KeyMsg) tea.Cmd {
	if m.settingsForm.IsEditing() {
		switch msg.Type {
		case tea.KeyEnter:
			out := m.settingsForm.FinishEdit()
			if out.Err != "" {
				m.err = fmt.Errorf("%s", out.Err)
				return nil
			}
			if !out.Changed {
				return nil
			}
			return m.dispatchSettingsEdit(out)
		case tea.KeyEscape:
			m.settingsForm.CancelEdit()
			return nil
		default:
			ti := m.settingsForm.InputModel()
			newTI, _ := ti.Update(msg)
			*ti = newTI
			return nil
		}
	}

	if m.settingsForm.IsSearching() {
		switch msg.String() {
		case "esc":
			m.settingsForm.CloseSearch()
			return nil
		case "enter":
			m.settingsForm.ActivateSearch()
			// The jump may have landed on the MCP section for the first
			// time — fetch its status like any other focus change would.
			return m.mcpStatusFetchCmd()
		case "up":
			m.settingsForm.MoveUp()
			return nil
		case "down":
			m.settingsForm.MoveDown()
			return nil
		default:
			ti := m.settingsForm.InputModel()
			newTI, _ := ti.Update(msg)
			*ti = newTI
			return nil
		}
	}

	switch msg.String() {
	case "/":
		m.settingsForm.OpenSearch()
		return nil
	case "tab", "shift+tab":
		m.settingsForm.SwitchPane()
		return m.mcpStatusFetchCmd()
	case "y":
		// Copy focused metadata value.
		if val, ok := m.settingsForm.CopySelectedValue(); ok {
			return copyToClipboardCmd(val)
		}
		return nil
	case "e":
		// Shell out to $EDITOR on the secrets file.
		if m.settingsForm.ActiveSection() == sectionSecrets {
			path := m.settingsForm.SecretsPath()
			if path != "" {
				return launchEditorOnFileCmd(path)
			}
		}
		return nil
	}

	switch {
	case key.Matches(msg, settingsKeys.Up):
		m.settingsForm.MoveUp()
	case key.Matches(msg, settingsKeys.Down):
		m.settingsForm.MoveDown()
	case key.Matches(msg, settingsKeys.Toggle):
		changed, k, v, kind := m.settingsForm.Toggle()
		if changed {
			return m.dispatchSettingsToggle(k, v, kind)
		}
	case key.Matches(msg, settingsKeys.Enter):
		// On the sidebar, Enter drills into the fields pane.
		if m.settingsForm.ActivePane() == settingsPaneSidebar {
			m.settingsForm.SwitchPane()
			return m.mcpStatusFetchCmd()
		}
		// MCP rows install / reveal instructions rather than edit a value.
		if cmd, handled := m.handleMcpRowEnter(); handled {
			return cmd
		}
		// On an action row, fire the corresponding y/N confirm.
		if cmd := m.maybeStartSettingsAction(); cmd != nil {
			return cmd
		}
		// On a text row, start editing.
		if m.settingsForm.StartEdit() {
			return nil
		}
		// On a toggle / cycle row, fall back to Toggle.
		changed, k, v, kind := m.settingsForm.Toggle()
		if changed {
			return m.dispatchSettingsToggle(k, v, kind)
		}
	}
	// Any navigation may have focused the MCP section for the first time.
	return m.mcpStatusFetchCmd()
}

// mcpStatusFetchCmd fires GetMcpClientStatus when the MCP section has just
// taken focus and has no status yet. Returns nil in every other case, so
// callers can use it as the tail of a key handler unconditionally.
func (m *Model) mcpStatusFetchCmd() tea.Cmd {
	if m.conn == nil || !m.settingsForm.NeedsMcpFetch() {
		return nil
	}
	if !m.settingsForm.MarkMcpFetching() {
		return nil
	}
	return getMcpClientStatusCmd(m.conn)
}

// handleMcpRowEnter implements Enter on an MCP row. handled=false means the
// cursor is not on an MCP row and the caller should continue its dispatch. The
// form decides what Enter means (see McpEnterAction); this only turns that
// decision into RPCs.
func (m *Model) handleMcpRowEnter() (tea.Cmd, bool) {
	row := m.settingsForm.CurrentRow()
	if row == nil || (row.Kind != rowKindMcpClient && row.Kind != rowKindMcpCustom) {
		return nil, false
	}
	action, clientKey := m.settingsForm.McpEnterAction()
	switch action {
	case mcpActionToggleCustom:
		m.settingsForm.ToggleMcpCustom()
	case mcpActionReveal:
		m.settingsForm.RevealMcpDetail(clientKey)
	case mcpActionRetryFetch:
		if m.conn != nil && m.settingsForm.MarkMcpFetching() {
			return getMcpClientStatusCmd(m.conn), true
		}
	case mcpActionInstall:
		if m.conn != nil && m.settingsForm.BeginMcpInstall(clientKey) {
			return tea.Batch(
				installMcpClientCmd(m.conn, clientKey),
				mcpSpinnerTick(),
			), true
		}
	}
	return nil, true
}

// dispatchSettingsToggle routes a toggle / cycle change to the right RPC
// based on the row Kind. Notifications-block changes round-trip the whole
// proto block in one call; integrations changes split between the
// GitHub-scope RPC and the bindings RPC.
func (m *Model) dispatchSettingsToggle(key string, value interface{}, kind settingsRowKind) tea.Cmd {
	switch kind {
	case rowKindNotifMute, rowKindNotifOverride, rowKindNotifEvent,
		rowKindNotifQuietToggle:
		return updateProjectCmd(m.conn, m.projectID, map[string]interface{}{
			"notifications": m.settingsForm.CurrentNotificationsConfig(),
		})
	case rowKindIntegGitHub:
		v, _ := value.(bool)
		return setGitHubAutoPRScopeCmd(m.conn, m.projectID, v)
	case rowKindWorkflow:
		return m.saveWorkflowCmd()
	}
	// Generic toggle / cycle — sandbox / status / agent / auto-* / etc.
	return updateProjectCmd(m.conn, m.projectID, map[string]interface{}{key: value})
}

// dispatchSettingsEdit routes a text edit to the right RPC based on Kind.
func (m *Model) dispatchSettingsEdit(out EditOutcome) tea.Cmd {
	switch out.Kind {
	case rowKindNotifQuietStart, rowKindNotifQuietEnd:
		return updateProjectCmd(m.conn, m.projectID, map[string]interface{}{
			"notifications": m.settingsForm.CurrentNotificationsConfig(),
		})
	case rowKindIntegSlackChannel:
		// Slack channel binding — write through the bindings RPC. The
		// Discord guild value is sent alongside so the daemon doesn't
		// see a partial update; CurrentRow reads the live form state.
		return setProjectIntegrationBindingsCmd(m.conn, m.projectID, out.Value, m.currentDiscordGuildBinding())
	case rowKindIntegDiscordGuild:
		return setProjectIntegrationBindingsCmd(m.conn, m.projectID, m.currentSlackChannelBinding(), out.Value)
	case rowKindWorkflow:
		return m.saveWorkflowCmd()
	}
	return updateProjectCmd(m.conn, m.projectID, map[string]interface{}{out.Key: out.Value})
}

// maybeStartSettingsAction fires a y/N confirm when the cursor is on a
// danger-zone action row, or executes the secrets-edit shortcut directly.
// Returns nil when the row is not an action.
func (m *Model) maybeStartSettingsAction() tea.Cmd {
	row := m.settingsForm.CurrentRow()
	if row == nil || row.Type != fieldAction {
		return nil
	}
	switch row.Kind {
	case rowKindSecretsEdit:
		path := m.settingsForm.SecretsPath()
		if path == "" {
			return nil
		}
		return launchEditorOnFileCmd(path)
	case rowKindDangerArchive:
		m.confirmMode = confirmSettingsArchive
		return nil
	case rowKindDangerRegenID:
		m.confirmMode = confirmSettingsRegenID
		return nil
	case rowKindDangerResetNumbering:
		m.confirmMode = confirmSettingsResetNumbering
		return nil
	case rowKindDangerPruneBranches:
		m.confirmMode = confirmSettingsPruneBranches
		return nil
	case rowKindDangerUnregister:
		m.confirmMode = confirmSettingsUnregister
		return nil
	}
	return nil
}

// saveWorkflowCmd writes the Workflow section (v11). UpdateProject replaces
// the project's whole workflow block, so the complete block as the form now
// shows it is sent — never just the field that changed.
func (m *Model) saveWorkflowCmd() tea.Cmd {
	return updateProjectCmd(m.conn, m.projectID, map[string]interface{}{
		"workflow": m.settingsForm.CurrentWorkflowConfig(),
	})
}

// currentSlackChannelBinding returns the Slack channel value from the
// currently-loaded project. Used by dispatchSettingsEdit to send a
// complete bindings payload when the user only edits one of the two
// fields.
func (m *Model) currentSlackChannelBinding() string {
	if m.project != nil && m.project.Integrations != nil {
		return m.project.Integrations.SlackChannel
	}
	return ""
}

func (m *Model) currentDiscordGuildBinding() string {
	if m.project != nil && m.project.Integrations != nil {
		return m.project.Integrations.DiscordGuildId
	}
	return ""
}

func (m *Model) handleTerminalKey(msg tea.KeyMsg) tea.Cmd {
	// Check for resume on issue
	if m.currentIssue != nil && m.currentIssue.IssueType != "" {
		if key.Matches(msg, terminalKeys.Resume) {
			return resumeAgentCmd(m.conn, m.projectID, m.attachedSessionID)
		}
	}

	// Shift-modified scroll keys are not standard agent input, so the
	// terminal swallows them. MacBooks without a numpad need fn+↑/↓
	// for PgUp/PgDn, which most users don't reach for — Shift+arrows
	// give a cheap line-scroll fallback. Caught before forward-to-agent
	// so the agent never sees them.
	switch msg.String() {
	case "shift+up":
		m.terminal.ScrollUp(1)
		return nil
	case "shift+down":
		m.terminal.ScrollDown(1)
		return nil
	case "shift+pgup":
		m.terminal.PageUp()
		return nil
	case "shift+pgdown":
		m.terminal.PageDown()
		return nil
	}

	// Special keys
	switch msg.Type {
	case tea.KeyPgUp:
		m.terminal.PageUp()
		return nil
	case tea.KeyPgDown:
		m.terminal.PageDown()
		return nil
	}

	// CSI mouse-event byte-leak guard. Bubble Tea v1.3.10 reads stdin
	// in 256-byte chunks; rapid wheel scrolling regularly cuts an SGR
	// mouse sequence mid-flight. The parser then emits the leading
	// `\x1b[` as Alt+[ and the tail `<64;105;35M` as a separate
	// KeyRunes — both would otherwise fall through to the
	// forward-to-agent block below and end up typed into Claude's
	// chat input. Drop both shapes; neither is valid agent input.
	if msg.Alt && msg.Type == tea.KeyRunes {
		return nil
	}
	if msg.Type == tea.KeyRunes && csiMouseResidueRe.MatchString(string(msg.Runes)) {
		return nil
	}

	// Forward all other input to the agent the terminal follows — the
	// primary agent, or the attached session (v11).
	if m.terminalTargetRunning() && m.conn != nil {
		if msg.Paste {
			return pasteCmd(m.conn, m.projectID, m.attachedSessionID, m.project.GetPath(), string(msg.Runes))
		}
		var data []byte
		switch msg.Type {
		case tea.KeyEnter:
			data = []byte{'\r'}
		case tea.KeyBackspace:
			data = []byte{127}
		case tea.KeyCtrlC:
			data = []byte{3}
		case tea.KeyCtrlD:
			data = []byte{4}
		case tea.KeyCtrlZ:
			data = []byte{26}
		case tea.KeyCtrlL:
			data = []byte{12}
		case tea.KeyEsc:
			data = []byte{27}
		case tea.KeyUp:
			data = []byte{27, '[', 'A'}
		case tea.KeyDown:
			data = []byte{27, '[', 'B'}
		case tea.KeyRight:
			data = []byte{27, '[', 'C'}
		case tea.KeyLeft:
			data = []byte{27, '[', 'D'}
		case tea.KeySpace:
			data = []byte{' '}
		default:
			if msg.Type == tea.KeyRunes {
				data = []byte(string(msg.Runes))
			}
		}
		if len(data) > 0 {
			// Ctrl+C makes the agent abort its current draw pass mid-flight,
			// which leaves the terminal pane in a torn state — typing lands
			// at the top while old content sits below — until a window
			// resize forces Bubble Tea's renderer to drop its frame cache.
			// Batch tea.ClearScreen with the input so the next View() does
			// the same full repaint without the user having to resize.
			if msg.Type == tea.KeyCtrlC {
				return tea.Batch(sendInputCmd(m.conn, m.projectID, m.attachedSessionID, data), tea.ClearScreen)
			}
			return sendInputCmd(m.conn, m.projectID, m.attachedSessionID, data)
		}
	}
	return nil
}

func (m *Model) handleLogKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyUp:
		m.logViewer.MoveUp()
		return nil
	case tea.KeyDown:
		m.logViewer.MoveDown()
		return nil
	case tea.KeyPgUp:
		m.logViewer.PageUp()
		return nil
	case tea.KeyPgDown:
		m.logViewer.PageDown()
		return nil
	case tea.KeyEnter:
		if !m.logViewer.IsViewing() {
			entry := m.logViewer.SelectedLog()
			if entry != nil && m.conn != nil {
				return getLogCmd(m.conn, m.projectID, entry.LogId)
			}
		}
		return nil
	case tea.KeyEscape:
		// Back to the live terminal and the session list.
		m.closeTranscript()
		return nil
	}

	// Deleting acts on the log list's selection, which is not the open
	// transcript — it stays off while one is being read.
	if key.Matches(msg, logKeys.DeleteLog) && !m.logViewer.IsViewing() {
		return m.confirmDeleteLog()
	}

	switch msg.String() {
	case "k":
		m.logViewer.MoveUp()
	case "j":
		m.logViewer.MoveDown()
	}
	return nil
}

func (m *Model) handleConfirmKey(msg tea.KeyMsg) tea.Cmd {
	switch {
	case key.Matches(msg, confirmKeys.Yes):
		switch m.confirmMode {
		case confirmDelete:
			m.confirmMode = confirmNone
			return deleteTaskCmd(m.conn, m.projectID, m.confirmTaskNum)
		case confirmQuit:
			m.confirmMode = confirmNone
			return m.doQuit()
		case confirmStop:
			m.confirmMode = confirmNone
			return stopAgentCmd(m.conn, m.projectID)
		case confirmStopSession:
			m.confirmMode = confirmNone
			sessionID := m.confirmSessionID
			m.confirmSessionID = ""
			if sessionID == "" || m.conn == nil {
				return nil
			}
			return stopSessionCmd(m.conn, m.projectID, sessionID)
		case confirmDeleteLog:
			m.confirmMode = confirmNone
			logID := m.confirmLogID
			m.confirmLogID = ""
			if logID == "" || m.conn == nil {
				return nil
			}
			m.logViewer.MarkDeleting(logID)
			return deleteLogCmd(m.conn, m.projectID, logID)
		case confirmPermanentDelete:
			num := m.confirmTaskNum
			m.confirmMode = confirmNone
			if m.conn == nil {
				return nil
			}
			return permanentDeleteTaskCmd(m.conn, m.projectID, num)
		case confirmRetrofitArchive:
			m.confirmMode = confirmNone
			m.retrofitArchiveCount = 0
			if m.conn == nil {
				return nil
			}
			return archiveRetrofitTasksCmd(m.conn, m.projectID)
		case confirmSettingsArchive:
			m.confirmMode = confirmNone
			if m.conn == nil {
				return nil
			}
			next := "archived"
			if m.project != nil && m.project.Status == "archived" {
				next = "active"
			}
			return updateProjectCmd(m.conn, m.projectID, map[string]interface{}{"status": next})
		case confirmSettingsRegenID:
			m.confirmMode = confirmNone
			if m.conn == nil {
				return nil
			}
			return regenerateProjectIDCmd(m.conn, m.projectID)
		case confirmSettingsResetNumbering:
			m.confirmMode = confirmNone
			if m.conn == nil {
				return nil
			}
			return resetTaskNumberingCmd(m.conn, m.projectID)
		case confirmSettingsPruneBranches:
			m.confirmMode = confirmNone
			if m.conn == nil {
				return nil
			}
			return pruneBranchesCmd(m.conn, m.projectID)
		case confirmSettingsUnregister:
			m.confirmMode = confirmNone
			if m.conn == nil {
				return nil
			}
			return unregisterProjectCmd(m.conn, m.projectID)
		}
	case key.Matches(msg, confirmKeys.No), key.Matches(msg, confirmKeys.Cancel):
		m.confirmMode = confirmNone
		m.confirmLogID = ""
		m.confirmSessionID = ""
	}
	return nil
}

func (m *Model) handleOverlayKey(msg tea.KeyMsg) tea.Cmd {
	switch m.activeOverlay {
	case overlayHelp:
		// Any key closes help
		if key.Matches(msg, overlayKeys.Cancel) || key.Matches(msg, globalKeys.Help) {
			m.activeOverlay = overlayNone
		}
		return nil

	case overlayAddTask, overlayEditTask:
		return m.handleTaskFormKey(msg)

	case overlayQuickAdd:
		return m.handleQuickAddKey(msg)

	case overlayGlobalSettings:
		return m.handleGlobalSettingsKey(msg)

	case overlayExport:
		return m.handleExportPickerKey(msg)

	case overlayFleetInsights:
		return m.handleFleetInsightsKey(msg)

	case overlayProjectInsights:
		return m.handleProjectInsightsKey(msg)

	case overlayReview:
		return m.handleReviewKey(msg)

	case overlayInbox:
		return m.handleInboxKey(msg)

	case overlayIntegrations:
		return m.handleIntegrationsKey(msg)

	case overlayBranches:
		return m.handleBranchesKey(msg)

	case overlayNewSession:
		return m.handleNewSessionKey(msg)

	case overlayFinishMenu:
		return m.handleFinishMenuKey(msg)

	case overlayIssueImport:
		return m.handleIssueImportKey(msg)
	}
	return nil
}

// openBranchesOverlay flips the overlay on, marks the list as loading,
// and dispatches the gRPC fetch.
func (m *Model) openBranchesOverlay() tea.Cmd {
	m.activeOverlay = overlayBranches
	m.branches = BranchesState{Loading: true}
	if m.conn == nil || m.projectID == "" {
		return nil
	}
	return listBranchesCmd(m.conn, m.projectID)
}

// handleBranchesKey routes input while the Branches overlay is open.
// When a confirm is pending, only y/N/Esc are honoured. Otherwise the
// key map is: ↑↓ navigate, m merge, x delete, X force-delete, P prune
// merged-orphans, r refresh, Esc / Ctrl+B close.
func (m *Model) handleBranchesKey(msg tea.KeyMsg) tea.Cmd {
	if m.branches.ConfirmPrompt != "" {
		return m.handleBranchesConfirmKey(msg)
	}

	switch msg.String() {
	case "esc", "ctrl+b":
		m.activeOverlay = overlayNone
		m.branches = BranchesState{}
		return nil
	case "up", "k":
		m.branches.MoveUp()
		return nil
	case "down", "j":
		m.branches.MoveDown()
		return nil
	case "r":
		m.branches.Loading = true
		m.branches.Err = nil
		if m.conn == nil {
			return nil
		}
		return listBranchesCmd(m.conn, m.projectID)
	case "m":
		br := m.branches.SelectedBranch()
		if br == nil {
			return nil
		}
		m.branches.ConfirmKind = branchConfirmMerge
		m.branches.ConfirmTarget = br.GetName()
		m.branches.ConfirmPrompt = fmt.Sprintf("Merge %s into default branch? y/N", br.GetName())
		return nil
	case "x":
		br := m.branches.SelectedBranch()
		if br == nil {
			return nil
		}
		if br.GetStatus() != "merged" {
			m.branches.ConfirmPrompt = fmt.Sprintf("Refuses unmerged delete — use X to force-delete %s. y/N", br.GetName())
			m.branches.ConfirmKind = branchConfirmNone
			return nil
		}
		m.branches.ConfirmKind = branchConfirmDelete
		m.branches.ConfirmTarget = br.GetName()
		m.branches.ConfirmPrompt = fmt.Sprintf("Delete merged branch %s? y/N", br.GetName())
		return nil
	case "X":
		br := m.branches.SelectedBranch()
		if br == nil {
			return nil
		}
		m.branches.ConfirmKind = branchConfirmForceDelete
		m.branches.ConfirmTarget = br.GetName()
		m.branches.ConfirmPrompt = fmt.Sprintf("Force-delete %s? Unmerged work is lost. y/N", br.GetName())
		return nil
	case "P":
		count := m.branches.CountMergedOrphans()
		if count == 0 {
			m.branches.ConfirmPrompt = "No merged-orphan branches to prune."
			m.branches.ConfirmKind = branchConfirmNone
			return nil
		}
		m.branches.ConfirmKind = branchConfirmPrune
		m.branches.ConfirmPrompt = fmt.Sprintf("Prune %d merged-orphan branches? y/N", count)
		return nil
	}
	return nil
}

func (m *Model) handleBranchesConfirmKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "y", "Y":
		kind := m.branches.ConfirmKind
		target := m.branches.ConfirmTarget
		m.branches.ConfirmPrompt = ""
		m.branches.ConfirmKind = branchConfirmNone
		m.branches.ConfirmTarget = ""
		if m.conn == nil {
			return nil
		}
		switch kind {
		case branchConfirmMerge:
			m.branches.PendingBranch = target
			m.branches.PendingAction = "merging"
			return mergeBranchCmd(m.conn, m.projectID, target)
		case branchConfirmDelete:
			m.branches.PendingBranch = target
			m.branches.PendingAction = "deleting"
			return deleteBranchCmd(m.conn, m.projectID, target, false)
		case branchConfirmForceDelete:
			m.branches.PendingBranch = target
			m.branches.PendingAction = "deleting"
			return deleteBranchCmd(m.conn, m.projectID, target, true)
		case branchConfirmPrune:
			m.branches.Loading = true
			return pruneBranchesCmd(m.conn, m.projectID)
		}
		return nil
	case "n", "N", "esc":
		m.branches.ConfirmPrompt = ""
		m.branches.ConfirmKind = branchConfirmNone
		m.branches.ConfirmTarget = ""
		return nil
	}
	return nil
}

// handleIntegrationsKey handles input while the integrations overlay is
// open. List mode: a/e/d/t shortcuts (v7.0 outbound) or row navigation
// (v8.0 inbound, when the Inbound tab is active). Add mode: stacked
// form with Tab-to-advance / Esc-to-cancel. Confirm-delete mode: y/n.
func (m *Model) handleIntegrationsKey(msg tea.KeyMsg) tea.Cmd {
	f := m.integrationsForm
	if f == nil {
		m.activeOverlay = overlayNone
		return nil
	}

	switch f.Mode() {
	case integrationsModeAdd:
		return m.handleIntegrationsAddKey(msg)
	case integrationsModeConfirmDelete:
		return m.handleIntegrationsConfirmDeleteKey(msg)
	}

	if f.Tab() == integrationsTabInbound {
		return m.handleIntegrationsInboundKey(msg)
	}

	// Tab toggles between Outbound and Inbound when not editing —
	// applies to the outbound list mode only (the inbound handler
	// owns Tab in its own mode).
	if msg.Type == tea.KeyTab {
		f.SwitchTab()
		if m.conn != nil {
			return getInboundStatusCmd(m.conn)
		}
		return nil
	}

	switch msg.String() {
	case "esc", "q":
		m.activeOverlay = overlayNone
		f.Reset()
		return nil
	case "up", "k":
		f.MoveUp()
		return nil
	case "down", "j":
		f.MoveDown()
		return nil
	case "a":
		f.StartAdd()
		return nil
	case "e":
		row := f.CurrentRow()
		switch row.Kind {
		case integrationsRowGitHub:
			// Edit-as-add: pre-populate the add form with current
			// GitHub state. A future polish task can add a dedicated
			// edit step that updates the existing entry in place.
			f.StartAdd()
			f.addKind = integrationsRowGitHub
			f.addStep = addFieldEvents
			gh := f.cfg.GetGithub()
			if gh != nil {
				f.addEvents.TaskFailed = gh.GetEnabled()
				f.addEvents.RunComplete = gh.GetDraftDefault()
			}
		case integrationsRowTelegram, integrationsRowTelegramChat:
			// Chat rows edit the parent Telegram config too — the
			// per-chat toggles have their own m/w shortcuts.
			f.StartTelegramEdit()
		default:
			f.StartAdd()
			f.addKind = row.Kind
		}
		return nil
	case "d":
		f.StartDeleteConfirm()
		return nil
	case "t":
		row := f.CurrentRow()
		if m.conn == nil {
			return nil
		}
		f.SetStatus("Sending test…")
		switch row.Kind {
		case integrationsRowWebhook:
			return testIntegrationCmd(m.conn, pb.IntegrationKind_WEBHOOK, row.ID)
		case integrationsRowSlack:
			return testIntegrationCmd(m.conn, pb.IntegrationKind_SLACK, row.ID)
		case integrationsRowDiscord:
			return testIntegrationCmd(m.conn, pb.IntegrationKind_DISCORD, row.ID)
		case integrationsRowGitHub:
			return testIntegrationCmd(m.conn, pb.IntegrationKind_GITHUB, "")
		case integrationsRowTelegram, integrationsRowTelegramChat:
			return testIntegrationCmd(m.conn, pb.IntegrationKind_TELEGRAM, "telegram")
		}
	case "p":
		// v10.0 Torch — mint a Telegram pairing code. Available from
		// anywhere in the outbound list; the daemon rejects it with a
		// clear message when the bridge isn't running.
		if m.conn == nil {
			return nil
		}
		f.SetStatus("Requesting pairing code…")
		return beginTelegramPairingCmd(m.conn)
	case "m", "w":
		row := f.CurrentRow()
		if row.Kind != integrationsRowTelegramChat || m.conn == nil {
			return nil
		}
		flag := "mute"
		if msg.String() == "w" {
			flag = "watch"
		}
		payload := telegramChatTogglePayload(f.cfg.GetTelegram(), row.ChatID, flag)
		if payload == nil {
			return nil
		}
		f.SetStatus("Saving…")
		return saveIntegrationCmd(m.conn, payload)
	}
	return nil
}

func (m *Model) handleIntegrationsAddKey(msg tea.KeyMsg) tea.Cmd {
	f := m.integrationsForm
	switch msg.String() {
	case "esc":
		f.CancelAdd()
		return nil
	case "left", "h":
		// Only claim h/l for kind cycling on the picker step —
		// otherwise "h" could never be typed into the URL / token
		// inputs ("https://…").
		if f.addStep == addFieldKind {
			f.CycleAddKind(-1)
			return nil
		}
	case "right", "l":
		if f.addStep == addFieldKind {
			f.CycleAddKind(+1)
			return nil
		}
	case "1":
		if f.addStep == addFieldEvents {
			f.ToggleAddEvent(0)
			return nil
		}
	case "2":
		if f.addStep == addFieldEvents {
			f.ToggleAddEvent(1)
			return nil
		}
	case "3":
		if f.addStep == addFieldEvents {
			f.ToggleAddEvent(2)
			return nil
		}
	case "4":
		// Telegram's events step carries a fourth toggle (Enabled at
		// index 0 shifts the events down); harmless no-op elsewhere.
		if f.addStep == addFieldEvents {
			f.ToggleAddEvent(3)
			return nil
		}
	}

	switch msg.Type {
	case tea.KeyTab, tea.KeyEnter:
		done := f.AdvanceAdd()
		if done {
			return m.dispatchIntegrationsAdd()
		}
		return nil
	}

	// While editing URL / label, forward the keystroke to the textinput.
	if f.addStep == addFieldURL || f.addStep == addFieldLabel {
		ti := f.InputModel()
		newTI, _ := ti.Update(msg)
		*ti = newTI
	}
	return nil
}

// handleIntegrationsInboundKey owns key dispatch while the v8.0 Echo
// Inbound tab is active. Selection mode: ↑↓ navigate, Enter edits or
// toggles, Tab returns to the outbound tab. Edit mode: Enter commits +
// dispatches saveInboundConfigCmd, Esc cancels.
func (m *Model) handleIntegrationsInboundKey(msg tea.KeyMsg) tea.Cmd {
	f := m.integrationsForm
	if f.IsInboundEditing() {
		switch msg.Type {
		case tea.KeyEnter:
			cfg := f.CommitInboundEdit()
			if cfg == nil || m.conn == nil {
				return nil
			}
			f.SetStatus("Saving inbound config…")
			return saveInboundConfigCmd(m.conn, cfg)
		case tea.KeyEsc:
			f.CancelInboundEdit()
			return nil
		}
		ti := f.InboundInputModel()
		newTI, _ := ti.Update(msg)
		*ti = newTI
		return nil
	}

	switch msg.String() {
	case "esc", "q":
		m.activeOverlay = overlayNone
		f.Reset()
		return nil
	case "up", "k":
		f.MoveInboundCursor(-1)
		return nil
	case "down", "j":
		f.MoveInboundCursor(+1)
		return nil
	case "enter":
		f.StartInboundEdit()
		// If the row was a toggle (Enabled), the draft mutated in place;
		// flush so the daemon picks up the change without an extra Enter.
		if !f.IsInboundEditing() && m.conn != nil {
			f.SetStatus("Saving inbound config…")
			return saveInboundConfigCmd(m.conn, f.FlushInboundDraft())
		}
		return nil
	}

	if msg.Type == tea.KeyTab {
		f.SwitchTab()
		return nil
	}
	return nil
}

func (m *Model) handleIntegrationsConfirmDeleteKey(msg tea.KeyMsg) tea.Cmd {
	f := m.integrationsForm
	switch msg.String() {
	case "y", "Y":
		row, ok := f.FinishDeleteConfirm(true)
		if !ok || m.conn == nil {
			return nil
		}
		// Telegram chat rows are revoked (allowlist removal), not
		// deleted — a different RPC from the config delete below.
		if row.Kind == integrationsRowTelegramChat {
			return revokeTelegramChatCmd(m.conn, row.ChatID)
		}
		var kind pb.IntegrationKind
		switch row.Kind {
		case integrationsRowWebhook:
			kind = pb.IntegrationKind_WEBHOOK
		case integrationsRowSlack:
			kind = pb.IntegrationKind_SLACK
		case integrationsRowDiscord:
			kind = pb.IntegrationKind_DISCORD
		case integrationsRowGitHub:
			kind = pb.IntegrationKind_GITHUB
		case integrationsRowTelegram:
			kind = pb.IntegrationKind_TELEGRAM
		}
		return deleteIntegrationCmd(m.conn, kind, row.ID)
	case "n", "N", "esc":
		f.FinishDeleteConfirm(false)
	}
	return nil
}

func (m *Model) dispatchIntegrationsAdd() tea.Cmd {
	f := m.integrationsForm
	kind, url, label, events, mutes := f.AddSnapshot()
	telegramPayload := f.TelegramAddSnapshot()
	f.CancelAdd()
	if m.conn == nil {
		return nil
	}
	switch kind {
	case integrationsRowTelegram:
		return saveIntegrationCmd(m.conn, telegramPayload)
	case integrationsRowWebhook:
		return saveIntegrationCmd(m.conn, &pb.WebhookIntegration{
			Label:          label,
			Url:            url,
			EnabledEvents:  events,
			ProjectMuteIds: mutes,
		})
	case integrationsRowSlack:
		return saveIntegrationCmd(m.conn, &pb.SlackIntegration{
			Label:          label,
			Url:            url,
			EnabledEvents:  events,
			ProjectMuteIds: mutes,
		})
	case integrationsRowDiscord:
		return saveIntegrationCmd(m.conn, &pb.DiscordIntegration{
			Label:          label,
			Url:            url,
			EnabledEvents:  events,
			ProjectMuteIds: mutes,
		})
	case integrationsRowGitHub:
		return saveIntegrationCmd(m.conn, &pb.GitHubIntegration{
			Enabled:       events.GetTaskFailed(),
			DraftDefault:  events.GetRunComplete(),
			ProjectScopes: mutes,
		})
	}
	return nil
}

// handleFleetInsightsKey handles input while the v6.0 Ember fleet rollup
// overlay is open. 1 / 3 / 9 / 0 cycle the window; Esc / q close.
func (m *Model) handleFleetInsightsKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q":
		m.activeOverlay = overlayNone
		return nil
	case "1":
		return m.openFleetInsightsOverlay("7d")
	case "3":
		return m.openFleetInsightsOverlay("30d")
	case "9":
		return m.openFleetInsightsOverlay("90d")
	case "0":
		return m.openFleetInsightsOverlay("all")
	}
	return nil
}

// openFleetInsightsOverlay flips the overlay on, resets the in-flight
// state, and dispatches the gRPC fetch.
func (m *Model) openFleetInsightsOverlay(window string) tea.Cmd {
	m.fleetInsightsWindow = window
	m.fleetInsights = FleetInsights{Window: window}
	m.activeOverlay = overlayFleetInsights
	if m.conn == nil {
		return nil
	}
	return loadFleetInsightsCmd(m.conn, window)
}

// handleProjectInsightsKey routes input while the v6.0 Ember per-project
// overlay is open. 1 / 3 / 9 / 0 cycle the window; Esc / q close.
func (m *Model) handleProjectInsightsKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q":
		m.activeOverlay = overlayNone
		return nil
	case "1":
		return m.openProjectInsightsOverlay("7d")
	case "3":
		return m.openProjectInsightsOverlay("30d")
	case "9":
		return m.openProjectInsightsOverlay("90d")
	case "0":
		return m.openProjectInsightsOverlay("all")
	}
	return nil
}

// openProjectInsightsOverlay flips the overlay on, resets the in-flight
// state, and dispatches the gRPC fetch for the current project.
func (m *Model) openProjectInsightsOverlay(window string) tea.Cmd {
	m.projectInsightsWindow = window
	m.projectInsights = ProjectInsights{Window: window}
	m.activeOverlay = overlayProjectInsights
	if m.conn == nil || m.projectID == "" {
		return nil
	}
	return loadProjectInsightsCmd(m.conn, m.projectID, window)
}

// handleExportPickerKey routes keys for the v6.0 Ember export overlay.
// ↑/↓ swap between Markdown / CSV; Enter triggers the export and prints
// a status-bar confirmation; Esc cancels. The picker stores the scope
// (project / single-task / global) — the same handler runs all three.
func (m *Model) handleExportPickerKey(msg tea.KeyMsg) tea.Cmd {
	if m.exportPicker == nil {
		m.activeOverlay = overlayNone
		return nil
	}
	switch msg.String() {
	case "esc":
		m.activeOverlay = overlayNone
		return nil
	case "up", "k":
		m.exportPicker.MoveUp()
		return nil
	case "down", "j":
		m.exportPicker.MoveDown()
		return nil
	case "enter":
		picker := *m.exportPicker
		m.activeOverlay = overlayNone
		return runExport(m.conn, picker)
	}
	return nil
}

func (m *Model) handleGlobalSettingsKey(msg tea.KeyMsg) tea.Cmd {
	g := m.globalSettingsForm
	if g == nil {
		m.activeOverlay = overlayNone
		return nil
	}

	if g.IsEditing() {
		switch msg.Type {
		case tea.KeyEnter:
			res := g.FinishEdit()
			if res.Err != "" {
				m.err = fmt.Errorf("%s", res.Err)
				return nil
			}
			switch res.Kind {
			case EditAgentPath:
				if m.conn != nil {
					return updateGlobalSettingsCmd(m.conn, nil, map[string]string{res.AgentName: res.Path}, nil, nil)
				}
			case EditNotify:
				if m.conn != nil {
					return updateGlobalSettingsCmd(m.conn, nil, nil, g.NotificationsProto(), nil)
				}
			case EditTerminalShell:
				if m.conn != nil {
					ts := res.TerminalShell
					return updateGlobalSettingsCmd(m.conn, nil, nil, nil, &ts)
				}
			}
			return nil
		case tea.KeyEscape:
			g.CancelEdit()
			return nil
		default:
			ti := g.InputModel()
			newTI, _ := ti.Update(msg)
			*ti = newTI
			return nil
		}
	}

	// Search overlay takes precedence: typing edits the query, Enter jumps,
	// Esc closes. Up/Down move the result cursor (handled inside MoveUp/Down
	// when searchOpen is true).
	if g.IsSearching() {
		switch msg.String() {
		case "esc":
			g.CloseSearch()
			return nil
		case "enter":
			g.ActivateSearch()
			return nil
		case "up":
			g.MoveSearchUp()
			return nil
		case "down":
			g.MoveSearchDown()
			return nil
		default:
			ti := g.InputModel()
			newTI, _ := ti.Update(msg)
			*ti = newTI
			return nil
		}
	}

	switch msg.String() {
	case "esc":
		m.activeOverlay = overlayNone
		g.Reset()
		return nil
	case "/":
		g.OpenSearch()
		return nil
	case "tab", "shift+tab":
		g.SwitchPane()
		return nil
	case "up", "k":
		g.MoveUp()
		return nil
	case "down", "j":
		g.MoveDown()
		return nil
	case " ":
		if g.ToggleNotify() && m.conn != nil {
			return updateGlobalSettingsCmd(m.conn, nil, nil, g.NotificationsProto(), nil)
		}
		if changed, val := g.ToggleSandbox(); changed && m.conn != nil {
			return updateGlobalSandboxCmd(m.conn, val)
		}
		return nil
	case "enter":
		// Categories pane: drill in.
		if g.ActivePane() == paneCategories {
			g.SelectCategoryByCursor()
			return nil
		}
		if g.StartEdit() {
			return nil
		}
		// Notify toggles also accept Enter for consistency.
		if g.ToggleNotify() && m.conn != nil {
			return updateGlobalSettingsCmd(m.conn, nil, nil, g.NotificationsProto(), nil)
		}
		// Global sandbox: toggle (v11.1).
		if changed, val := g.ToggleSandbox(); changed && m.conn != nil {
			return updateGlobalSandboxCmd(m.conn, val)
		}
		// Default selector: cycle.
		changed, val := g.CycleDefault()
		if changed && m.conn != nil {
			v := val
			return updateGlobalSettingsCmd(m.conn, &v, nil, nil, nil)
		}
		return nil
	}
	return nil
}

// handleQuickAddKey routes input while the quick-add overlay is open
// (v10 Torch): Ctrl+s creates the batch, Tab flips between the editor and
// the draft/ready toggle, Esc cancels.
func (m *Model) handleQuickAddKey(msg tea.KeyMsg) tea.Cmd {
	if m.quickAddForm == nil {
		return nil
	}

	switch {
	case key.Matches(msg, overlayKeys.Save):
		return m.saveQuickAddForm()
	case key.Matches(msg, overlayKeys.Cancel):
		m.activeOverlay = overlayNone
		m.quickAddForm = nil
		return nil
	case key.Matches(msg, overlayKeys.Tab):
		m.quickAddForm.FocusNext()
		return nil
	}

	// Status field: toggle on space/enter
	if m.quickAddForm.FocusIndex() == quickAddFocusStatus {
		if msg.Type == tea.KeySpace || msg.Type == tea.KeyEnter {
			m.quickAddForm.ToggleStatus()
		}
		return nil
	}

	// Forward everything else to the editor.
	ta := m.quickAddForm.TextArea()
	newTA, _ := ta.Update(msg)
	*ta = newTA
	return nil
}

func (m *Model) handleTaskFormKey(msg tea.KeyMsg) tea.Cmd {
	if m.taskForm == nil {
		return nil
	}

	switch {
	case key.Matches(msg, overlayKeys.Save):
		return m.saveTaskForm()
	case key.Matches(msg, overlayKeys.Cancel):
		m.activeOverlay = overlayNone
		m.taskForm = nil
		return nil
	case key.Matches(msg, overlayKeys.Tab):
		m.taskForm.FocusNext()
		return nil
	}

	// Agent cycler: space/enter/right cycles forward, left cycles back.
	if m.taskForm.FocusIndex() == taskFormFocusAgent {
		switch msg.Type {
		case tea.KeySpace, tea.KeyEnter, tea.KeyRight:
			m.taskForm.CycleAgentNext()
		case tea.KeyLeft:
			m.taskForm.CycleAgentPrev()
		}
		return nil
	}

	// Status field: toggle on space/enter
	if m.taskForm.FocusIndex() == taskFormFocusStatus {
		if msg.Type == tea.KeySpace || msg.Type == tea.KeyEnter {
			m.taskForm.ToggleStatus()
		}
		return nil
	}

	// Finish cycler (v11): same keys as the agent cycler.
	if m.taskForm.FocusIndex() == taskFormFocusFinish {
		switch msg.Type {
		case tea.KeySpace, tea.KeyEnter, tea.KeyRight:
			m.taskForm.CycleFinishNext()
		case tea.KeyLeft:
			m.taskForm.CycleFinishPrev()
		}
		return nil
	}

	// Forward to active input
	switch m.taskForm.FocusIndex() {
	case taskFormFocusTitle:
		ti := m.taskForm.TitleInput()
		newTI, _ := ti.Update(msg)
		*ti = newTI
	case taskFormFocusPrompt:
		ta := m.taskForm.PromptArea()
		newTA, _ := ta.Update(msg)
		*ta = newTA
	case taskFormFocusCriteria:
		ta := m.taskForm.CriteriaArea()
		newTA, _ := ta.Update(msg)
		*ta = newTA
	}

	return nil
}
