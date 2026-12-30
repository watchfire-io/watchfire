// Package agent handles agent lifecycle management for the daemon.
package agent

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/watchfire-io/watchfire/internal/config"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/backend"
	"github.com/watchfire-io/watchfire/internal/daemon/agent/prompts"
	"github.com/watchfire-io/watchfire/internal/daemon/insights"
	"github.com/watchfire-io/watchfire/internal/daemon/metrics"
	"github.com/watchfire-io/watchfire/internal/daemon/notify"
	"github.com/watchfire-io/watchfire/internal/daemon/task"
	"github.com/watchfire-io/watchfire/internal/models"
)

// Manager-level constants.
const (
	pollTaskStatusInterval = 5 * time.Second
	pollSignalFileInterval = 3 * time.Second
	maxTaskRestarts        = 3 // Stop chaining after this many consecutive restarts of the same task
)

// Mode defines the mode an agent runs in.
type Mode string

// Agent modes.
const (
	ModeChat               Mode = "chat"
	ModeTask               Mode = "task"
	ModeStartAll           Mode = "start-all"
	ModeWildfire           Mode = "wildfire"
	ModeGenerateDefinition Mode = "generate-definition"
	ModeGenerateTasks      Mode = "generate-tasks"
	ModeRetrofitDefinition Mode = "retrofit-definition"
	// ModeSession (v11) is a session a person started by hand. With a task
	// behind it (kind "session") it works in its own worktree and waits for
	// a finish action; without one it works in the project's own checkout,
	// like chat, alongside the primary agent. It never chains.
	ModeSession Mode = "session"
)

// WildfirePhase identifies the current phase within wildfire mode.
type WildfirePhase string

// WildfirePhase values.
const (
	WildfirePhaseNone     WildfirePhase = ""
	WildfirePhaseExecute  WildfirePhase = "execute"
	WildfirePhaseRefine   WildfirePhase = "refine"
	WildfirePhaseGenerate WildfirePhase = "generate"
)

// RunningAgent tracks a currently running agent session.
type RunningAgent struct {
	// SessionID (v11) identifies a session that runs alongside the project's
	// primary agent. Empty for the primary agent — the one every v10 client
	// addresses by project ID alone.
	SessionID string
	// Slot is a small per-project number (1..N), reused when a session ends.
	// Exported to the agent as WATCHFIRE_SESSION_SLOT for port offsets.
	Slot          int
	ProjectID     string
	ProjectName   string
	ProjectPath   string
	ProjectColor  string
	Mode          Mode
	WildfirePhase WildfirePhase
	TaskNumber    int
	TaskTitle     string
	SessionName   string // --name value passed to agent (used for transcript lookup)
	// ConversationID ties this run to the others of the same conversation
	// (the session it resumed, the ones that resume it). Always set.
	ConversationID string
	// ResumeSessionID is the agent-side session this run continues ("" for
	// a fresh conversation). Its transcript is found by ID, not by name.
	ResumeSessionID string
	WorktreePath    string
	BackendName     string    // resolved agent backend name (e.g. "claude-code", "codex")
	StartedAt       time.Time // when the current session started (UTC)
	// RunStartedAt is the wall-clock time the autonomous run started (the
	// rising edge of agentStatus.isRunning for this project). For chained
	// runs (start-all / wildfire), this is the start time of the FIRST agent
	// in the chain — preserved across StartAgent calls so the run-complete
	// notification can compute "tasks updated within the run window".
	RunStartedAt time.Time
	Process      *Process
	// Sandbox is the sandbox backend this agent was started with. A chain
	// (run-all / wildfire) forwards it so every task of a run uses the
	// sandbox the run was started with — before v11 chained tasks silently
	// fell back to "auto", ignoring both the project's setting and a
	// --sandbox override.
	Sandbox string
	// taskGuard is a copy of the task as it stood when the agent started
	// (v11). Agents edit the task file to report completion; one that
	// rewrites the whole file can drop the daemon's bookkeeping. The guard
	// lets the daemon put those fields back before acting on the result.
	taskGuard   *models.Task
	checksGuard *models.ProjectChecks // v12 — the project's checks at that moment, for automated modes
	userStopped bool                  // set by StopAgentByUser to prevent chaining in wildfire/start-all

	// v12 — run journal and recovery (journal.go, ratelimit.go).
	startOpts    StartOptions // as given, to start the same work again
	pid          int
	procStart    string // tells this process from a later one with the same pid
	taskFinished bool   // the task's merge / PR step has run
	resumes      int    // consecutive daemon restarts this run was resumed after
	rateResume   bool   // stopped to start again after a usage limit
}

// Key returns the key the agent is registered under: the session ID for an
// additional session, the project ID for the primary agent.
func (a *RunningAgent) Key() string {
	return slotKey(a.ProjectID, a.SessionID)
}

// slotKey is the manager's map key for an agent slot. The primary agent of
// a project keeps the v10 key (the project ID), so every existing call that
// passes a project ID keeps addressing it.
func slotKey(projectID, sessionID string) string {
	if sessionID != "" {
		return sessionID
	}
	return projectID
}

// NewSessionID returns a fresh 8-character session identifier.
func NewSessionID() string {
	const chars = "abcdefghijklmnopqrstuvwxyz0123456789"
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("s%07d", time.Now().UnixNano()%10000000)
	}
	for i := range b {
		b[i] = chars[int(b[i])%len(chars)]
	}
	return string(b)
}

// ErrTaskBusy is returned when a task is already being worked on by another
// session of the same project.
var ErrTaskBusy = errors.New("task is already running in another session")

// ErrSessionRunning is returned when a start names a session ID that is
// already running. Additional sessions are never replaced.
var ErrSessionRunning = errors.New("session is already running")

// StartOptions contains options for starting an agent.
type StartOptions struct {
	// Resumes (v12) counts consecutive daemon restarts this run was resumed
	// after without a task finishing in between.
	Resumes int
	// SessionID (v11) starts the agent as an additional session alongside
	// the project's primary agent. Empty = the primary agent (v10 behavior).
	SessionID     string
	ProjectID     string
	ProjectName   string
	ProjectPath   string
	ProjectColor  string
	Mode          Mode
	WildfirePhase WildfirePhase
	TaskNumber    int
	TaskTitle     string
	TaskPrompt    string // Simple positional argument: "Implement Task #0001: ..."
	// Agent (v11) is a backend override for a start that has no task to
	// carry one — a hand-started session in the project's own checkout.
	// A task's own agent, when set, still wins.
	Agent            string
	TaskSystemPrompt string // Full system prompt with task details
	Rows             int
	Cols             int
	Sandbox          string // "auto" | "seatbelt" | "landlock" | "bwrap" | "none"
	// ResumeSessionID (v11) continues an earlier conversation: the agent's
	// own session ID, as read from a stored transcript. Ignored by backends
	// that cannot resume.
	ResumeSessionID string
	// ResumeTranscript is the stored transcript of that conversation, for
	// backends that need it put back before they can continue it.
	ResumeTranscript string
	// ConversationID (v11) is the conversation this run belongs to. A
	// resumed session passes the ID of the conversation it continues; empty
	// starts a new conversation with a fresh ID.
	ConversationID string
	RunStartedAt   time.Time // Set by the chain-restart path so the next agent inherits the run-window anchor; zero on a fresh run.
}

// ErrAgentBusy is returned when a chat-mode start is refused because it would
// displace a non-chat agent (a task run, wildfire/start-all, or a one-shot
// generate/retrofit session). Clients auto-start chat whenever they observe
// isRunning=false, and that observation can land in the window where a
// run-all/wildfire chain has removed the finished agent but not yet
// registered the next one — letting the chat start through would mark the
// freshly chained agent userStopped and silently halt the run with ready
// tasks still queued. A user who wants chat while such an agent is running
// must stop it explicitly first.
var ErrAgentBusy = errors.New("agent busy")

// refuseChatStart decides whether an incoming start must be refused instead
// of displacing current state. Only chat-mode starts are ever refused: chat
// may replace chat (restart), but never a non-chat agent, never anything
// while a chain transition is mid-flight (chaining=true), and never anything
// while a deliberate mode switch is mid-replace (replacing=true — the
// previous agent has been killed and the requested one is not registered
// yet; the GUI/TUI opportunistic chat auto-start observes exactly that gap
// and would otherwise take the slot from the user's switch, v10.0.4).
// Non-chat starts keep the existing deliberate replace semantics.
func refuseChatStart(mode Mode, existing *RunningAgent, chaining, replacing bool) error {
	if mode != ModeChat {
		return nil
	}
	if existing != nil && existing.Mode != ModeChat {
		return fmt.Errorf("%w: %s agent is running — stop it before starting chat", ErrAgentBusy, existing.Mode)
	}
	if chaining {
		return fmt.Errorf("%w: run is chaining to the next task", ErrAgentBusy)
	}
	if replacing {
		return fmt.Errorf("%w: a mode switch is replacing the running agent", ErrAgentBusy)
	}
	return nil
}

