import { useMemo } from 'react'
import type { AgentStatus, Project, Task } from '../../generated/watchfire_pb'
import { useAgentStore } from '../../stores/agent-store'
import { useSessionsStore } from '../../stores/sessions-store'
import { useSessionsSupported } from '../../stores/daemon-store'
import { buildAttentionEntries } from '../../lib/needs-attention'
import { summaryCounts } from '../../lib/dashboard-summary'
import { cn } from '../../lib/utils'

interface StatusBarProps {
  projects: Project[]
  tasksByProjectId: Record<string, Task[]>
  agentStatuses: Record<string, AgentStatus>
}

export function StatusBar({ projects, tasksByProjectId, agentStatuses }: StatusBarProps) {
  // "needs attention" is the number of rows the Needs attention panel shows:
  // built from the very same inputs (the panel's hook keeps them fresh), so
  // the line and the panel cannot disagree. "working" also covers a project
  // whose only running agent is an additional session (v11).
  const issues = useAgentStore((s) => s.issues)
  const sessionsSupported = useSessionsSupported()
  const allSessions = useSessionsStore((s) => s.all)
  const counts = useMemo(
    () =>
      summaryCounts(
        projects,
        tasksByProjectId,
        agentStatuses,
        sessionsSupported ? allSessions : [],
        buildAttentionEntries(projects, tasksByProjectId, issues)
      ),
    [projects, tasksByProjectId, agentStatuses, sessionsSupported, allSessions, issues]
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
