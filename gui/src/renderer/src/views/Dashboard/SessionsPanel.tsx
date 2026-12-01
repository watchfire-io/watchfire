import { useEffect, useMemo } from 'react'
import { ChevronRight, Layers } from 'lucide-react'
import type { Session } from '../../generated/watchfire_pb'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { useProjectsStore } from '../../stores/projects-store'
import { StatusDot } from '../../components/StatusDot'
import { cn, formatTaskNumber } from '../../lib/utils'
import { sessionRowKey, sessionStateLabel, sessionTitle, visibleSessions } from '../../lib/sessions'
import { waitingFinishText } from '../../lib/finish-actions'

function handleOpen(session: Session): void {
  // Open (or focus) the session's project window and route it: a running
  // session is attached in the terminal; waiting work is selected so its
  // finish bar shows.
  void window.watchfire.focusProjectWindow(
    session.projectId,
    session.isRunning ? 'main' : 'tasks',
    session.taskNumber || undefined,
    session.isRunning
      ? { sessionId: session.sessionId }
      : { finishTask: session.taskNumber }
  )
}

/**
 * v11 — compact cross-project "Sessions" list on the dashboard: everything in
 * progress in every project, needs-you first, then running, then ready to
 * finish. Primary agents idling in plain chat are left out. Renders nothing
 * when there is nothing to show (and never against a pre-v11 daemon), so a
 * fleet with no sessions sees the dashboard exactly as before.
 */
export function SessionsPanel() {
  const supported = useSessionsSupported()
  const all = useSessionsStore((s) => s.all)
  const fetchAll = useSessionsStore((s) => s.fetchAll)
  const projects = useProjectsStore((s) => s.projects)

  // Same 5 s cadence the dashboard polls agent statuses on.
  useEffect(() => {
    if (!supported) return
    void fetchAll()
    const interval = setInterval(() => void fetchAll(), 5000)
    return () => clearInterval(interval)
  }, [supported, fetchAll])

  const rows = useMemo(() => (supported ? visibleSessions(all) : []), [supported, all])

  if (rows.length === 0) return null

  return (
    <div className="rounded-[var(--wf-radius-md)] border border-[var(--wf-border)] bg-[var(--wf-bg-secondary)] overflow-hidden">
      <div className="flex items-center gap-2 px-4 py-2 border-b border-[var(--wf-border)]">
        <Layers size={15} className="shrink-0 text-fire-400" />
        <h3 className="text-sm font-semibold text-[var(--wf-text-primary)]">Sessions</h3>
        <span className="px-1.5 py-0.5 rounded-full bg-[var(--wf-bg-elevated)] text-[var(--wf-text-secondary)] text-[11px] font-semibold leading-none tabular-nums">
          {rows.length}
        </span>
      </div>
      <ul className="divide-y divide-[var(--wf-border)]/60 max-h-56 overflow-y-auto">
        {rows.map((s) => {
          const project = projects.find((p) => p.projectId === s.projectId)
          const projectName = s.projectName || project?.name || s.projectId
          const color = s.projectColor || project?.color || '#e07040'
          return (
            <li key={`${s.projectId}:${sessionRowKey(s)}`}>
              <button
                type="button"
                onClick={() => handleOpen(s)}
                title={`Open ${projectName} →`}
                className="group w-full flex items-center gap-3 px-4 py-1.5 text-left hover:bg-[var(--wf-bg-elevated)] transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-fire-500/50"
              >
                <StatusDot color={color} pulsing={s.isRunning} size="sm" />
                <span className="shrink-0 text-sm font-medium text-[var(--wf-text-primary)] truncate max-w-[30%]">
                  {projectName}
                </span>
                <span
                  className={cn(
                    'shrink-0 px-1.5 py-0.5 rounded-[var(--wf-radius-sm)] text-[10px] font-semibold leading-none uppercase tracking-wide',
                    s.state === 'needs_input'
                      ? 'bg-amber-900/30 text-amber-400'
                      : s.state === 'running'
                        ? 'bg-fire-500/20 text-fire-400'
                        : 'bg-emerald-900/30 text-emerald-400'
                  )}
                >
                  {sessionStateLabel(s.state)}
                </span>
                {s.taskNumber > 0 && (
                  <span className="shrink-0 text-[11px] text-[var(--wf-text-muted)] font-mono">
                    {formatTaskNumber(s.taskNumber)}
                  </span>
                )}
                <span className="flex-1 min-w-0 text-xs text-[var(--wf-text-secondary)] truncate">
                  {sessionTitle(s)}
                </span>
                <span className="shrink-0 max-w-[25%] truncate text-[11px] text-[var(--wf-text-muted)]">
                  {s.isRunning
                    ? [s.agent, s.slot > 0 ? `slot ${s.slot}` : ''].filter(Boolean).join(' · ')
                    : waitingFinishText(s.finishAction)}
                </span>
                <ChevronRight size={14} className="shrink-0 text-[var(--wf-text-muted)] group-hover:text-[var(--wf-text-secondary)]" />
              </button>
            </li>
          )
        })}
      </ul>
    </div>
  )
}
