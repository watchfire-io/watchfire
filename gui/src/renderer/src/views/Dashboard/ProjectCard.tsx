import { useEffect, useState } from 'react'
import { Activity, AlertTriangle, Clock, ExternalLink, Flame, Folder, GitBranch, GitMerge, ChevronRight, CheckCircle2, Code2, ListTodo, Terminal, X } from 'lucide-react'
import type { Project } from '../../generated/watchfire_pb'
import { useProjectsStore } from '../../stores/projects-store'
import { useAppStore } from '../../stores/app-store'
import { useAttention } from '../../stores/inbox-store'
import { useTasksStore } from '../../stores/tasks-store'
import { useGitStore } from '../../stores/git-store'
import { useTerminalStore } from '../../stores/terminal-store'
import { StatusDot } from '../../components/StatusDot'
import { isAgentWorking } from '../../lib/agent-utils'
import { relativeTime, timestampToMs } from '../../lib/relative-time'
import { AgentBadge } from '../../components/AgentBadge'
import { WildfirePhaseBadge } from '../../components/WildfirePhaseBadge'
import { Modal } from '../../components/ui/Modal'
import { useAgentPreview } from '../../hooks/useAgentPreview'
import { formatShippedLine, type ProjectChurn } from '../../lib/insights-rollup'

const STALE_THRESHOLD_MS = 30 * 60 * 1000
const SHELL_PULSE_WINDOW_MS = 2000

function formatElapsed(ms: number): string {
  const sec = Math.max(0, Math.floor(ms / 1000))
  if (sec < 60) return `${sec}s`
  const min = Math.floor(sec / 60)
  if (min < 60) return `${min}m`
  const hr = Math.floor(min / 60)
  const remMin = min % 60
  return `${hr}h ${remMin}m`
}

interface ProjectCardProps {
  project: Project
  // True when this project already has its own window open, so the card
  // focuses it instead of spawning a duplicate (v8 Inferno — mission control).
  hasWindow?: boolean
  // Shipped-code rollup for this project over the dashboard insights window
  // (v8 Inferno — mission control). Undefined when the project shipped no code
  // in the window, in which case the card omits the "shipped" line entirely.
  churn?: ProjectChurn
}

