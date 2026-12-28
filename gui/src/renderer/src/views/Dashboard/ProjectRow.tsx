import { useEffect, useState } from 'react'
import { GitBranch, GitMerge, ChevronRight, ExternalLink, X } from 'lucide-react'
import type { Project } from '../../generated/watchfire_pb'
import { useProjectsStore } from '../../stores/projects-store'
import { useAppStore } from '../../stores/app-store'
import { useAttention } from '../../stores/inbox-store'
import { useTasksStore } from '../../stores/tasks-store'
import { useGitStore } from '../../stores/git-store'
import { StatusDot } from '../../components/StatusDot'
import { isAgentWorking } from '../../lib/agent-utils'
import { AgentBadge } from '../../components/AgentBadge'
import { WildfirePhaseBadge } from '../../components/WildfirePhaseBadge'
import { Modal } from '../../components/ui/Modal'
import { cn } from '../../lib/utils'
import { formatShippedLine, type ProjectChurn } from '../../lib/insights-rollup'

interface ProjectRowProps {
  project: Project
  // True when this project already has its own window open (v8 Inferno —
  // mission control): the action focuses it instead of spawning a duplicate.
  hasWindow?: boolean
  // Shipped-code rollup over the dashboard insights window (v8 Inferno).
  // Undefined when the project shipped no code in the window — the row then
  // omits the "shipped" chip rather than showing zeros.
  churn?: ProjectChurn
}

export function ProjectRow({ project, hasWindow = false, churn }: ProjectRowProps) {
  const selectProject = useAppStore((s) => s.selectProject)
  const agentStatus = useProjectsStore((s) => s.agentStatuses[project.projectId])
  const removeProject = useProjectsStore((s) => s.removeProject)
  const tasks = useTasksStore((s) => s.tasks[project.projectId])
  const fetchTasks = useTasksStore((s) => s.fetchTasks)
  const gitInfo = useGitStore((s) => s.gitInfo[project.projectId])
  const fetchGitInfo = useGitStore((s) => s.fetchGitInfo)
  const [showConfirm, setShowConfirm] = useState(false)

  useEffect(() => {
    fetchTasks(project.projectId)
    fetchGitInfo(project.projectId)
  }, [project.projectId])

  const live = tasks?.filter((t) => !t.deletedAt) ?? []
  const taskCounts = {
    draft: live.filter((t) => t.status === 'draft').length,
    ready: live.filter((t) => t.status === 'ready').length,
    done: live.filter((t) => t.status === 'done').length,
    failed: live.filter((t) => t.status === 'done' && t.success === false).length
  }

  const running = !!agentStatus?.isRunning
  const isWildfire = running && agentStatus?.mode === 'wildfire'
  const needsYou = useAttention().has(project.projectId)
  // v8 Inferno — compact "shipped" chip from the shared fleet-insights rollup;
  // omitted when the project shipped no code in the window.
  const shippedLine = churn ? formatShippedLine(churn) : null

  return (
    <>
      <div
        onClick={(e) => {
          // Cmd/Ctrl-click opens the project in its own window; a plain click
          // navigates in-window (v8 Inferno — Feature 1).
          if (e.metaKey || e.ctrlKey) {
            window.watchfire.openProjectWindow(project.projectId)
          } else {
            selectProject(project.projectId)
          }
        }}
        className={cn(
          'group relative flex items-center gap-3 h-[46px] px-4 bg-[var(--wf-bg-secondary)] border border-[var(--wf-border)] rounded-[var(--wf-radius-lg)] transition-all hover:border-[var(--wf-fire)] hover:-translate-y-0.5 cursor-pointer overflow-hidden',
          needsYou && 'border-l-2 border-l-[var(--wf-error)]'
        )}
      >
        <StatusDot
          color={project.color || '#e07040'}
          pulsing={isAgentWorking(agentStatus)}
        />

        <h3 className="font-heading font-semibold text-sm truncate min-w-0 max-w-[180px] shrink-0">
          {project.name}
        </h3>

        <span className="flex items-center gap-1 text-xs text-[var(--wf-text-muted)] min-w-0 max-w-[140px] shrink-0">
          <GitBranch size={11} className="shrink-0" />
          <span className="truncate">{gitInfo?.currentBranch || '—'}</span>
        </span>

        <div className="flex items-center gap-3 text-xs min-w-0 flex-1">
          {running && (
            <>
              {isWildfire ? (
                <WildfirePhaseBadge
                  phase={agentStatus.wildfirePhase}
                  compact
                  className="shrink-0"
                />
              ) : (
                <AgentBadge status={agentStatus} className="shrink-0" />
              )}
              {agentStatus.taskTitle && (
                <span className="text-[var(--wf-text-secondary)] truncate min-w-0 max-w-[220px]">
                  {agentStatus.taskTitle}
                </span>
              )}
            </>
          )}
          {/* v9.2: counts render whether or not an agent is running. They used
              to be the `else` branch of the badge, so a project actively being
              worked on — the one you most want the numbers for — showed none. */}
          {live.length > 0 ? (
            <span className="text-[var(--wf-text-muted)] truncate shrink-0">
              <span>{taskCounts.draft} todo</span>
              <span className="mx-1.5 text-[var(--wf-border)]">·</span>
              <span className="text-[var(--wf-warning)]">{taskCounts.ready} in dev</span>
              <span className="mx-1.5 text-[var(--wf-border)]">·</span>
              <span className="text-[var(--wf-success)]">{taskCounts.done} done</span>
              {taskCounts.failed > 0 && (
                <>
                  <span className="mx-1.5 text-[var(--wf-border)]">·</span>
                  <span className="text-[var(--wf-error)]">{taskCounts.failed} failed</span>
                </>
              )}
            </span>
          ) : (
            !running && <span className="text-[var(--wf-text-muted)]">No tasks yet</span>
          )}
        </div>

        {shippedLine && (
          <span
            className="hidden md:flex items-center gap-1 shrink-0 text-[11px] text-[var(--wf-text-muted)] tabular-nums"
            title={`Shipped in the selected insights window · ${churn?.commits ?? 0} commit${churn?.commits === 1 ? '' : 's'}`}
          >
            <GitMerge size={11} className="shrink-0 text-[var(--wf-success)]" />
            {shippedLine}
          </span>
        )}

        <button
          onClick={(e) => { e.stopPropagation(); window.watchfire.openProjectWindow(project.projectId) }}
          className={cn(
            'p-1 rounded-[var(--wf-radius-md)] hover:bg-[var(--wf-bg-elevated)] transition-all shrink-0',
            hasWindow
              ? 'text-[var(--wf-fire)] opacity-100'
              : 'text-[var(--wf-text-muted)] hover:text-[var(--wf-fire)] opacity-0 group-hover:opacity-100'
          )}
          title={hasWindow ? 'Focus open window' : 'Open in new window (⌘-click)'}
        >
          <ExternalLink size={14} />
        </button>

        <button
          onClick={(e) => { e.stopPropagation(); setShowConfirm(true) }}
          className="p-1 rounded-[var(--wf-radius-md)] text-[var(--wf-text-muted)] hover:text-[var(--wf-error)] hover:bg-[var(--wf-bg-elevated)] opacity-0 group-hover:opacity-100 transition-all shrink-0"
          title="Remove project"
        >
          <X size={14} />
        </button>

        <ChevronRight size={14} className="text-[var(--wf-text-muted)] shrink-0" />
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