// Manager handles agent lifecycle operations.
type Manager struct {
	mu              sync.RWMutex
	agents          map[string]*RunningAgent // keyed by ProjectID
	taskRestarts    map[string]int           // keyed by ProjectID — consecutive restarts of the same task
	chaining        map[string]bool          // keyed by ProjectID — true between "finished agent removed" and "next chained agent registered"
	chainProject    map[string]string        // slot key → ProjectID for slots mid-chain (v11; lets a lane see that sibling lanes are still running)
	laneMu          map[string]*sync.Mutex   // ProjectID → mutex serializing "pick next task + start it" across parallel run-all lanes (v11)
	replacing       map[string]bool          // keyed by ProjectID — true while StartAgent is killing a running agent to replace it (v10.0.4)
	onStateChangeFn func(projectID string)   // an agent's activity or issue changed
	onChangeFn      func()                   // called when agent state changes (for tray updates)
	nextTaskFn      func(projectID, projectPath string, mode Mode, phase WildfirePhase, rows, cols int) (*StartOptions, error)
	onTaskDoneFn    func(projectPath string, taskNumber int, worktreePath string) TaskDoneResult // v5.0 — structured outcome; chain advances iff TaskDoneOK
	watchProjectFn  func(projectID, projectPath string)                                          // called to ensure project watcher is active
	notifyBus       *notify.Bus                                                                  // optional; nil disables in-process fan-out (headless log file is still written)
	// preflightIssues holds issues detected before any Process exists (e.g.
	// sandbox_denied at StartAgent preflight, #17). The regular issue
	// plumbing hangs off a running Process, so these ride AgentStatus.issue
	// via PreflightIssue() while no agent is running. Keyed by ProjectID.
	preflightIssues map[string]*AgentIssue

	// v12 — run journal (journal.go) and usage-limit waits (ratelimit.go).
	// All keyed by slot.
	repairing          map[string]repair                  // slot key → task about to get its agent back after failed checks
	inTransit          map[string]models.RunningAgentInfo // runs with no agent right now: between two tasks, or being recovered
	rateWaits          map[string]int                     // waits with no announced reset time, on the current task
	monitors           sync.WaitGroup                     // running monitorProcess goroutines
	shuttingDown       bool                               // StopAll was called: no more starts, journal frozen
	quitting           bool                               // the shutdown is the user quitting on purpose
	finishedAtShutdown map[string]bool                    // completion step done after StopAll was called
	haltedAtShutdown   map[string]bool                    // … and failed
}

// NewManager creates a new agent manager.
func NewManager() *Manager {
	return &Manager{
		agents:          make(map[string]*RunningAgent),
		taskRestarts:    make(map[string]int),
		chaining:        make(map[string]bool),
		chainProject:    make(map[string]string),
		laneMu:          make(map[string]*sync.Mutex),
		replacing:       make(map[string]bool),
		preflightIssues: make(map[string]*AgentIssue),

		repairing:          make(map[string]repair),
		inTransit:          make(map[string]models.RunningAgentInfo),
		rateWaits:          make(map[string]int),
		finishedAtShutdown: make(map[string]bool),
		haltedAtShutdown:   make(map[string]bool),
	}
}

// setChaining marks (or clears) the chain-transition window for a project.
func (m *Manager) setChaining(projectID string, v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v {
		m.chaining[projectID] = true
	} else {
		delete(m.chaining, projectID)
		delete(m.chainProject, projectID)
	}
}

// laneLock returns the mutex that serializes next-task selection for a
// project's run-all lanes.
func (m *Manager) laneLock(projectID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	mu, ok := m.laneMu[projectID]
	if !ok {
		mu = &sync.Mutex{}
		m.laneMu[projectID] = mu
	}
	return mu
}

// otherLanesActiveLocked reports whether another slot of the project is
// still running, or about to continue, a run-all chain. Caller holds m.mu.
func (m *Manager) otherLanesActiveLocked(projectID, key string) bool {
	for k, a := range m.agents {
		if k != key && a.ProjectID == projectID && a.Mode == ModeStartAll {
			return true
		}
	}
	for k, pid := range m.chainProject {
		if k != key && pid == projectID {
			return true
		}
	}
	return false
}

// freeSlotLocked returns the smallest slot number not used by a running
// agent of the project. Caller holds m.mu.
func (m *Manager) freeSlotLocked(projectID string) int {
	used := map[int]bool{}
	for _, a := range m.agents {
		if a.ProjectID == projectID {
			used[a.Slot] = true
		}
	}
	for i := 1; ; i++ {
		if !used[i] {
			return i
		}
	}
}

// BusyTasks returns the task numbers currently being worked on by any
// session of the project.
func (m *Manager) BusyTasks(projectID string) map[int]bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[int]bool{}
	for _, a := range m.agents {
		if a.ProjectID == projectID && a.TaskNumber > 0 {
			out[a.TaskNumber] = true
		}
	}
	for _, r := range m.repairing {
		if r.projectID == projectID {
			out[r.taskNumber] = true
		}
	}
	return out
}

// ListProjectAgents returns every running agent of a project: the primary
// agent first (when running), then additional sessions by slot.
func (m *Manager) ListProjectAgents(projectID string) []*RunningAgent {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*RunningAgent
	for _, a := range m.agents {
		if a.ProjectID == projectID {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].SessionID == "") != (out[j].SessionID == "") {
			return out[i].SessionID == ""
		}
		return out[i].Slot < out[j].Slot
	})
	return out
}

// FindAgentForTask returns the running agent working on a task, if any.
func (m *Manager) FindAgentForTask(projectID string, taskNumber int) (*RunningAgent, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.agents {
		if a.ProjectID == projectID && a.TaskNumber == taskNumber && taskNumber > 0 {
			return a, true
		}
	}
	return nil, false
}

// PreflightIssue returns the issue recorded at StartAgent preflight for the
// project, if any. Used by GetAgentStatus to surface start-refusals (e.g. a
// sandbox-denied project path) through the normal agent-issue plumbing even
// though no Process exists to carry them.
func (m *Manager) PreflightIssue(projectID string) *AgentIssue {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.preflightIssues[projectID]
}

// setPreflightIssue records (or clears, with nil) a preflight issue.
func (m *Manager) setPreflightIssue(projectID string, issue *AgentIssue) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if issue == nil {
		delete(m.preflightIssues, projectID)
	} else {
		m.preflightIssues[projectID] = issue
	}
}

// SetOnStateChange sets a callback invoked when an agent's activity or issue
// changes, on its own goroutine.
// An empty project ID stands for any of them.
func (m *Manager) SetOnStateChange(fn func(projectID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onStateChangeFn = fn
}

func (m *Manager) notifyState(projectID string) {
	m.mu.RLock()
	fn := m.onStateChangeFn
	m.mu.RUnlock()
	if fn != nil {
		fn(projectID)
	}
}

// SetOnChange sets a callback that is invoked whenever the agent state changes
// (agent started, stopped, or process exited). Used to notify the system tray.
func (m *Manager) SetOnChange(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onChangeFn = fn
}

// SetNextTaskFn sets a callback used by start-all and wildfire modes to resolve the next task.
func (m *Manager) SetNextTaskFn(fn func(projectID, projectPath string, mode Mode, phase WildfirePhase, rows, cols int) (*StartOptions, error)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextTaskFn = fn
}

// SetOnTaskDoneFn sets a callback invoked after an agent exits for a task.
// Used for git merge + worktree cleanup. The returned TaskDoneResult.Outcome
// drives chain control (only TaskDoneOK advances the run-all / wildfire
// queue); TaskDoneMergeFailed additionally surfaces a TASK_FAILED-shaped
// notification through emitTaskDoneFailure so a silent halt is no longer
// possible (v5.0 spec — "Run-all does not silently halt on a merge failure").
func (m *Manager) SetOnTaskDoneFn(fn func(projectPath string, taskNumber int, worktreePath string) TaskDoneResult) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onTaskDoneFn = fn
}

