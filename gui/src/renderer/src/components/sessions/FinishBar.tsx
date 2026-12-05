import { useEffect } from 'react'
import { GitBranch, X } from 'lucide-react'
import type { Session } from '../../generated/watchfire_pb'
import { useDiffStore, selectDiff } from '../../stores/diff-store'
import { FinishActions } from './FinishActions'
import { formatTaskNumber } from '../../lib/utils'
import { sessionTitle } from '../../lib/sessions'

interface Props {
  projectId: string
  session: Session
  /** Present for a selected (not attached) row: lets the user put it away. */
  onDismiss?: () => void
}

/**
 * v11 — the finish bar above the terminal: shown when the attached session
 * (or a selected ready-to-finish row) can be finished. Branch name, diff
 * stats when the existing diff cache has them, and the six finish actions.
 */
export function FinishBar({ projectId, session, onDismiss }: Props) {
  const taskNumber = session.taskNumber
  const fetchDiff = useDiffStore((s) => s.fetch)
  const diff = useDiffStore(selectDiff(projectId, taskNumber))

  // Diff stats are only cheap (and stable) once the agent has stopped: the
  // daemon caches a task's diff. While it runs the numbers would be stale,
  // so they are omitted rather than polled.
  const settled = !session.isRunning
  useEffect(() => {
    if (settled) void fetchDiff(projectId, taskNumber, true)
  }, [settled, projectId, taskNumber, fetchDiff])

  const adds = settled ? diff?.data?.totalAdditions ?? 0 : 0
  const dels = settled ? diff?.data?.totalDeletions ?? 0 : 0
  const showStats = adds + dels > 0

  return (
    <div className="flex flex-col gap-1.5 px-3 py-2 border-b border-[var(--wf-border)] bg-[var(--wf-bg-secondary)]">
      <div className="flex items-center gap-2 min-w-0 text-xs">
        <span className="font-mono text-[var(--wf-text-muted)] shrink-0">
          {formatTaskNumber(taskNumber)}
        </span>
        <span className="truncate text-[var(--wf-text-primary)]" title={sessionTitle(session)}>
          {sessionTitle(session)}
        </span>
        {session.branch && (
          <span
            className="inline-flex items-center gap-1 shrink-0 max-w-[40%] text-[var(--wf-text-muted)]"
            title={session.branch}
          >
            <GitBranch size={12} className="shrink-0" />
            <span className="truncate font-mono">{session.branch}</span>
          </span>
        )}
        {showStats && (
          <span className="shrink-0 font-mono tabular-nums">
            <span className="text-emerald-400">+{adds}</span>{' '}
            <span className="text-red-400">−{dels}</span>
          </span>
        )}
        <span className="ml-auto shrink-0 text-[var(--wf-text-muted)]">
          {session.isRunning ? 'Finish this session' : 'Ready to finish'}
        </span>
        {onDismiss && (
          <button
            onClick={onDismiss}
            title="Hide"
            className="shrink-0 text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)] transition-colors"
          >
            <X size={14} />
          </button>
        )}
      </div>
      <FinishActions
        projectId={projectId}
        taskNumber={taskNumber}
        finishError={session.finishError}
        running={session.isRunning}
      />
    </div>
  )
}