export function ProjectCard({ project, hasWindow = false, churn }: ProjectCardProps) {
  const selectProject = useAppStore((s) => s.selectProject)
  const agentStatus = useProjectsStore((s) => s.agentStatuses[project.projectId])
  const removeProject = useProjectsStore((s) => s.removeProject)
  const tasks = useTasksStore((s) => s.tasks[project.projectId])
  const fetchTasks = useTasksStore((s) => s.fetchTasks)
  const gitInfo = useGitStore((s) => s.gitInfo[project.projectId])
  const fetchGitInfo = useGitStore((s) => s.fetchGitInfo)
  const allSessions = useTerminalStore((s) => s.sessions)
  const expandPanel = useTerminalStore((s) => s.expandPanel)
  const [showConfirm, setShowConfirm] = useState(false)
  const isAgentRunning = !!agentStatus?.isRunning
  const isWildfire = isAgentRunning && agentStatus?.mode === 'wildfire'
  const ptyPreview = useAgentPreview(project.projectId, isAgentRunning)
  const [now, setNow] = useState(() => Date.now())

  const liveShells = allSessions.filter(
    (s) => s.projectId === project.projectId && !s.exited
  )
  const shellCount = liveShells.length
  const shellsPulsing = liveShells.some(
    (s) => now - s.lastOutputAt < SHELL_PULSE_WINDOW_MS
  )
  const needsTicker = isAgentRunning || shellCount > 0

  useEffect(() => {
    fetchTasks(project.projectId)
    fetchGitInfo(project.projectId)
  }, [project.projectId])

  // Tick once a second only while the agent is running or shells are live,
  // so idle cards don't burn renders.
  useEffect(() => {
    if (!needsTicker) return
    setNow(Date.now())
    const id = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(id)
  }, [needsTicker])

  const startedAtMs = isAgentRunning ? timestampToMs(agentStatus?.startedAt) : null
  const elapsedMs = startedAtMs !== null ? Math.max(0, now - startedAtMs) : null
  const elapsedStale = elapsedMs !== null && elapsedMs > STALE_THRESHOLD_MS

  const taskCounts = {
    draft: tasks?.filter((t) => t.status === 'draft' && !t.deletedAt).length || 0,
    ready: tasks?.filter((t) => t.status === 'ready' && !t.deletedAt).length || 0,
    done: tasks?.filter((t) => t.status === 'done' && t.success !== false && !t.deletedAt).length || 0,
    failed:
      tasks?.filter((t) => t.status === 'done' && t.success === false && !t.deletedAt).length || 0
  }
  const total = taskCounts.draft + taskCounts.ready + taskCounts.done + taskCounts.failed
  const hasFailed = taskCounts.failed > 0
  const needsYou = useAttention().has(project.projectId)

  // Find next upcoming task
  const nextTask = tasks?.find((t) => t.status === 'draft' && !t.deletedAt)
  const runningTaskTitle = isAgentRunning ? agentStatus?.taskTitle?.trim() : ''

  // v8 Inferno — compact "shipped" line from the shared fleet-insights rollup.
  // Omitted when the project shipped no code in the window (churn undefined).
  const shippedLine = churn ? formatShippedLine(churn) : null

  // Most recent activity: latest non-deleted task updated_at.
  // When the agent is running we always show "Active now", so the agent's
  // start time only matters as a tiebreaker we don't need to compute here.
  const lastActivityMs = (() => {
    if (!tasks || tasks.length === 0) return null
    let latest = -Infinity
    for (const t of tasks) {
      if (t.deletedAt) continue
      const ms = timestampToMs(t.updatedAt)
      if (ms !== null && ms > latest) latest = ms
    }
    return latest === -Infinity ? null : latest
  })()

  return (
    <>
    <div
      onClick={(e) => {
        // Cmd/Ctrl-click opens the project in its own window; a plain click
        // keeps today's in-window navigation (v8 Inferno — Feature 1).
        if (e.metaKey || e.ctrlKey) {
          window.watchfire.openProjectWindow(project.projectId)
        } else {
          selectProject(project.projectId)
        }
      }}
      className={`group relative h-56 flex flex-col bg-[var(--wf-bg-secondary)] border rounded-[var(--wf-radius-lg)] p-4 transition-all hover:border-[var(--wf-fire)] hover:-translate-y-0.5 cursor-pointer ${
        needsYou ? 'border-[var(--wf-error)]/50' : 'border-[var(--wf-border)]'
      }`}
    >
      {/* Hover actions: open-in-new-window + remove. When a window for this
          project is already open the button stays visible (no hover needed) and
          flips to a "focus existing window" treatment so we never duplicate. */}
      <div className="absolute top-2 right-2 z-10 flex items-center gap-1">
        <button
          onClick={(e) => { e.stopPropagation(); window.watchfire.openProjectWindow(project.projectId) }}
          className={`p-1 rounded-[var(--wf-radius-md)] hover:bg-[var(--wf-bg-elevated)] transition-all ${
            hasWindow
              ? 'text-[var(--wf-fire)] opacity-100'
              : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-fire)] opacity-0 group-hover:opacity-100'
          }`}
          title={hasWindow ? 'Focus open window' : 'Open in new window (⌘-click)'}
        >
          <ExternalLink size={14} />
        </button>
        <button
          onClick={(e) => { e.stopPropagation(); setShowConfirm(true) }}
          className="p-1 rounded-[var(--wf-radius-md)] text-[var(--wf-text-muted)] hover:text-[var(--wf-error)] hover:bg-[var(--wf-bg-elevated)] opacity-0 group-hover:opacity-100 transition-all"
          title="Remove project"
        >
          <X size={14} />
        </button>
      </div>

      {/* Header: color dot + name + chevron */}
      <div className="flex items-center justify-between mb-3">
        <div className="flex items-center gap-2 min-w-0">
          <StatusDot
            color={project.color || '#e07040'}
            pulsing={isAgentWorking(agentStatus)}
          />
          <h3 className="font-heading font-semibold text-sm truncate">{project.name}</h3>
          {hasFailed && (
            <span
              className="flex items-center gap-0.5 shrink-0 px-1.5 py-0.5 rounded-[var(--wf-radius-sm)] bg-[var(--wf-error)]/15 text-[var(--wf-error)] text-[10px] font-semibold leading-none"
              title={`${taskCounts.failed} failed task${taskCounts.failed === 1 ? '' : 's'}`}
            >
              <AlertTriangle size={10} className="shrink-0" />
              <span>{taskCounts.failed}</span>
            </span>
          )}
        </div>
        <ChevronRight size={14} className="text-[var(--wf-text-muted)] shrink-0 group-hover:opacity-0 transition-opacity" />
      </div>

      {/* Meta: branch + folder + last activity */}
      <div className="flex items-center gap-3 text-xs text-[var(--wf-text-muted)] mb-3">
        <span className="flex items-center gap-1">
          <GitBranch size={11} className="shrink-0" />
          {gitInfo?.currentBranch || '—'}
        </span>
        <span className="flex items-center gap-1 min-w-0">
          <Folder size={11} className="shrink-0" />
          <span className="truncate">{project.path?.split('/').pop()}</span>
        </span>
        {lastActivityMs !== null && (
          <span className="flex items-center gap-1 shrink-0">
            <Activity size={11} className="shrink-0" />
            {isAgentRunning ? (
              <span className="text-[var(--wf-success)]">Active now</span>
            ) : (
              <span>Active {relativeTime(lastActivityMs)}</span>
            )}
          </span>
        )}
        {shellCount > 0 && (
          <button
            onClick={(e) => {
              e.stopPropagation()
              selectProject(project.projectId)
              expandPanel()
            }}
            className={`flex items-center gap-1 shrink-0 px-1.5 py-0.5 rounded-[var(--wf-radius-sm)] bg-[var(--wf-bg-elevated)] text-[var(--wf-text-secondary)] text-[10px] font-medium leading-none hover:text-[var(--wf-text-primary)] transition-colors ${shellsPulsing ? 'animate-pulse' : ''}`}
            title={`${shellCount} active shell${shellCount === 1 ? '' : 's'}`}
          >
            <Terminal size={10} className="shrink-0" />
            <span>{shellCount}</span>
          </button>
        )}
      </div>

      {/* Agent badge — a wildfire loop gets its dedicated phase badge so the
          mission-control home window shows which projects are looping and where
          they are in execute → refine → generate. */}
      {isAgentRunning && (
        <div className="mb-3 flex items-center gap-2">
          {isWildfire ? (
            <WildfirePhaseBadge phase={agentStatus?.wildfirePhase ?? ''} compact />
          ) : (
            <AgentBadge status={agentStatus} />
          )}
          {elapsedMs !== null && (
            <span
              className="inline-flex items-center gap-1 text-[11px] font-medium tabular-nums"
              style={{ color: elapsedStale ? 'var(--wf-warning)' : 'var(--wf-text-muted)' }}
              title={elapsedStale ? 'Long-running session (over 30m)' : 'Elapsed time'}
            >
              <Clock size={10} className="shrink-0" />
              {formatElapsed(elapsedMs)}
            </span>
          )}
        </div>
      )}

      {/* Task counts row */}
      {total > 0 ? (
        <div className="mt-auto pt-3 border-t border-[var(--wf-border)]">
          <div className="flex items-center gap-4 text-xs mb-2">
            <span className="flex items-center gap-1 text-[var(--wf-text-muted)]">
              <ListTodo size={12} className="shrink-0" />
              {taskCounts.draft} todo
            </span>
            <span className="flex items-center gap-1 text-[var(--wf-warning)]">
              <Code2 size={12} className="shrink-0" />
              {taskCounts.ready} in dev
            </span>
            <span className="flex items-center gap-1 text-[var(--wf-success)]">
              <CheckCircle2 size={12} className="shrink-0" />
              {taskCounts.done} done
            </span>
            {taskCounts.failed > 0 && (
              <span className="flex items-center gap-1 text-[var(--wf-error)]">
                <AlertTriangle size={12} className="shrink-0" />
                {taskCounts.failed} failed
              </span>
            )}
          </div>
          {/* Progress bar */}
          <div className="h-1 rounded-full bg-[var(--wf-bg-elevated)] overflow-hidden flex">
            {taskCounts.failed > 0 && (
              <div className="bg-[var(--wf-error)]" style={{ width: `${(taskCounts.failed / total) * 100}%` }} />
            )}
            {taskCounts.done > 0 && (
              <div className="bg-[var(--wf-success)]" style={{ width: `${(taskCounts.done / total) * 100}%` }} />
            )}
            {taskCounts.ready > 0 && (
              <div className="bg-[var(--wf-warning)]" style={{ width: `${(taskCounts.ready / total) * 100}%` }} />
            )}
            {taskCounts.draft > 0 && (
              <div className="bg-[var(--wf-border)]" style={{ width: `${(taskCounts.draft / total) * 100}%` }} />
            )}
          </div>
          {/* Working / Next up */}
          {runningTaskTitle ? (
            <p className="flex items-center gap-1 text-[11px] text-[var(--wf-text-muted)] mt-2 truncate">
              <Flame size={11} className="shrink-0 text-[var(--wf-fire)]" />
              <span className="truncate">Working: {runningTaskTitle}</span>
            </p>
          ) : nextTask ? (
            <p className="text-[11px] text-[var(--wf-text-muted)] mt-2 truncate">
              Next: {nextTask.title}
            </p>
          ) : null}
          {shippedLine && (
            <p
              className="flex items-center gap-1 text-[11px] text-[var(--wf-text-muted)] mt-1.5 tabular-nums"
              title={`Shipped in the selected insights window · ${churn?.commits ?? 0} commit${churn?.commits === 1 ? '' : 's'}`}
            >
              <GitMerge size={11} className="shrink-0 text-[var(--wf-success)]" />
              <span className="truncate">{shippedLine}</span>
            </p>
          )}
          {isAgentRunning && ptyPreview && (
            <p className="font-mono text-[10px] text-[var(--wf-text-muted)] mt-2 truncate">
              {ptyPreview}
            </p>
          )}
        </div>
      ) : (
        <div className="mt-auto pt-3 border-t border-[var(--wf-border)]">
          <p className="text-xs text-[var(--wf-text-muted)]">No tasks yet</p>
          {isAgentRunning && ptyPreview && (
            <p className="font-mono text-[10px] text-[var(--wf-text-muted)] mt-2 truncate">
              {ptyPreview}
            </p>
          )}
        </div>
      )}
    </div>

    <Modal
      open={showConfirm}
      onClose={() => setShowConfirm(false)}
      title="Remove Project"
      footer={
        <>
          <button
            className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] text-[var(--wf-text-secondary)] hover:bg-[var(--wf-bg-elevated)] transition-colors"
            onClick={() => setShowConfirm(false)}
          >
            Cancel
          </button>
          <button
            className="px-3 py-1.5 text-sm rounded-[var(--wf-radius-md)] bg-[var(--wf-error)] text-white hover:opacity-90 transition-colors"
            onClick={async () => {
              await removeProject(project.projectId)
              setShowConfirm(false)
            }}
          >
            Remove
          </button>
        </>
      }
    >
      <p className="text-sm text-[var(--wf-text-secondary)]">
        This will remove <strong>{project.name}</strong> from Watchfire. No files will be deleted — you can re-add the project folder later.
      </p>
    </Modal>
    </>
  )
}