// SetWatchProjectFn sets a callback used to ensure the project watcher is active.
// Called from StartAgent so that chained agents (wildfire/start-all) re-watch the project,
// picking up directories (like .watchfire/tasks/) that may not have existed at initial watch time.
func (m *Manager) SetWatchProjectFn(fn func(projectID, projectPath string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.watchProjectFn = fn
}

// SetNotifyBus wires the notification bus the manager should fan run-complete
// (and, in 0049, task-failed) events into. Optional — when nil the manager
// still appends to the headless `notifications.log` fallback.
func (m *Manager) SetNotifyBus(b *notify.Bus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notifyBus = b
}

// StartAgent starts an agent for the given project.
// If an agent is already running for this project, it is stopped first.
func (m *Manager) StartAgent(opts StartOptions) (*RunningAgent, error) {
	if opts.Sandbox == "" {
		proj, _ := config.LoadProject(opts.ProjectPath)
		opts.Sandbox = projectSandbox(proj)
	}
	// Sandbox preflight (#17): refuse to start inside a denied root (e.g.
	// ~/Desktop) with the actionable message, BEFORE any PTY is spawned —
	// otherwise the agent dies opaquely inside the sandbox. The refusal is
	// also recorded as a preflight issue so GetAgentStatus surfaces it in
	// the chat window via the agent-issue plumbing (pre-v10 registrations
	// under a denied root can still exist). An explicitly unsandboxed run
	// (sandbox=none) is exempt — nothing is denied to it.
	if home, homeErr := os.UserHomeDir(); homeErr == nil && opts.Sandbox != SandboxNone {
		if denial := CheckProjectPath(home, opts.ProjectPath); denial != nil {
			m.setPreflightIssue(opts.ProjectID, &AgentIssue{
				Type:       AgentIssueSandboxDenied,
				DetectedAt: time.Now(),
				Message:    denial.Error(),
			})
			config.ProjectLogf(opts.ProjectID, "[agent] Start refused by sandbox preflight: %v", denial)
			return nil, denial
		}
	}
	if err := checkSandbox(opts.Sandbox); err != nil {
		m.setPreflightIssue(opts.ProjectID, &AgentIssue{
			Type:       AgentIssueSandboxDenied,
			DetectedAt: time.Now(),
			Message:    "The agent was not started: " + err.Error() + ".",
		})
		config.ProjectLogf(opts.ProjectID, "[agent] Start refused: %v", err)
		return nil, err
	}
	m.setPreflightIssue(opts.ProjectID, nil)

	// key is the slot this start targets: the project ID for the primary
	// agent, the session ID for an additional session (v11).
	key := slotKey(opts.ProjectID, opts.SessionID)

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return nil, ErrShuttingDown
	}
	if opts.TaskNumber > 0 && IsVerifying(opts.ProjectPath, opts.TaskNumber) {
		m.mu.Unlock()
		return nil, fmt.Errorf("the work of task #%04d is being checked — wait for the result, or stop the checks first", opts.TaskNumber)
	}

	// Additional sessions are never replaced, and no task may run in two
	// sessions of one project at once.
	if opts.SessionID != "" {
		if _, running := m.agents[key]; running {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: %s", ErrSessionRunning, opts.SessionID)
		}
	}
	if opts.TaskNumber > 0 {
		for k, a := range m.agents {
			if k != key && a.ProjectID == opts.ProjectID && a.TaskNumber == opts.TaskNumber {
				m.mu.Unlock()
				return nil, fmt.Errorf("%w: task #%04d", ErrTaskBusy, opts.TaskNumber)
			}
		}
	}

	// A chat start never displaces a working agent or a chain mid-transition
	// (see ErrAgentBusy). Checked before the replace path below so the
	// running agent is never marked userStopped by a racing chat auto-start.
	if err := refuseChatStart(opts.Mode, m.agents[key], m.chaining[key], m.replacing[key]); err != nil {
		m.mu.Unlock()
		config.ProjectLogf(opts.ProjectID, "[agent] Chat start refused: %v", err)
		return nil, err
	}

	// If an agent is already running, stop it before starting a new one.
	if existing, ok := m.agents[key]; ok {
		existing.userStopped = true // prevent wildfire/start-all chaining
		proc := existing.Process
		// Mark the replace window (v10.0.4). Between the kill below and the
		// registration of the requested agent, m.agents has no entry for the
		// project; the GUI/TUI poll status every ~2s and auto-start chat the
		// moment they see isRunning=false. Without this mark that chat start
		// passed the gate, grabbed the slot, and the user's deliberate switch
		// (Telegram /wildfire, a GUI mode button, …) then found "an agent"
		// still present after its poll and failed with a misleading timeout
		// — leaving a fresh chat where wildfire was asked for. The gate
		// refuses chat while replacing is set; the mark is cleared under the
		// re-acquired lock, which is then held through registration, so no
		// chat start can interleave after that point either.
		m.replacing[key] = true
		m.mu.Unlock() // release lock — monitorProcess needs it for cleanup

		proc.Stop() // blocking: sends SIGTERM, waits for exit
		m.stopChecksOf(key, existing)

		// Poll until monitorProcess finishes cleanup (removes from map)
		for i := 0; i < 100; i++ { // 10s max (100 × 100ms)
			time.Sleep(100 * time.Millisecond)
			m.mu.RLock()
			_, stillRunning := m.agents[key]
			m.mu.RUnlock()
			if !stillRunning {
				break
			}
		}

		m.mu.Lock() // re-acquire for rest of StartAgent
		delete(m.replacing, key)
		if m.shuttingDown {
			m.mu.Unlock()
			return nil, ErrShuttingDown
		}
		// If still present after the wait, bail — and say which case it is:
		// the old process never left (cleanup stalled), or a different
		// non-chat start (another client's deliberate switch) took the slot.
		if curr, ok := m.agents[key]; ok {
			m.mu.Unlock()
			if curr.Process == proc {
				return nil, fmt.Errorf("timed out waiting for previous agent to stop")
			}
			return nil, fmt.Errorf("another %s agent was started while the previous one was being replaced", curr.Mode)
		}
	}

	// Ensure the project watcher is active (re-watches directories like .watchfire/tasks/
	// that may have been created since the initial watch).
	if m.watchProjectFn != nil {
		m.watchProjectFn(opts.ProjectID, opts.ProjectPath)
	}

	// Load project config for definition and agent selection
	project, err := config.LoadProject(opts.ProjectPath)
	if err != nil {
		config.ProjectLogf(opts.ProjectID, "[agent] Warning: could not load project config: %v", err)
	}

	// Load the task early for task-scoped modes so its Agent override flows
	// through resolveBackend. Chat and wildfire refine/generate phases have
	// no task, so taskAgent stays empty and behaviour is unchanged.
	isTaskScoped := (opts.Mode == ModeTask || opts.Mode == ModeStartAll || opts.Mode == ModeSession ||
		(opts.Mode == ModeWildfire && opts.WildfirePhase == WildfirePhaseExecute)) && opts.TaskNumber > 0
	var taskModel *models.Task
	if isTaskScoped {
		taskMgr := task.NewManager()
		if t, taskErr := taskMgr.GetTask(opts.ProjectPath, opts.TaskNumber); taskErr == nil && t != nil {
			taskModel = t
		}
	}
	taskAgent := strings.TrimSpace(opts.Agent)
	if taskModel != nil && strings.TrimSpace(taskModel.Agent) != "" {
		taskAgent = taskModel.Agent
	}

	// Resolve which agent backend to use for this session. Chain:
	// task override → project default → global default → claude-code.
	settings, _ := config.LoadSettings()
	be, err := resolveBackend(taskAgent, project, settings)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}

	// Resolve agent binary path via the backend.
	agentPath, err := be.ResolveExecutable(settings)
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("failed to find %s binary: %w", be.Name(), err)
	}

	// Determine working directory, system prompt, and positional args
	workDir := opts.ProjectPath
	composedPrompt := prompts.ComposePrompt(project) // default: chat mode
	var taskArgs []string
	var worktreePath string
	var branchName string

	if isTaskScoped {
		// 0. Auto-commit any uncommitted changes on main. A dirty main blocks
		//    the post-task merge and silently halts chaining — commit upfront
		//    so the merge path always has a clean target.
		//
		//    v11: only when the work is going to be merged into this
		//    checkout. With a managed finish action that leaves the checkout
		//    alone (PR, push, keep, ask) the user's uncommitted edits are
		//    none of Watchfire's business and are never touched.
		managed := taskModel != nil && models.UsesManagedWorkspace(project, taskModel)
		if !managed || models.ResolveFinishAction(project, taskModel) == models.FinishMerge {
			if stepErr := CommitDirtyMain(opts.ProjectPath); stepErr != nil {
				config.ProjectLogf(opts.ProjectID, "[agent] Warning: pre-run auto-commit of main failed: %v", stepErr)
			}
		}

		// 1. Create git worktree
		var wt string
		if taskModel != nil {
			ws, _, wsErr := PrepareWorkspace(opts.ProjectPath, project, taskModel)
			if wsErr != nil {
				m.mu.Unlock()
				return nil, fmt.Errorf("failed to create worktree: %w", wsErr)
			}
			wt = ws.Path
			branchName = ws.Branch
			if opts.Mode == ModeSession {
				// A hand-started session has no task-completion step; it
				// gets the chat context plus where it is working.
				opts.TaskSystemPrompt = prompts.ComposeSessionSystemPrompt(project,
					PromptWorkspace(opts.ProjectPath, project, taskModel, ws))
			}
		} else {
			var wtErr error
			wt, wtErr = EnsureWorktree(opts.ProjectPath, opts.TaskNumber)
			if wtErr != nil {
				m.mu.Unlock()
				return nil, fmt.Errorf("failed to create worktree: %w", wtErr)
			}
			branchName = config.LegacyBranch(opts.TaskNumber)
		}
		workDir = wt
		worktreePath = wt

		// 2. The task is marked as started right before the launch, below.

		// 3. Use task-specific system prompt (includes task details)
		if opts.TaskSystemPrompt != "" {
			composedPrompt = opts.TaskSystemPrompt
		}

		// 4. Simple positional argument: "Implement Task #0001: Title"
		if opts.TaskPrompt != "" {
			taskArgs = append(taskArgs, opts.TaskPrompt)
		}
	}

	// v11 — a hand-started session in the project's own checkout: the chat
	// context, no worktree, no task; the user's prompt (if any) is the
	// first message.
	if opts.Mode == ModeSession && !isTaskScoped && opts.TaskPrompt != "" {
		taskArgs = append(taskArgs, opts.TaskPrompt)
	}

	// Wildfire refine/generate phases: run at project root (no worktree)
	if opts.Mode == ModeWildfire &&
		(opts.WildfirePhase == WildfirePhaseRefine || opts.WildfirePhase == WildfirePhaseGenerate) {
		if opts.TaskSystemPrompt != "" {
			composedPrompt = opts.TaskSystemPrompt
		}
		if opts.TaskPrompt != "" {
			taskArgs = append(taskArgs, opts.TaskPrompt)
		}
	}

	// Generate definition/tasks modes: run at project root (no worktree)
	if opts.Mode == ModeGenerateDefinition || opts.Mode == ModeGenerateTasks {
		if opts.TaskSystemPrompt != "" {
			composedPrompt = opts.TaskSystemPrompt
		}
		if opts.TaskPrompt != "" {
			taskArgs = append(taskArgs, opts.TaskPrompt)
		}
	}

	if !models.SandboxEnabled(opts.Sandbox) {
		composedPrompt = prompts.Unsandboxed(composedPrompt)
	}

	// Build command via the resolved backend.
	sessionName := buildSessionName(opts.ProjectName, opts.Mode, opts.WildfirePhase, opts.TaskNumber, opts.TaskTitle)
	// Sessions in the main checkout have no task to tell them apart, and
	// they share a folder: without the session ID in the name, two of them
	// would be indistinguishable to the transcript lookup, and one could be
	// saved with the other's conversation.
	if opts.Mode == ModeSession && opts.TaskNumber == 0 && opts.SessionID != "" {
		sessionName += "-" + opts.SessionID
	}

	// Deliver the composed system prompt via the backend. For Claude this
	// is a no-op (the prompt rides the CLI flag); for Codex this materialises
	// a per-session CODEX_HOME with AGENTS.md plus auth symlinks.
	if err := installSystemPrompt(be, workDir, sessionName, composedPrompt); err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("failed to install system prompt: %w", err)
	}

	var initialPrompt string
	if len(taskArgs) > 0 {
		initialPrompt = taskArgs[0]
	}
	conversationID := opts.ConversationID
	if conversationID == "" {
		conversationID = uuid.NewString()
	}
	resumeID := opts.ResumeSessionID
	if _, canResume := be.(backend.Resumer); !canResume {
		resumeID = ""
	}
	if inst, needs := be.(backend.ResumeInstaller); needs && resumeID != "" {
		if resumeErr := inst.InstallResume(sessionName, resumeID, opts.ResumeTranscript); resumeErr != nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("could not restore the conversation for the agent: %w", resumeErr)
		}
	}
	eventsFile, started := "", false
	reporter, reports := be.(backend.StateReporter)
	if reports {
		if eventsFile, err = newEventsFile(); err != nil {
			config.ProjectLogf(opts.ProjectID, "[agent] The agent's state will be read off the screen: %v", err)
		}
		defer func() {
			if !started {
				removeEventsFile(eventsFile)
			}
		}()
	}
	built, err := be.BuildCommand(backend.CommandOpts{
		WorkDir:         workDir,
		SessionName:     sessionName,
		SystemPrompt:    composedPrompt,
		InitialPrompt:   initialPrompt,
		ResumeSessionID: resumeID,
		EventsFile:      eventsFile,
	})
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("failed to build agent command: %w", err)
	}
	args := built.Args

	// Get home directory
	homeDir, err := os.UserHomeDir()
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("failed to get home directory: %w", err)
	}

	// Spawn sandboxed command — sandbox scoped to project root (covers worktrees + task files)
	sandbox := opts.Sandbox
	// v11 — a worktree outside the project directory (worktree_root) is not
	// covered by the project-root write grant; add it explicitly.
	extras := be.SandboxExtras()
	if worktreePath != "" && !config.IsInside(opts.ProjectPath, worktreePath) {
		extras.WritableSubpaths = append(append([]string(nil), extras.WritableSubpaths...), worktreePath)
	}

	if eventsFile != "" {
		extras.WritableSubpaths = append(append([]string(nil), extras.WritableSubpaths...), filepath.Dir(eventsFile))
	}

	// v11 — run the project's setup command once per worktree, inside the
	// PTY, before the agent.
	if worktreePath != "" && project != nil && strings.TrimSpace(project.SetupCommand) != "" && runtime.GOOS != "windows" {
		agentPath, args = wrapWithSetup(strings.TrimSpace(project.SetupCommand), worktreePath, agentPath, args)
	}

	slot := m.freeSlotLocked(opts.ProjectID)

	cmd, sandboxTmp, err := SpawnSandboxedWith(sandbox, homeDir, opts.ProjectPath, extras, agentPath, args...)
	if err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("failed to create sandboxed command: %w", err)
	}
	// Override working directory to worktree for task mode
	cmd.Dir = workDir
	// Merge backend-contributed env vars (e.g. CODEX_HOME) into the sandbox
	// env without losing sandbox-driven changes (StripEnv, TERM, COLORTERM).
	cmd.Env = mergeBackendEnv(cmd.Env, built.Env)
	// v11 — let scripts and agents tell sessions apart (port offsets etc.).
	cmd.Env = setEnv(cmd.Env, "WATCHFIRE_SESSION_SLOT", strconv.Itoa(slot))
	cmd.Env = setEnv(cmd.Env, "WATCHFIRE_PROJECT_ROOT", opts.ProjectPath)
	if worktreePath != "" {
		cmd.Env = setEnv(cmd.Env, "WATCHFIRE_WORKTREE", worktreePath)
		cmd.Env = setEnv(cmd.Env, "WATCHFIRE_BRANCH", branchName)
		cmd.Env = setEnv(cmd.Env, "WATCHFIRE_TASK_NUMBER", strconv.Itoa(opts.TaskNumber))
	}

	// Mark the task as started (AgentSessions++, StartedAt, draft→ready). From
	// the launch on, the file is the agent's: written afterwards, this would
	// undo the "done" of an agent that is quick. A failed launch puts the file
	// back, so that no task looks started without an agent behind it.
	unstart := func() {}
	if isTaskScoped && taskModel != nil {
		before := *taskModel
		unstart = func() { _ = config.SaveTask(opts.ProjectPath, &before) }
		taskModel.Start()
		if taskModel.Status == models.TaskStatusDraft {
			taskModel.Status = models.TaskStatusReady
		}
		_ = config.SaveTask(opts.ProjectPath, taskModel)
	}

	// Start in PTY
	proc, err := NewProcess(ProcessOptions{
		ProjectID:   opts.ProjectID,
		Cmd:         cmd,
		Rows:        opts.Rows,
		Cols:        opts.Cols,
		SandboxTmp:  sandboxTmp,
		BackendName: be.Name(),
	})
	if err != nil {
		unstart()
		_ = os.Remove(sandboxTmp)
		m.mu.Unlock()
		return nil, fmt.Errorf("failed to start agent process: %w", err)
	}

	startedAt := time.Now().UTC()
	// Rising edge: when the chain-restart path forwards a non-zero
	// RunStartedAt the new session inherits the original run anchor; on a
	// fresh run (or any non-chain entry) we stamp it now so the run-complete
	// window covers exactly this autonomous run.
	runStartedAt := opts.RunStartedAt
	if runStartedAt.IsZero() {
		runStartedAt = startedAt
	}

	ra := &RunningAgent{
		SessionID:       opts.SessionID,
		Slot:            slot,
		ProjectID:       opts.ProjectID,
		ProjectName:     opts.ProjectName,
		ProjectPath:     opts.ProjectPath,
		ProjectColor:    opts.ProjectColor,
		Mode:            opts.Mode,
		WildfirePhase:   opts.WildfirePhase,
		TaskNumber:      opts.TaskNumber,
		TaskTitle:       opts.TaskTitle,
		SessionName:     sessionName,
		ResumeSessionID: resumeID,
		ConversationID:  conversationID,
		WorktreePath:    worktreePath,
		BackendName:     be.Name(),
		StartedAt:       startedAt,
		RunStartedAt:    runStartedAt,
		Process:         proc,
		Sandbox:         sandbox,
		startOpts:       opts,
		pid:             cmd.Process.Pid,
		procStart:       processStart(cmd.Process.Pid),
		resumes:         opts.Resumes,
	}
	if isTaskScoped && taskModel != nil {
		guard := *taskModel
		ra.taskGuard = &guard
	}

	started = true
	proc.OnStateChange(func() { m.notifyState(opts.ProjectID) })
	m.agents[key] = ra
	delete(m.inTransit, key)
	m.persistStateLocked()

	config.ProjectLogf(opts.ProjectID, "[agent] started (%s mode)", opts.Mode)

	if project != nil && opts.Mode != ModeChat && opts.Mode != ModeSession {
		checks := project.ProjectChecks
		// Another agent of this run may have changed them already; go by what
		// they were when it started, unless the user set the current ones.
		for _, other := range m.agents {
			if other != ra && other.ProjectID == opts.ProjectID && other.checksGuard != nil && !config.ChecksApproved(opts.ProjectID, checks) {
				checks = *other.checksGuard
				break
			}
		}
		ra.checksGuard = &checks
	}

	if reports {
		go func() {
			defer removeEventsFile(eventsFile)
			followState(proc, reporter, eventsFile, workDir, sessionName)
		}()
		if unattended(opts.Mode) {
			go m.watchStall(key, proc)
		}
	}

	// Monitor process in background
	m.monitors.Add(1)
	go func() {
		defer m.monitors.Done()
		m.monitorProcess(key, proc)
	}()
	if automated(opts.Mode) {
		go m.watchRateLimit(key, proc)
	}

	// Poll task status as a safety net for missed watcher events
	if opts.TaskNumber > 0 {
		go m.pollTaskStatus(opts.ProjectID, opts.ProjectPath, opts.TaskNumber, proc)
	}

	// Poll signal file as a safety net for wildfire generate/refine phases
	if opts.Mode == ModeWildfire &&
		(opts.WildfirePhase == WildfirePhaseGenerate || opts.WildfirePhase == WildfirePhaseRefine) {
		go m.pollSignalFile(key, opts.ProjectPath, opts.WildfirePhase, proc)
	}

	m.mu.Unlock()
	return ra, nil
}

