import { ListTodo } from 'lucide-react'
import type { Task } from '../../../generated/watchfire_pb'
import { useAppStore } from '../../../stores/app-store'
import { useSessionsStore } from '../../../stores/sessions-store'
import { useTasksStore } from '../../../stores/tasks-store'
import { verifyBadge } from '../../../lib/checks'
import { formatTaskNumber } from '../../../lib/utils'

const NO_TASKS: Task[] = []
const SHOWN = 6

/** v12 — the ready tasks a run takes next, in order. */
export function QueueGroup({ projectId }: { projectId: string }) {
  const tasks = useTasksStore((s) => s.tasks[projectId] ?? NO_TASKS)
  const sessions = useSessionsStore((s) => s.byProject[projectId])
  const requestFocus = useAppStore((s) => s.requestFocus)
  const busy = new Set((sessions ?? []).filter((s) => s.isRunning).map((s) => s.taskNumber))
  const queue = tasks
    .filter((t) => t.status === 'ready' && !t.deletedAt && t.kind !== 'session' && !busy.has(t.taskNumber))
    .sort((a, b) => a.position - b.position || a.taskNumber - b.taskNumber)
  if (queue.length === 0) return null

  return (
    <section aria-label="Up next">
      <div className="flex items-center gap-1.5 px-3 mb-1 text-xs text-[var(--wf-text-muted)]">
        <ListTodo size={12} />
        <h3 className="text-xs font-semibold uppercase tracking-wider">Up next</h3>
        <span>{queue.length}</span>
      </div>
      {queue.slice(0, SHOWN).map((t) => (
        <button
          key={t.taskNumber}
          type="button"
          onClick={() => requestFocus({ projectId, target: 'tasks', taskNumber: t.taskNumber })}
          className="w-full px-3 py-1 text-left rounded-[var(--wf-radius-md)] hover:bg-[var(--wf-bg-elevated)]"
        >
          <span className="flex items-center gap-2 min-w-0">
            <span className="text-xs font-mono text-[var(--wf-text-muted)] shrink-0">{formatTaskNumber(t.taskNumber)}</span>
            <span className="text-sm truncate">{t.title}</span>
          </span>
          {(t.dependsOn.length > 0 || verifyBadge(t)) && (
            <span className="block pl-12 text-[11px] text-[var(--wf-text-muted)] truncate">
              {verifyBadge(t)?.label ?? `After ${t.dependsOn.map(formatTaskNumber).join(', ')}`}
            </span>
          )}
        </button>
      ))}
      {queue.length > SHOWN && (
        <button
          type="button"
          onClick={() => requestFocus({ projectId, target: 'tasks' })}
          className="px-3 py-1 text-xs text-[var(--wf-text-muted)] hover:text-[var(--wf-text-primary)]"
        >
          All {queue.length} in Plan
        </button>
      )}
    </section>
  )
}
