import { useState, useEffect, useRef } from 'react'
import { ListTodo, FileText, Trash2, Settings, GitBranch, Globe, Circle, KeyRound, Sparkles, MessagesSquare, FolderGit2 } from 'lucide-react'
import { useAppStore } from '../../stores/app-store'
import { useProjectsStore } from '../../stores/projects-store'
import { useTasksStore } from '../../stores/tasks-store'
import { useGitStore } from '../../stores/git-store'
import { StatusDot } from '../../components/StatusDot'
import { isAgentWorking } from '../../lib/agent-utils'
import { AgentBadge } from '../../components/AgentBadge'
import { cn } from '../../lib/utils'
import { TasksTab } from './TasksTab/TasksTab'
import { DefinitionTab } from './DefinitionTab'
import { SecretsTab } from './SecretsTab'
import { TrashTab } from './TrashTab'
import { SettingsTab } from './SettingsTab'
import { InsightsTab } from './InsightsTab'
import { SessionsTab } from './SessionsTab/SessionsTab'
import { WorktreesTab } from './WorktreesTab'
import { BottomPanel } from './BottomPanel/BottomPanel'
import { useTerminalStore } from '../../stores/terminal-store'
import { useIntegrationsStore } from '../../stores/integrations-store'
import { OpenInIDEButton } from './OpenInIDEButton'
import { ExportPill } from '../../components/ExportPill'
import { RunStatusLine } from './RunStatusLine'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { FollowUpModal } from '../../components/sessions/FollowUpModal'
import { sessionsTabBadge } from '../../lib/sessions'

// v11 — everything inside a project is one row of tabs. Sessions (the
// agents at work, and their terminal) comes first and is where a project
// opens; the rest are the project's reference surfaces.
type ProjectTab =
  | 'sessions'
  | 'tasks'
  | 'definition'
  | 'insights'
  | 'worktrees'
  | 'secrets'
  | 'trash'
  | 'settings'

// v11 — the last focus request whose session routing was applied. Module
// scope so a ProjectView remount (navigating away and back) does not replay
// a stale attach.
let lastSessionFocusId = 0

// The working set keeps full icon+label weight; Secrets/Trash/Settings are
// admin surfaces grouped as an icon-only utility cluster at the strip's end
// (v10 Torch, task 0148). Every surface stays one click away.
const PRIMARY_TABS: { key: ProjectTab; icon: typeof ListTodo; label: string }[] = [
  { key: 'sessions', icon: MessagesSquare, label: 'Sessions' },
  { key: 'tasks', icon: ListTodo, label: 'Tasks' },
  { key: 'definition', icon: FileText, label: 'Definition' },
  { key: 'insights', icon: Sparkles, label: 'Insights' },
  { key: 'worktrees', icon: FolderGit2, label: 'Worktrees' }
]

const UTILITY_TABS: { key: ProjectTab; icon: typeof ListTodo; label: string }[] = [
  { key: 'secrets', icon: KeyRound, label: 'Secrets' },
  { key: 'trash', icon: Trash2, label: 'Trash' },
  { key: 'settings', icon: Settings, label: 'Settings' }
]