// monitorProcess waits for an agent process to exit and cleans up.
// In start-all and wildfire modes, it chains to the next task instead of just cleaning up.
func (m *Manager) monitorProcess(key string, proc *Process) {
	<-proc.Done()

	m.mu.Lock()
	ag, ok := m.agents[key]
	if !ok || ag.Process != proc {
		m.mu.Unlock()
		return
	}
	// key addresses the slot in the manager's maps; projectID is what
	// logging, notifications and the scheduler callbacks use. They are the
	// same string for the primary agent.
	projectID := ag.ProjectID
	sessionID := ag.SessionID

	config.ProjectLogf(projectID, "[agent] exited (mode: %s)", ag.Mode)

	// Persist scrollback to log file
	m.writeSessionLog(ag, proc)

	// Session over and transcript exported — remove the per-session agent
	// home scratch dir under ~/.watchfire/<agent>-home/ (#47).
	cleanupSessionHome(ag.ProjectID, ag.BackendName, ag.SessionName)

	if ag.checksGuard != nil {
		m.mu.Unlock() // may wait for the project lock, which a push can hold
		if RestoreChecks(ag.ProjectPath, *ag.checksGuard) {
			config.ProjectLogf(projectID, "[verify] The agent changed the project's checks — restored. Change them in Settings or with `watchfire checks`")
		}
		m.mu.Lock()
		if curr, ok := m.agents[key]; !ok || curr.Process != proc {
			m.mu.Unlock()
			return
		}
	}

	// Run post-task cleanup (merge + worktree removal) for any mode with a task.
	// v5.0 — onTaskDoneFn now returns a structured TaskDoneResult so
	// monitorProcess can distinguish a clean merge from a silent-halting
	// merge failure. TaskDoneMergeFailed still halts the chain (the user
	// must clean up `main` manually) but additionally fires a TASK_FAILED
	// notification through emitTaskDoneFailure — without that the dashboard
	// would have no signal that the run-all queue stopped.
	taskDoneResult := TaskDoneResult{Outcome: TaskDoneOK}
	if ag.TaskNumber > 0 && m.onTaskDoneFn != nil {
		config.ProjectLogf(projectID, "[chain] Running onTaskDoneFn for task #%04d (mode=%s)", ag.TaskNumber, ag.Mode)
		taskDoneFn := m.onTaskDoneFn
		taskNum := ag.TaskNumber
		projPath := ag.ProjectPath
		wtPath := ag.WorktreePath
		guard := ag.taskGuard
		sessionEnded := ag.Mode == ModeSession && !ag.userStopped && proc.ExitErr() == nil
		m.mu.Unlock()
		if RestoreTaskBookkeeping(projPath, guard) {
			config.ProjectLogf(projectID, "[agent] Task #%04d: restored bookkeeping fields the agent removed from the task file", taskNum)
		}
		if sessionEnded {
			closeEndedSession(projPath, taskNum)
		}
		taskDoneResult = taskDoneFn(projPath, taskNum, wtPath)
		config.ProjectLogf(projectID, "[chain] onTaskDoneFn returned outcome=%v reason=%q for task #%04d", taskDoneResult.Outcome, taskDoneResult.Reason, taskNum)
		// The hook also runs, and reports OK, for an agent that ended with
		// its task still open; there is nothing finished about that one.
		// Nor is one whose verification the shutdown cut short.
		done := taskIsDone(projPath, taskNum) && taskDoneResult.Outcome != TaskDoneInterrupted
		m.mu.Lock()
		// Re-check agent is still ours after releasing lock
		if curr, ok := m.agents[key]; !ok || curr.Process != proc {
			config.ProjectLogf(projectID, "[chain] Agent replaced or removed during onTaskDoneFn — aborting chain")
			m.mu.Unlock()
			return
		}
		ag.taskFinished = done
		if m.shuttingDown && done {
			if taskDoneResult.Outcome != TaskDoneMergeFailed {
				m.finishedAtShutdown[key] = true
			} else {
				m.haltedAtShutdown[key] = true
			}
		}
	}

	// Surface a merge-failure as a TASK_FAILED-shaped notification so the
	// run-all halt is never silent. The v4.0 Beacon dashboard "needs
	// attention" chip already reacts to TASK_FAILED notifications fanned
	// out via the Pulse bus; adding the chip's task-state coupling
	// (mergeFailureReason as an additional flag in hasFailedTask) is the
	// indirect-coupling story documented in lib/dashboard-filters.ts.
	if taskDoneResult.Outcome == TaskDoneMergeFailed {
		emitTaskDoneFailure(m.notifyBus, ag.ProjectID, ag.ProjectPath, ag.ProjectName, ag.TaskNumber, taskDoneResult.Reason)
	}

	// v12 — the work did not pass verification: the same slot goes back to it.
	if taskDoneResult.Outcome == TaskDoneFix && !ag.userStopped {
		opts := ag.startOpts
		opts.RunStartedAt = ag.RunStartedAt
		opts.Sandbox = ag.Sandbox
		opts.Rows, opts.Cols = proc.TerminalSize()
		info := journalEntryLocked(ag)
		proc.Cleanup()
		delete(m.agents, key)
		m.startFixLocked(key, opts, info)
		return
	}

	// Before chaining, check if there's an active issue (auth error, rate limit)
	// — unless it was stopped precisely to start again after a limit reset.
	hasIssue := proc.GetIssue() != nil && !ag.rateResume
	taskDoneOK := taskDoneResult.ShouldContinueChain()

	config.ProjectLogf(projectID, "[chain] Decision: taskDoneOK=%v userStopped=%v hasIssue=%v mode=%s nextTaskFn=%v",
		taskDoneOK, ag.userStopped, hasIssue, ag.Mode, m.nextTaskFn != nil)

	if hasIssue {
		config.ProjectLogf(projectID, "[chain] Chaining blocked: active issue detected (type=%s) — stopping automatic mode", proc.GetIssue().Type)
	}

	if taskDoneOK && !ag.userStopped && !hasIssue && (ag.Mode == ModeStartAll || ag.Mode == ModeWildfire) && m.nextTaskFn != nil {
		agentMode := ag.Mode
		agentPhase := ag.WildfirePhase
		rateResume := ag.rateResume
		if rateResume {
			// The phase was cut short: the scheduler must not read an
			// interrupted Generate as "nothing left to generate".
			agentPhase = WildfirePhaseNone
		}
		projectPath := ag.ProjectPath
		projectName := ag.ProjectName
		projectColor := ag.ProjectColor
		prevTaskNumber := ag.TaskNumber
		runSandbox := ag.Sandbox
		runStartedAt := ag.RunStartedAt
		bus := m.notifyBus
		rows, cols := proc.TerminalSize()

		// Clean up old process resources before chaining
		proc.Cleanup()

		// Remove current agent before starting next (avoids "already running" guard).
		// Mark the chain transition so a concurrent chat auto-start (clients react
		// to the transient isRunning=false) is refused instead of racing the next
		// StartAgent — see refuseChatStart. Cleared before each internal StartAgent
		// below (its own chat gate must not fire on our behalf) and, as a safety
		// net, when this goroutine returns.
		// The journal keeps the run while it is between two agents.
		m.inTransit[key] = journalEntryLocked(ag)
		delete(m.agents, key)
		m.chaining[key] = true
		m.chainProject[key] = projectID
		m.persistStateLocked()
		m.mu.Unlock()
		defer m.setChaining(key, false)

		// v11 — with several run-all lanes per project, "pick the next
		// ready task and start it" must be atomic across lanes or two of
		// them would pick the same task.
		lane := m.laneLock(projectID)
		lane.Lock()
		defer lane.Unlock()

		// runEnded emits RUN_COMPLETE once the last lane of the run is done.
		runEnded := func() {
			m.mu.Lock()
			delete(m.chaining, key)
			delete(m.chainProject, key)
			delete(m.inTransit, key)
			m.writeJournalLocked()
			others := m.otherLanesActiveLocked(projectID, key)
			m.mu.Unlock()
			if !others {
				emitRunComplete(bus, projectID, projectName, projectPath, agentMode, runStartedAt)
			}
		}

		nextOpts, err := m.nextTaskFn(projectID, projectPath, agentMode, agentPhase, rows, cols)
		if err != nil {
			config.ProjectLogf(projectID, "[chain] %s: error finding next task: %v", agentMode, err)
			runEnded()
			return
		}
		if nextOpts != nil {
			// Restart protection: if the same task is returned again, track consecutive restarts.
			// After maxTaskRestarts, stop chaining and transition to chat mode.
			switch {
			case nextOpts.TaskNumber == prevTaskNumber && rateResume:
				config.ProjectLogf(projectID, "[chain] Task #%04d continues after a usage limit", prevTaskNumber)
			case nextOpts.TaskNumber == prevTaskNumber && prevTaskNumber > 0:
				m.mu.Lock()
				m.taskRestarts[key]++
				count := m.taskRestarts[key]
				m.mu.Unlock()

				if count >= maxTaskRestarts {
					config.ProjectLogf(projectID, "[chain] Restart limit reached: task #%04d restarted %d times without completing — switching to chat mode", prevTaskNumber, count)
					m.mu.Lock()
					delete(m.taskRestarts, key)
					m.mu.Unlock()

					// Run ended (we're transitioning to chat mode); emit
					// RUN_COMPLETE for the autonomous portion that just stopped
					// before kicking off the chat session.
					runEnded()
					if sessionID != "" {
						// An additional lane just ends; only the primary
						// slot falls back to chat.
						return
					}

					chatOpts := StartOptions{
						ProjectID:    projectID,
						ProjectName:  projectName,
						ProjectPath:  projectPath,
						ProjectColor: projectColor,
						Mode:         ModeChat,
						Rows:         rows,
						Cols:         cols,
						Sandbox:      runSandbox,
					}
					m.setChaining(key, false)
					if _, err := m.StartAgent(chatOpts); err != nil {
						config.ProjectLogf(projectID, "[chain] Failed to start chat mode after restart limit: %v", err)
					}
					return
				}
				config.ProjectLogf(projectID, "[chain] Task #%04d restart %d/%d", prevTaskNumber, count, maxTaskRestarts)
			default:
				// Different task — reset counter (successful progression)
				m.mu.Lock()
				m.taskRestarts[key] = 0
				delete(m.rateWaits, key)
				m.mu.Unlock()
			}
			// The next agent stays in this lane's slot and keeps the run's
			// sandbox unless the scheduler chose one explicitly.
			nextOpts.SessionID = sessionID
			if nextOpts.Sandbox == "" {
				nextOpts.Sandbox = runSandbox
			}

			// Forward the run-window anchor so the next chained agent
			// keeps the same RunStartedAt as the first one in this run.
			nextOpts.RunStartedAt = runStartedAt
			config.ProjectLogf(projectID, "[chain] %s: starting next — mode=%s phase=%s task=#%04d", agentMode, nextOpts.Mode, nextOpts.WildfirePhase, nextOpts.TaskNumber)
			// Clear the chaining mark just before handing off: nextOpts may
			// itself be a chat session (wildfire completion), which the chat
			// gate would otherwise refuse. A chat auto-start racing into the
			// re-opened sliver either loses to this StartAgent's registration
			// (then the gate refuses it) or wins and is deliberately replaced
			// by it — the run survives both orders.
			m.setChaining(key, false)
			if _, err := m.StartAgent(*nextOpts); errors.Is(err, ErrShuttingDown) {
				return // the journal has the run; the next daemon resumes it
			} else if err != nil {
				config.ProjectLogf(projectID, "[chain] %s: failed to start next (task #%04d): %v", agentMode, nextOpts.TaskNumber, err)
				// Surface the halt instead of dropping silently to idle. A
				// launch failure here previously left the chain dead with a
				// task stamped "started" and no agent behind it; emit a
				// TASK_FAILED-shaped notification when a task was involved so
				// the dashboard/notifications reflect the stalled run.
				if nextOpts.TaskNumber > 0 {
					emitTaskDoneFailure(bus, projectID, projectPath, projectName, nextOpts.TaskNumber, fmt.Sprintf("failed to start agent: %v", err))
				}
				runEnded()
			}
			return
		}

		config.ProjectLogf(projectID, "[chain] %s: no more tasks", agentMode)
		runEnded()
		return
	}

	// Non-chaining mode: just clean up
	mode := ag.Mode
	projectName := ag.ProjectName
	projectPath := ag.ProjectPath
	runStartedAt := ag.RunStartedAt
	bus := m.notifyBus

	proc.Cleanup()
	// v12 — a single-task run cut short by a usage limit starts again. If the
	// task was marked done in the same moment, it simply ends.
	if ag.rateResume && !ag.userStopped && mode == ModeTask && !taskIsDone(projectPath, ag.TaskNumber) {
		opts := ag.startOpts
		opts.RunStartedAt = runStartedAt
		m.inTransit[key] = journalEntryLocked(ag)
		delete(m.agents, key)
		m.persistStateLocked()
		m.mu.Unlock()
		if _, err := m.StartAgent(opts); err != nil && !errors.Is(err, ErrShuttingDown) {
			config.ProjectLogf(projectID, "[agent] Could not restart task #%04d after a usage limit: %v", opts.TaskNumber, err)
			m.mu.Lock()
			delete(m.inTransit, key)
			m.writeJournalLocked()
			m.mu.Unlock()
			emitTaskDoneFailure(bus, projectID, projectPath, projectName, opts.TaskNumber, fmt.Sprintf("failed to restart agent: %v", err))
		}
		return
	}
	delete(m.agents, key)
	delete(m.taskRestarts, key)
	delete(m.rateWaits, key)
	others := m.otherLanesActiveLocked(projectID, key)
	m.persistStateLocked()
	m.mu.Unlock()

	// A single-task run (or any task-scoped run that exited without chaining)
	// is also a falling edge of an autonomous run — emit RUN_COMPLETE if the
	// window had any completions or failures. With parallel run-all lanes
	// (v11) only the last lane to stop reports the run.
	if mode == ModeStartAll && others {
		return
	}
	emitRunComplete(bus, projectID, projectName, projectPath, mode, runStartedAt)
}

