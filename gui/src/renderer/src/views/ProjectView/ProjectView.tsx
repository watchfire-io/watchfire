import { useState, useEffect, useRef } from 'react'
import { Circle, GitBranch, Globe } from 'lucide-react'
import type { Task } from '../../generated/watchfire_pb'
import { useAppStore } from '../../stores/app-store'
import { useProjectsStore } from '../../stores/projects-store'
import { useTasksStore } from '../../stores/tasks-store'
import { useGitStore } from '../../stores/git-store'
import { StatusDot } from '../../components/StatusDot'
import { isAgentWorking } from '../../lib/agent-utils'
import { AgentBadge } from '../../components/AgentBadge'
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
import { RunStatusLine } from './RunStatusLine'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { sessionsTabBadge } from '../../lib/sessions'
import { InboxView } from '../Inbox/InboxView'
import { useInboxStore } from '../../stores/inbox-store'
import { CountBadge, Tabs } from '../../components/ui/Tabs'
import { PROJECT_TABS, pageForTarget, tabOf, type ProjectPage, type ProjectTab } from '../../lib/project-nav'
import { GetStarted } from './GetStarted'

const NO_TASKS: Task[] = []

// v11 — the last focus request whose session routing was applied. Module
// scope so a ProjectView remount (navigating away and back) does not replay
// a stale attach.
let lastSessionFocusId = 0
let lastPageFocusId = 0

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

  // v12 — four tabs; a tab with several pages reopens on the last one.
  const [page, setPage] = useState<ProjectPage>('sessions')
  const tab = tabOf(page)
  const lastPage = useRef<Partial<Record<ProjectTab, ProjectPage>>>({})
  lastPage.current[tab] = page
  const pages = PROJECT_TABS.find((t) => t.tab === tab)?.pages ?? []
  const openTab = (key: ProjectTab): void =>
    setPage(lastPage.current[key] ?? PROJECT_TABS.find((t) => t.tab === key)!.pages[0].page)

  // A project opens on its work. Declared before the focus effect, which
  // may ask for another page of a project that was just switched to.
  useEffect(() => {
    lastPage.current = {}
    setPage('sessions')
  }, [projectId])

  // Honour requests from the tray, notifications, the palette and Cmd+,.
  const focusRequest = useAppStore((s) => s.focusRequest)
  const requestFocus = useAppStore((s) => s.requestFocus)
  useEffect(() => {
    if (!focusRequest || focusRequest.projectId !== projectId || focusRequest.id <= lastPageFocusId) return
    lastPageFocusId = focusRequest.id
    setPage(pageForTarget(focusRequest.target))
  }, [focusRequest, projectId])

  const tasks = useTasksStore((s) => s.tasks[projectId || ''])
  const inbox = useInboxStore((s) => s.items)
  const waiting = inbox.filter((it) => it.projectId === projectId && it.kind !== 'agent')
  const needsYou = waiting.filter((it) => it.needsYou).length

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
  // Work tab forward so the result is visible. Both values stay at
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
    if (attachedChanged || targetChanged) setPage('sessions')
  }, [projectId, attachedId, finishTarget])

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
    if (focusRequest.sessionId) {
      attachSession(projectId, focusRequest.sessionId)
      setPage('sessions')
    } else if (focusRequest.finishTask && focusRequest.finishTask > 0) {
      attachSession(projectId, '')
      selectFinish(projectId, focusRequest.finishTask)
      setPage('sessions')
    }
  }, [focusRequest, projectId, attachSession, selectFinish])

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
            <OpenInIDEButton projectPath={project.path} />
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
        <div className="flex items-center gap-3 px-4 py-1.5 border-b border-[var(--wf-border)]">
          <Tabs
            label="Project"
            active={tab}
            onSelect={openTab}
            items={PROJECT_TABS.map((t) => ({
              key: t.tab,
              label: t.label,
              extra:
                t.tab === 'work' ? (
                  <CountBadge
                    count={sessionsBadge.count}
                    urgent={sessionsBadge.attention}
                    title={sessionsBadge.attention ? 'A session is waiting for you' : 'Sessions running, or stopped and not finished'}
                  />
                ) : t.tab === 'review' ? (
                  <CountBadge
                    count={needsYou || waiting.length}
                    urgent={needsYou > 0}
                    title={needsYou > 0 ? `${needsYou} need you` : `${waiting.length} to review`}
                  />
                ) : undefined
            }))}
          />
          {pages.length > 1 && (
            <>
              <div className="flex-1" />
              <Tabs small label={`${tab} pages`} active={page} onSelect={setPage} items={pages.map((p) => ({ key: p.page, label: p.label }))} />
            </>
          )}
        </div>

        {(tab === 'work' || tab === 'plan') && (
          <GetStarted
            key={projectId}
            project={project}
            tasks={tasks ?? NO_TASKS}
            loaded={tasks !== undefined}
            onGo={(target) => requestFocus({ projectId, target })}
          />
        )}

        <div className="flex-1 flex flex-col overflow-hidden min-h-0">
          {page === 'sessions' && <SessionsTab projectId={projectId} />}
          {page === 'results' && <InboxView key={projectId} projectId={projectId} />}
          {page === 'insights' && <InsightsTab projectId={projectId} />}
          {page === 'tasks' && <TasksTab projectId={projectId} />}
          {page === 'definition' && <DefinitionTab projectId={projectId} project={project} />}
          {(page === 'general' || page === 'checks' || page === 'finish') && <SettingsTab page={page} projectId={projectId} project={project} />}
          {page === 'secrets' && <SecretsTab projectId={projectId} project={project} />}
          {page === 'worktrees' && <WorktreesTab projectId={projectId} />}
          {page === 'trash' && <TrashTab projectId={projectId} />}
        </div>

        {/* Bottom panel — integrated terminal */}
        <BottomPanel projectId={projectId} projectPath={project.path} />
      </div>
    </div>
  )
}