export function ProjectView() {
  const projectId = useAppStore((s) => s.selectedProjectId)
  const projects = useProjectsStore((s) => s.projects)
  const agentStatus = useProjectsStore((s) => s.agentStatuses[projectId || ''])
  const fetchAgentStatus = useProjectsStore((s) => s.fetchAgentStatus)
  const fetchTasks = useTasksStore((s) => s.fetchTasks)
  const gitInfo = useGitStore((s) => s.gitInfo[projectId || ''])
  const fetchGitInfo = useGitStore((s) => s.fetchGitInfo)
  // v7.0 Relay: surface an "Auto-PR" pill on the project header when
  // GitHubConfig.AutoPR applies to this project. Empty project_scopes
  // means "all projects", so the pill follows that convention.
  const integrationsConfig = useIntegrationsStore((s) => s.config)
  const fetchIntegrations = useIntegrationsStore((s) => s.fetch)
  useEffect(() => {
    if (integrationsConfig === null) {
      fetchIntegrations()
    }
  }, [integrationsConfig, fetchIntegrations])
  const autoPRApplies = (() => {
    const gh = integrationsConfig?.github
    if (!gh || !gh.enabled || !projectId) return false
    if ((gh.projectScopes ?? []).length === 0) return true
    return gh.projectScopes.includes(projectId)
  })()

  const [tab, setTab] = useState<ProjectTab>('sessions')

  // A project always opens on its sessions.
  useEffect(() => {
    setTab('sessions')
  }, [projectId])

  // Honour focus requests (tray, notifications, needs-attention, Cmd+,):
  // 'tasks' / 'task' land on the Tasks tab, 'settings' on project Settings,
  // 'main' on the sessions.
  const focusRequest = useAppStore((s) => s.focusRequest)
  useEffect(() => {
    if (!focusRequest || focusRequest.projectId !== projectId) return
    if (focusRequest.target === 'tasks' || focusRequest.target === 'task') {
      setTab('tasks')
    } else if (focusRequest.target === 'settings') {
      setTab('settings')
    } else if (focusRequest.target === 'main') {
      setTab('sessions')
    }
  }, [focusRequest, projectId])

  // v11 — sessions. Polled on the same 2 s cadence SessionTerminal polls the agent
  // status, from here because ProjectView is the one surface that is mounted
  // for the whole life of the project view (the Sessions tab comes and
  // goes). Never runs against a pre-v11 daemon.
  const sessionsSupported = useSessionsSupported()
  const fetchSessions = useSessionsStore((s) => s.fetchProject)
  const attachSession = useSessionsStore((s) => s.attach)
  const selectFinish = useSessionsStore((s) => s.selectFinish)
  const sessions = useSessionsStore((s) => s.byProject[projectId || ''])
  const sessionsBadge = sessionsSupported ? sessionsTabBadge(sessions) : { count: 0, attention: false }

  // Attaching to a session, or selecting waiting work to finish, can happen
  // from another tab (a task's Run or Finish…, the dashboard): bring the
  // Sessions tab forward so the result is visible. Both values stay at
  // their defaults against a pre-v11 daemon, so this never fires there.
  const attachedId = useSessionsStore((s) => s.attached[projectId || ''] ?? '')
  const finishTarget = useSessionsStore((s) => s.finishTarget[projectId || ''] ?? 0)
  const seenSelection = useRef({ projectId, attachedId, finishTarget })
  useEffect(() => {
    const prev = seenSelection.current
    seenSelection.current = { projectId, attachedId, finishTarget }
    if (prev.projectId !== projectId) return
    const attachedChanged = prev.attachedId !== attachedId && attachedId !== ''
    const targetChanged = prev.finishTarget !== finishTarget && finishTarget !== 0
    if (attachedChanged || targetChanged) setTab('sessions')
  }, [projectId, attachedId, finishTarget])

  // v11 — Follow up requested from the dashboard's Needs attention panel.
  const [followUpTask, setFollowUpTask] = useState(0)
  const followUpTitle = useTasksStore((s) =>
    followUpTask > 0
      ? s.tasks[projectId || '']?.find((t) => t.taskNumber === followUpTask)?.title
      : undefined
  )
  useEffect(() => {
    if (!projectId || !sessionsSupported) return
    void fetchSessions(projectId)
    const interval = setInterval(() => void fetchSessions(projectId), 2000)
    return () => clearInterval(interval)
  }, [projectId, sessionsSupported, fetchSessions])

  // v11 — dashboard Sessions click-through: attach the terminal to the
  // requested session, or select the waiting work so its finish bar shows.
  useEffect(() => {
    if (!focusRequest || focusRequest.projectId !== projectId || !projectId) return
    if (focusRequest.id <= lastSessionFocusId) return
    lastSessionFocusId = focusRequest.id
    if (focusRequest.followUpTask && focusRequest.followUpTask > 0) {
      // Needs-attention "Follow up": open the dialog for that task's PR.
      setFollowUpTask(focusRequest.followUpTask)
    } else if (focusRequest.sessionId) {
      attachSession(projectId, focusRequest.sessionId)
      setTab('sessions')
    } else if (focusRequest.finishTask && focusRequest.finishTask > 0) {
      attachSession(projectId, '')
      selectFinish(projectId, focusRequest.finishTask)
      setTab('sessions')
    }
  }, [focusRequest, projectId, attachSession, selectFinish])

  const openProjectSettings = () => setTab('settings')

  const project = projects.find((p) => p.projectId === projectId)
  const isAgentRunning = agentStatus?.isRunning

  useEffect(() => {
    if (projectId) fetchTasks(projectId, true)
  }, [projectId])

  // Poll tasks regularly (every 3s when agent running, every 5s otherwise)
  useEffect(() => {
    if (!projectId) return
    const interval = setInterval(() => fetchTasks(projectId), isAgentRunning ? 3000 : 5000)
    return () => clearInterval(interval)
  }, [projectId, isAgentRunning])

  // Poll agent status every 5s to detect external changes
  useEffect(() => {
    if (!projectId) return
    const interval = setInterval(() => fetchAgentStatus(projectId), 5000)
    return () => clearInterval(interval)
  }, [projectId])

  // Fetch git info on mount and poll every 10s
  useEffect(() => {
    if (!projectId) return
    fetchGitInfo(projectId)
    const interval = setInterval(() => fetchGitInfo(projectId), 10000)
    return () => clearInterval(interval)
  }, [projectId])

  // Cmd+` / Ctrl+` to toggle terminal panel.
  // Sessions persist across panel collapse — we only flip visibility, never destroy.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key === '`') {
        e.preventDefault()
        const state = useTerminalStore.getState()
        const projectSessions = state.sessions.filter((s) => s.projectId === projectId)
        if (projectSessions.length === 0 && project) {
          state.createSession(projectId!, project.path)
        } else if (state.panelOpen) {
          state.collapsePanel()
        } else {
          state.expandPanel()
        }
      }
    }
    window.addEventListener('keydown', handler)
    return () => window.removeEventListener('keydown', handler)
  }, [projectId, project])

  if (!project || !projectId) {
    return (
      <div className="flex-1 flex items-center justify-center text-[var(--wf-text-muted)]">
        Project not found
      </div>
    )
  }

  return (
    <div className="flex-1 flex flex-col overflow-hidden">
      {/* Project header */}
      <div className="px-6 py-3 border-b border-[var(--wf-border)] flex flex-col gap-2">
        {/* Row 1: Project name + status + panel toggle */}
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-3">
            <StatusDot color={project.color || '#e07040'} pulsing={isAgentWorking(agentStatus)} />
            <h2 className="font-heading text-base font-semibold">{project.name}</h2>
            {isAgentRunning && <AgentBadge status={agentStatus} />}
            {autoPRApplies && (
              <span
                title="GitHub auto-PR enabled — completed tasks open a PR instead of merging locally"
                className="text-xs px-2 py-0.5 rounded-full bg-fire-500/15 text-fire-500 border border-fire-500/30 font-medium"
              >
                Auto-PR
              </span>
            )}
          </div>
          <div className="flex items-center gap-2">
            <ExportPill scope={{ kind: 'project', projectId }} />
            <OpenInIDEButton projectPath={project.path} />
            <button
              onClick={openProjectSettings}
              title="Project settings (⌘,)"
              className="p-1.5 text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
            >
              <Settings size={18} />
            </button>
          </div>
        </div>

        {/* Row 2: Git info */}
        <div className="flex items-center gap-2 text-xs text-[var(--wf-text-muted)]">
          {gitInfo?.currentBranch && (
            <>
              <GitBranch size={12} />
              <span>{gitInfo.currentBranch}</span>
            </>
          )}
          {gitInfo?.remoteUrl && (
            <>
              <span className="opacity-40">·</span>
              <Globe size={12} />
              <span>{gitInfo.remoteUrl}</span>
            </>
          )}
          {gitInfo?.isDirty && (
            <>
              <span className="opacity-40">·</span>
              <Circle size={10} className="text-yellow-500 fill-yellow-500" />
              <span>{gitInfo.uncommittedCount} {gitInfo.uncommittedCount === 1 ? 'change' : 'changes'}</span>
            </>
          )}
          {(gitInfo?.ahead > 0 || gitInfo?.behind > 0) && (
            <>
              <span className="opacity-40">·</span>
              {gitInfo.ahead > 0 && <span>{gitInfo.ahead}↑</span>}
              {gitInfo.behind > 0 && <span>{gitInfo.behind}↓</span>}
            </>
          )}
        </div>

        {/* Row 3: live run state (wildfire phase / current task / stop) —
            only while a non-chat agent runs. Lived in the chat toolbar
            before, where it wrapped into a mess next to the mode buttons. */}
        <RunStatusLine projectId={projectId} />
      </div>

      {/* Content area: one row of tabs for everything inside the project */}
      <div className="flex-1 flex flex-col overflow-hidden">
        <div role="tablist" aria-label="Project" className="flex items-center gap-1 px-4 py-1 border-b border-[var(--wf-border)]">
          {PRIMARY_TABS.map((t) => {
            const Icon = t.icon
            const showBadge = t.key === 'sessions' && sessionsBadge.count > 0
            return (
              <button
                key={t.key}
                role="tab"
                aria-selected={tab === t.key}
                onClick={() => setTab(t.key)}
                className={cn(
                  'flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium rounded-[var(--wf-radius-md)] transition-colors',
                  tab === t.key
                    ? 'bg-[var(--wf-bg-elevated)] text-[var(--wf-text-primary)]'
                    : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-text-secondary)]'
                )}
              >
                <Icon size={14} />
                {t.label}
                {showBadge && (
                  <span
                    title={
                      sessionsBadge.attention
                        ? 'A session is waiting for you'
                        : 'Sessions running or waiting to be finished'
                    }
                    className={cn(
                      'min-w-[16px] px-1 rounded-full text-[10px] leading-4 text-center font-semibold',
                      sessionsBadge.attention
                        ? 'bg-[var(--wf-warning)] text-black'
                        : 'bg-fire-500/20 text-fire-400'
                    )}
                  >
                    {sessionsBadge.count}
                  </span>
                )}
              </button>
            )
          })}
          <div className="ml-auto flex items-center gap-0.5 pl-2 border-l border-[var(--wf-border)]">
            {UTILITY_TABS.map((t) => {
              const Icon = t.icon
              return (
                <button
                  key={t.key}
                  role="tab"
                  aria-selected={tab === t.key}
                  aria-label={t.label}
                  onClick={() => setTab(t.key)}
                  title={t.label}
                  className={cn(
                    'p-1.5 rounded-[var(--wf-radius-md)] transition-colors',
                    tab === t.key
                      ? 'bg-[var(--wf-bg-elevated)] text-[var(--wf-text-primary)]'
                      : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-text-secondary)]'
                  )}
                >
                  <Icon size={14} />
                </button>
              )
            })}
          </div>
        </div>

        {/* Tab content — one surface at a time, full width */}
        <div className="flex-1 flex flex-col overflow-hidden min-h-0">
          {tab === 'sessions' && <SessionsTab projectId={projectId} />}
          {tab === 'tasks' && <TasksTab projectId={projectId} />}
          {tab === 'definition' && <DefinitionTab projectId={projectId} project={project} />}
          {tab === 'insights' && <InsightsTab projectId={projectId} />}
          {tab === 'worktrees' && <WorktreesTab projectId={projectId} />}
          {tab === 'secrets' && <SecretsTab projectId={projectId} project={project} />}
          {tab === 'trash' && <TrashTab projectId={projectId} />}
          {tab === 'settings' && <SettingsTab projectId={projectId} project={project} />}
        </div>

        {sessionsSupported && followUpTask > 0 && (
          <FollowUpModal
            open
            onClose={() => setFollowUpTask(0)}
            projectId={projectId}
            taskNumber={followUpTask}
            title={followUpTitle}
          />
        )}

        {/* Bottom panel — integrated terminal */}
        <BottomPanel projectId={projectId} projectPath={project.path} />
      </div>
    </div>
  )
}