func taskIsDone(projectPath string, taskNumber int) bool {
	t, err := config.LoadTask(projectPath, taskNumber)
	return err == nil && t != nil && t.Status == models.TaskStatusDone
}

// pollTaskStatus periodically checks whether a task has been marked done.
// This is a safety net for cases where the file watcher misses an event
// (e.g., tasks directory not watched yet, kqueue buffer overflow).
func (m *Manager) pollTaskStatus(projectID, projectPath string, taskNumber int, proc *Process) {
	ticker := time.NewTicker(pollTaskStatusInterval)
	defer ticker.Stop()
	for {
		select {
		case <-proc.Done():
			return
		case <-ticker.C:
			t, err := config.LoadTask(projectPath, taskNumber)
			if err != nil || t == nil {
				continue
			}
			if t.Status == models.TaskStatusDone {
				config.ProjectLogf(projectID, "[poll] Task #%04d done — stopping agent", taskNumber)
				_ = m.StopAgentForTask(projectID, taskNumber)
				return
			}
		}
	}
}

// pollSignalFile periodically checks for a wildfire phase signal file.
// This is a safety net for cases where the file watcher misses the event.
func (m *Manager) pollSignalFile(projectID, projectPath string, phase WildfirePhase, proc *Process) {
	var signalFile string
	switch phase {
	case WildfirePhaseGenerate:
		signalFile = "generate_done.yaml"
	case WildfirePhaseRefine:
		signalFile = "refine_done.yaml"
	default:
		return
	}

	signalPath := filepath.Join(config.ProjectDir(projectPath), signalFile)
	ticker := time.NewTicker(pollSignalFileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-proc.Done():
			return
		case <-ticker.C:
			if _, err := os.Stat(signalPath); err == nil {
				config.ProjectLogf(projectID, "[poll] Signal file %s found — stopping agent", signalFile)
				// Remove signal file before stopping
				_ = os.Remove(signalPath)
				_ = m.StopAgent(projectID)
				return
			}
		}
	}
}

