import { useEffect, useMemo } from 'react'
import { AlertTriangle, LayoutDashboard } from 'lucide-react'
import { useProjectsStore } from '../../stores/projects-store'
import { useTasksStore } from '../../stores/tasks-store'
import { StatusDot } from '../../components/StatusDot'
import { isAgentWorking } from '../../lib/agent-utils'
import { sortProjectsByActivity } from '../../lib/dashboard-filters'
import { useFleetPoll } from '../../hooks/useFleetPoll'
import { useAttention, useInboxStore } from '../../stores/inbox-store'
import { formatTaskNumber } from '../../lib/utils'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { useAgentsStore } from '../../stores/agents-store'
import { monitorSessionLines, runningDetail, sessionStateLabel, sessionTitle } from '../../lib/sessions'
import { workingProjectIds } from '../../lib/dashboard-summary'
import type { AgentStatus, Project, Session, Task } from '../../generated/watchfire_pb'

/**
 * The always-on-top mini-monitor (v8 Inferno — stretch). A small, floating,
 * glanceable fleet status rendered in its own `?monitor=1` window. One compact
 * row per project: a status dot (pulsing when the agent is working), the name,
 * and a one-line status (what the agent is doing, a needs-attention flag, or
 * the ready/idle task summary).
 *
 * Lives in its own renderer, so it keeps its data fresh independently: it polls
 * the project list, agent statuses and tasks, and reads what needs the user from
 * the inbox store App keeps fresh. Clicking a row opens (or focuses) that project's own window.
 */
export function MiniMonitor() {
  const projects = useProjectsStore((s) => s.projects)
  const agentStatuses = useProjectsStore((s) => s.agentStatuses)
  const fetchProjects = useProjectsStore((s) => s.fetchProjects)
  const fetchAllAgentStatuses = useProjectsStore((s) => s.fetchAllAgentStatuses)
  const tasksByProjectId = useTasksStore((s) => s.tasks)
  // Drives the per-row attention flag and the header count. Also keeps the
  // tasks store populated, which the activity sort below consumes.
  useFleetPoll()
  const inbox = useInboxStore((s) => s.items)
  const attention = useAttention()
  // v11 — a project running more than one session gets one line per session
  // instead of its single row. Empty (and never fetched) on an older daemon.
  const sessionsSupported = useSessionsSupported()
  const allSessions = useSessionsStore((s) => s.all)
  const fetchAllSessions = useSessionsStore((s) => s.fetchAll)

  // Keep project + agent status live. The home window only refetches on
  // (re)connect, so the monitor owns its own light poll while it's open.
  useEffect(() => {
    fetchProjects()
    const interval = setInterval(() => {
      void fetchAllAgentStatuses()
    }, 4000)
    return () => clearInterval(interval)
  }, [fetchProjects, fetchAllAgentStatuses])

  // Sessions ride the same 4 s cadence as the agent-status poll above.
  useEffect(() => {
    if (!sessionsSupported) return
    void fetchAllSessions()
    const interval = setInterval(() => void fetchAllSessions(), 4000)
    return () => clearInterval(interval)
  }, [sessionsSupported, fetchAllSessions])

  const attentionByProject = useMemo(() => {
    const map = new Map<string, number>()
    for (const entry of inbox) {
      if (entry.needsYou) map.set(entry.projectId, (map.get(entry.projectId) ?? 0) + 1)
    }
    return map
  }, [inbox])

  const sorted = useMemo(
    () => sortProjectsByActivity(projects, tasksByProjectId, agentStatuses, attention),
    [projects, tasksByProjectId, agentStatuses, attention]
  )

  // A project whose only running agent is an additional session is working too.
  const workingCount = useMemo(
    () => workingProjectIds(projects, agentStatuses, sessionsSupported ? allSessions : []).size,
    [projects, agentStatuses, sessionsSupported, allSessions]
  )
  const attentionCount = attention.size

  return (
    <div className="flex flex-col h-screen bg-[var(--wf-bg-primary)] text-[var(--wf-text-primary)] overflow-hidden">
      {/* Draggable header doubles as the macOS title bar. */}
      <div className="titlebar-drag shrink-0 flex items-center justify-between gap-2 pl-[68px] pr-2 h-9 border-b border-[var(--wf-border)]">
        <div className="flex items-center gap-2 min-w-0">
          <span className="font-heading text-[11px] font-semibold tracking-wide text-[var(--wf-text-secondary)]">
            Monitor
          </span>
          <span className="text-[10px] text-[var(--wf-text-muted)] truncate tabular-nums">
            {workingCount > 0 && `${workingCount} working`}
            {workingCount > 0 && attentionCount > 0 && ' · '}
            {attentionCount > 0 && (
              <span className="text-[var(--wf-error)]">{attentionCount} need attention</span>
            )}
            {workingCount === 0 && attentionCount === 0 && projects.length > 0 && 'All idle'}
          </span>
        </div>
        <button
          type="button"
          onClick={() => window.watchfire.openHomeWindow()}
          title="Open Watchfire" aria-label="Open Watchfire"
          className="titlebar-no-drag p-1 rounded-[var(--wf-radius-md)] text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] hover:bg-[var(--wf-bg-elevated)] transition-colors shrink-0"
        >
          <LayoutDashboard size={13} />
        </button>
      </div>

      <div className="flex-1 overflow-y-auto py-1">
        {projects.length === 0 ? (
          <div className="h-full flex items-center justify-center px-4 text-center">
            <p className="text-[11px] text-[var(--wf-text-muted)]">No projects yet.</p>
          </div>
        ) : (
          sorted.map((project) => {
            const lines = sessionsSupported
              ? monitorSessionLines(allSessions, project.projectId)
              : []
            if (lines.length > 0) {
              return lines.map((session) => (
                <SessionRow
                  key={`${project.projectId}:${session.sessionId || 'primary'}`}
                  project={project}
                  session={session}
                />
              ))
            }
            return (
              <MonitorRow
                key={project.projectId}
                project={project}
                status={agentStatuses[project.projectId]}
                attentionCount={attentionByProject.get(project.projectId) ?? 0}
                tasksByProjectId={tasksByProjectId}
              />
            )
          })
        )}
      </div>
    </div>
  )
}

