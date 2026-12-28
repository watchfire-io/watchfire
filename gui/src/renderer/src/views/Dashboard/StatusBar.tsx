import { useMemo } from 'react'
import type { AgentStatus, Project, Task } from '../../generated/watchfire_pb'
import { useInboxStore } from '../../stores/inbox-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { summaryCounts } from '../../lib/dashboard-summary'
import { cn } from '../../lib/utils'

interface StatusBarProps {
  projects: Project[]
  tasksByProjectId: Record<string, Task[]>
  agentStatuses: Record<string, AgentStatus>
}

export function StatusBar({ projects, tasksByProjectId, agentStatuses }: StatusBarProps) {
  // "working" also covers a project whose only running agent is an
  // additional session (v11).
  const inbox = useInboxStore((s) => s.items)
  const sessionsSupported = useSessionsSupported()
  const allSessions = useSessionsStore((s) => s.all)
  const counts = useMemo(
    () =>
      summaryCounts(
        projects,
        tasksByProjectId,
        agentStatuses,
        sessionsSupported ? allSessions : [],
        inbox.filter((it) => it.needsYou)
      ),
    [projects, tasksByProjectId, agentStatuses, sessionsSupported, allSessions, inbox]
  )

  const segments: Array<{ label: string; value: number; warn?: boolean }> = [
    { label: 'working', value: counts.working },
    { label: 'needs attention', value: counts.needsAttention, warn: true },
    { label: 'idle', value: counts.idle },
    { label: 'done today', value: counts.doneToday }
  ]

  return (
    <div
      role="status"
      aria-label="Project activity summary"
      className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px] text-[var(--wf-text-muted)] tabular-nums"
    >
      {segments.map((seg, i) => (
        <span key={seg.label} className="inline-flex items-center gap-2">
          {i > 0 && (
            <span aria-hidden="true" className="text-[var(--wf-text-muted)]">
              ·
            </span>
          )}
          <span className="inline-flex items-center gap-1">
            <span
              className={cn(
                'font-medium',
                seg.warn && seg.value > 0
                  ? 'text-[var(--wf-warning)]'
                  : 'text-[var(--wf-text-primary)]'
              )}
            >
              {seg.value}
            </span>
            <span>{seg.label}</span>
          </span>
        </span>
      ))}
    </div>
  )
}