// StopAgent stops a running agent for the given project.
func (m *Manager) StopAgent(projectID string) error {
	m.mu.Lock()
	agent, ok := m.agents[projectID]
	m.mu.Unlock()

	if !ok {
		return fmt.Errorf("no agent running for project: %s", projectID)
	}

	// Stop is blocking — do it outside lock. monitorProcess will clean up the map.
	agent.Process.Stop()
	return nil
}

// StopAgentByUser stops a running agent and marks it as user-stopped so that
// wildfire/start-all mode will NOT chain to the next task.
func (m *Manager) StopAgentByUser(projectID string) error {
	m.mu.Lock()
	ag, ok := m.agents[projectID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("no agent running for project: %s", projectID)
	}
	ag.userStopped = true
	m.mu.Unlock()

	ag.Process.Stop()
	m.stopChecksOf(ag.Key(), ag)
	return nil
}

// stopChecksOf stops the checks that follow an agent the user stopped. They
// may only be about to start, so it stays on it until the slot is released.
func (m *Manager) stopChecksOf(key string, ag *RunningAgent) {
	if ag.TaskNumber <= 0 || !taskNeedsVerification(ag.ProjectPath, ag.TaskNumber) {
		return
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		m.mu.RLock()
		held := m.agents[key] == ag
		m.mu.RUnlock()
		if !held {
			return
		}
		StopVerification(ag.ProjectPath, ag.TaskNumber)
	}
}