function MonitorRow({
  project,
  status,
  attentionCount,
  tasksByProjectId
}: {
  project: Project
  status: AgentStatus | undefined
  attentionCount: number
  tasksByProjectId: Record<string, Task[]>
}) {
  const working = isAgentWorking(status)
  const tasks = tasksByProjectId[project.projectId]

  return (
    <button
      type="button"
      onClick={() => window.watchfire.openProjectWindow(project.projectId)}
      title={`Open ${project.name}`}
      className="group w-full flex items-center gap-2 px-3 py-1.5 text-left hover:bg-[var(--wf-bg-elevated)] transition-colors"
    >
      <StatusDot color={project.color || '#e07040'} pulsing={working} size="sm" />
      <span className="font-medium text-xs truncate min-w-0 flex-1">{project.name}</span>
      <span className="shrink-0 text-[10px] max-w-[55%] truncate text-right">
        {working ? (
          <span className="text-fire-400">{workingLabel(status)}</span>
        ) : attentionCount > 0 ? (
          <span className="inline-flex items-center gap-1 text-[var(--wf-error)]">
            <AlertTriangle size={10} className="shrink-0" />
            {attentionCount === 1 ? '1 needs you' : `${attentionCount} need you`}
          </span>
        ) : (
          <span className="text-[var(--wf-text-muted)]">{idleLabel(tasks)}</span>
        )}
      </span>
    </button>
  )
}

// v11 — one line for one running session of a project that runs several.
// Clicking opens the project window attached to that session.
function SessionRow({ project, session }: { project: Project; session: Session }) {
  const needsYou = session.state === 'needs_input'
  // Display name ("Claude Code"), as on the dashboard and in the project view.
  const agents = useAgentsStore((s) => s.agents)
  const ensureAgentsLoaded = useAgentsStore((s) => s.ensureLoaded)
  useEffect(() => {
    void ensureAgentsLoaded()
  }, [ensureAgentsLoaded])
  const detail = runningDetail(session, agents)
  return (
    <button
      type="button"
      onClick={() =>
        window.watchfire.focusProjectWindow(project.projectId, 'main', undefined, {
          sessionId: session.sessionId
        })
      }
      title={`Open ${project.name} · ${sessionTitle(session)}${detail ? ` · ${detail}` : ''}`}
      className="group w-full flex items-center gap-2 px-3 py-1.5 text-left hover:bg-[var(--wf-bg-elevated)] transition-colors"
    >
      <StatusDot color={project.color || '#e07040'} pulsing size="sm" />
      <span className="font-medium text-xs truncate min-w-0 flex-1">
        {project.name}
        {session.slot > 0 && (
          <span className="ml-1 font-normal text-[10px] text-[var(--wf-text-muted)] tabular-nums">
            ·{session.slot}
          </span>
        )}
      </span>
      <span className="shrink-0 text-[10px] max-w-[55%] truncate text-right">
        {needsYou ? (
          <span className="inline-flex items-center gap-1 text-[var(--wf-error)]">
            <AlertTriangle size={10} className="shrink-0" />
            {sessionStateLabel(session.state)}
          </span>
        ) : (
          <span className="text-fire-400">
            {session.taskNumber > 0 && !session.title
              ? `Task ${formatTaskNumber(session.taskNumber)}`
              : sessionTitle(session)}
          </span>
        )}
      </span>
    </button>
  )
}

// Compact label for a working agent: the task title if known, otherwise the
// mode (chat / wildfire phase / task number).
function workingLabel(status: AgentStatus | undefined): string {
  if (!status) return 'Working'
  if (status.taskTitle) return status.taskTitle
  switch (status.mode) {
    case 'chat':
      return 'Chat'
    case 'wildfire':
      return status.wildfirePhase ? `Wildfire · ${status.wildfirePhase}` : 'Wildfire'
    case 'generate-definition':
      return 'Generating definition'
    case 'retrofit-definition':
      return 'Retrofitting definition'
    case 'generate-tasks':
      return 'Planning tasks'
    default:
      return status.taskNumber ? `Task ${formatTaskNumber(status.taskNumber)}` : 'Working'
  }
}

// Compact label for an idle project: ready/done counts, or a hint when empty.
function idleLabel(tasks: Task[] | undefined): string {
  const live = tasks?.filter((t) => !t.deletedAt) ?? []
  if (live.length === 0) return 'No tasks'
  const ready = live.filter((t) => t.status === 'ready').length
  if (ready > 0) return `${ready} ready`
  return 'Idle'
}