// StopRunByUser stops the project's primary agent and every additional
// run-all lane, marking each user-stopped so nothing chains. It is what a
// plain "stop" (no session named) means: with parallel run-all the lanes
// were started by one command and stop with one command. Sessions started
// by hand are left alone. Returns an error only when nothing was running.
func (m *Manager) StopRunByUser(projectID string) error {
	m.mu.Lock()
	var procs []*RunningAgent
	for k, a := range m.agents {
		if a.ProjectID != projectID {
			continue
		}
		if k == projectID || (a.SessionID != "" && a.Mode == ModeStartAll) {
			a.userStopped = true
			procs = append(procs, a)
		}
	}
	m.mu.Unlock()

	if len(procs) == 0 {
		return fmt.Errorf("no agent running for project: %s", projectID)
	}
	var wg sync.WaitGroup
	for _, p := range procs {
		wg.Add(1)
		go func(a *RunningAgent) {
			defer wg.Done()
			a.Process.Stop()
			m.stopChecksOf(a.Key(), a)
		}(p)
	}
	wg.Wait()
	return nil
}

// StopProjectByUser stops every agent of a project — primary agent, run-all
// lanes and hand-started sessions — marking each user-stopped. It is the
// blunt control behind the system tray's "stop", which has no way to name
// one session.
func (m *Manager) StopProjectByUser(projectID string) error {
	m.mu.Lock()
	var procs []*RunningAgent
	for _, a := range m.agents {
		if a.ProjectID == projectID {
			a.userStopped = true
			procs = append(procs, a)
		}
	}
	m.mu.Unlock()
	if len(procs) == 0 {
		return fmt.Errorf("no agent running for project: %s", projectID)
	}
	var wg sync.WaitGroup
	for _, p := range procs {
		wg.Add(1)
		go func(a *RunningAgent) {
			defer wg.Done()
			a.Process.Stop()
			m.stopChecksOf(a.Key(), a)
		}(p)
	}
	wg.Wait()
	return nil
}

// StopAgentForTask atomically checks that the agent for projectID is working on
// the given taskNumber before stopping it. This prevents a race where the agent
// has already chained to a different task between the caller's check and the stop.
func (m *Manager) StopAgentForTask(projectID string, taskNumber int) error {
	m.mu.Lock()
	ag, ok := m.agents[projectID]
	if !ok || ag.TaskNumber != taskNumber {
		// v11 — the task may be running in an additional session of the
		// project rather than in the primary slot.
		var found *RunningAgent
		for _, a := range m.agents {
			if a.ProjectID == projectID && a.TaskNumber == taskNumber && taskNumber > 0 {
				found = a
				break
			}
		}
		if found == nil {
			m.mu.Unlock()
			if !ok {
				return fmt.Errorf("no agent running for project: %s", projectID)
			}
			return fmt.Errorf("agent working on task #%04d, not #%04d", ag.TaskNumber, taskNumber)
		}
		ag = found
	}
	proc := ag.Process
	m.mu.Unlock()

	proc.Stop()
	return nil
}

// GetAgent returns a running agent by project ID.
func (m *Manager) GetAgent(projectID string) (*RunningAgent, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	agent, ok := m.agents[projectID]
	return agent, ok
}

// ListAgents returns all running agents.
func (m *Manager) ListAgents() []*RunningAgent {
	m.mu.RLock()
	defer m.mu.RUnlock()

	agents := make([]*RunningAgent, 0, len(m.agents))
	for _, a := range m.agents {
		agents = append(agents, a)
	}
	return agents
}

// ActiveCount returns the number of running agents.
func (m *Manager) ActiveCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return len(m.agents)
}

// writeSessionLog persists the agent's scrollback buffer to a log file.
// Called from monitorProcess while holding m.mu.
func (m *Manager) writeSessionLog(ag *RunningAgent, proc *Process) {
	scrollback := proc.GetFullScrollback()
	if len(scrollback) == 0 {
		return
	}

	// Strip ANSI escape sequences for clean text logs
	cleaned := make([]string, 0, len(scrollback))
	for _, line := range scrollback {
		stripped := stripAnsi(line)
		if stripped != "" {
			cleaned = append(cleaned, stripped)
		}
	}
	if len(cleaned) == 0 {
		return
	}
	scrollback = cleaned

	status := "completed"
	if proc.ExitErr() != nil {
		status = "interrupted"
	}

	backendName := ag.BackendName
	if backendName == "" {
		backendName = backend.ClaudeBackendName
	}
	entry, err := config.WriteConversationLog(
		ag.ProjectID,
		ag.ConversationID,
		ag.TaskNumber,
		0, // session number — could track this per-task but 0 is fine for now
		backendName,
		string(ag.Mode),
		status,
		proc.StartedAt(),
		scrollback,
	)
	if err != nil {
		config.ProjectLogf(ag.ProjectID, "[session-log] Failed to write session log: %v", err)
		return
	}
	config.ProjectLogf(ag.ProjectID, "[session-log] written: %s", entry.LogID)
	// A finished session changes the sessions-run and tokens-spent rollups.
	// Deferred so the transcript copy below lands before the next recompute.
	defer insights.InvalidateProjectCache(ag.ProjectID)

	// Try to find and copy the agent's JSONL transcript
	workDir := ag.WorktreePath
	if workDir == "" {
		workDir = ag.ProjectPath
	}
	if ag.SessionName != "" && workDir != "" {
		be, ok := backend.Get(backendName)
		if !ok {
			config.ProjectLogf(ag.ProjectID, "[session-log] backend %q not registered — skipping transcript lookup", backendName)
			return
		}
		transcriptPath, findErr := be.LocateTranscript(workDir, proc.StartedAt(), ag.SessionName)
		// A resumed session appends to the transcript of the session it
		// continues, which is titled after that one — look it up by ID.
		if r, canResume := be.(backend.Resumer); canResume && ag.ResumeSessionID != "" {
			if p, pathErr := r.SessionTranscriptPath(workDir, ag.ResumeSessionID); pathErr == nil {
				// Only when this run wrote to it. The file always exists
				// (it is restored before a resume); an agent that writes
				// a resumed run to a new file leaves it untouched, and the
				// name lookup above has then found the right one.
				if info, statErr := os.Stat(p); statErr == nil && !info.ModTime().Before(proc.StartedAt()) {
					transcriptPath, findErr = p, nil
				}
			}
		}
		// The agent's own word beats both lookups: it renames sessions, and
		// a name can be shared.
		if p := proc.TranscriptPath(); p != "" {
			transcriptPath, findErr = p, nil
		}
		if findErr != nil {
			config.ProjectLogf(ag.ProjectID, "[session-log] No transcript found for session %q: %v", ag.SessionName, findErr)
		} else {
			if copyErr := config.CopyTranscript(ag.ProjectID, entry.LogID, transcriptPath); copyErr != nil {
				config.ProjectLogf(ag.ProjectID, "[session-log] Failed to copy transcript for session %q: %v", ag.SessionName, copyErr)
			} else {
				config.ProjectLogf(ag.ProjectID, "[session-log] Transcript copied: %s.jsonl", entry.LogID)
				// Record the session's token usage next to its log, so the
				// session history and the insights rollup read one small file.
				// Only this run's responses: a resumed session's transcript
				// also holds the runs before it.
				if usage, usageErr := metrics.TranscriptUsageSince(transcriptPath, proc.StartedAt()); usageErr == nil {
					_ = config.WriteLogUsage(ag.ProjectID, entry.LogID, usage)
				}
			}
		}
	}
}

// persistStateLocked writes the current agent state to ~/.watchfire/agents.yaml.
// Must be called while holding m.mu.
func (m *Manager) persistStateLocked() {
	m.writeJournalLocked()

	// Notify tray/listeners of state change in a goroutine.
	// Must use goroutine because onChangeFn calls ListAgents() which needs m.mu.RLock(),
	// and persistStateLocked is called while m.mu is write-locked.
	if m.onChangeFn != nil {
		go m.onChangeFn()
	}
	if m.onStateChangeFn != nil {
		go m.onStateChangeFn("")
	}
}

// resolveBackend picks the agent backend for a session using the chain:
//  1. taskAgent (per-task override from the task YAML) if non-empty.
//  2. project.DefaultAgent (from .watchfire/project.yaml) if non-empty.
//  3. Global settings.Defaults.DefaultAgent (from ~/.watchfire/settings.yaml)
//     if non-empty and not the "ask per project" sentinel (empty string).
//  4. Fallback to the Claude backend for backwards compatibility.
//
// An unknown agent name returns ErrUnknownBackend rather than silently
// falling back, so misconfiguration surfaces to the caller instead of
// spawning a different agent than the user intended.
func resolveBackend(taskAgent string, project *models.Project, settings *models.Settings) (backend.Backend, error) {
	name := strings.TrimSpace(taskAgent)
	if name == "" && project != nil {
		name = strings.TrimSpace(project.DefaultAgent)
	}
	if name == "" && settings != nil {
		name = strings.TrimSpace(settings.Defaults.DefaultAgent)
	}
	if name == "" {
		name = backend.ClaudeBackendName
	}

	be, ok := backend.Get(name)
	if !ok {
		return nil, fmt.Errorf("%w: %q", backend.ErrUnknownBackend, name)
	}
	return be, nil
}

// installSystemPrompt delivers the composed system prompt to the backend.
// Some backends (Codex) need the session name to key the per-session config
// directory; if the backend exposes InstallSystemPromptForSession we prefer
// that path over the workDir-derived fallback.
func installSystemPrompt(be backend.Backend, workDir, sessionName, composedPrompt string) error {
	if ext, ok := be.(interface {
		InstallSystemPromptForSession(sessionName, composedPrompt string) error
	}); ok {
		return ext.InstallSystemPromptForSession(sessionName, composedPrompt)
	}
	return be.InstallSystemPrompt(workDir, composedPrompt)
}

// mergeBackendEnv folds backend-contributed env vars into the sandbox-computed
// env. A backend's BuildCommand typically returns os.Environ() plus a few
// additions (e.g. CODEX_HOME); we only adopt the additions so sandbox changes
// to TERM/COLORTERM and StripEnv deletions are preserved.
func mergeBackendEnv(sandboxEnv, backendEnv []string) []string {
	if len(backendEnv) == 0 {
		return sandboxEnv
	}
	parent := os.Environ()
	parentSet := make(map[string]string, len(parent))
	for _, e := range parent {
		if i := strings.IndexByte(e, '='); i >= 0 {
			parentSet[e[:i]] = e[i+1:]
		}
	}
	sandboxKeys := make(map[string]int, len(sandboxEnv))
	for i, e := range sandboxEnv {
		if j := strings.IndexByte(e, '='); j >= 0 {
			sandboxKeys[e[:j]] = i
		}
	}
	out := sandboxEnv
	for _, e := range backendEnv {
		j := strings.IndexByte(e, '=')
		if j < 0 {
			continue
		}
		key, val := e[:j], e[j+1:]
		if pv, inParent := parentSet[key]; inParent && pv == val {
			// Unchanged from parent env — sandbox env already has it (or
			// deliberately stripped it); don't re-add.
			continue
		}
		if idx, exists := sandboxKeys[key]; exists {
			out[idx] = e
		} else {
			out = append(out, e)
		}
	}
	return out
}

// buildSessionName constructs a structured --name value for agent sessions.
// Format: {project}:{mode}[:{task}]
func buildSessionName(projectName string, mode Mode, phase WildfirePhase, taskNum int, taskTitle string) string {
	slug := slugify(projectName, 30)

	var modePart string
	switch mode {
	case ModeChat:
		modePart = "chat"
	case ModeTask:
		modePart = "task"
	case ModeStartAll:
		modePart = "start-all"
	case ModeSession:
		modePart = "session"
	case ModeWildfire:
		modePart = "wildfire-" + strings.ToLower(string(phase))
	case ModeGenerateDefinition:
		modePart = "gen-definition"
	case ModeGenerateTasks:
		modePart = "gen-tasks"
	default:
		modePart = "agent"
	}

	name := slug + ":" + modePart

	if taskNum > 0 && taskTitle != "" {
		taskSlug := fmt.Sprintf("#%04d-%s", taskNum, slugify(taskTitle, 30))
		name += ":" + taskSlug
	}

	if len(name) > 80 {
		name = name[:80]
		name = strings.TrimRight(name, "-:")
	}

	return name
}

// slugify converts a string to a URL-friendly slug.
func slugify(s string, maxLen int) string {
	s = strings.ToLower(s)
	s = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		if r == ' ' || r == '_' {
			return '-'
		}
		return -1
	}, s)
	if len(s) > maxLen {
		s = s[:maxLen]
	}
	return strings.TrimRight(s, "-")
}
